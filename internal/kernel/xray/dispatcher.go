package xray

import (
	"context"
	"errors"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
	_ "unsafe"

	xrayDispatcher "github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
)

// Access xray's internal config creator registry so we can replace the
// default dispatcher factory with ours. This runs AFTER xray's init()
// functions because our package imports xray (dependency order guarantee).
//
//go:linkname typeCreatorRegistry github.com/xtls/xray-core/common.typeCreatorRegistry
var typeCreatorRegistry map[reflect.Type]common.ConfigCreator

var origDispatcherFactory common.ConfigCreator

// globalLimitDispatcher is set when the factory creates a LimitDispatcher.
// The Xray kernel reads it to configure limits and get connections.
var globalLimitDispatcher atomic.Pointer[LimitDispatcher]

type deviceFilterContextKey struct{}

func init() {
	configType := reflect.TypeOf((*xrayDispatcher.Config)(nil))
	origDispatcherFactory = typeCreatorRegistry[configType]
	typeCreatorRegistry[configType] = limitDispatcherFactory
}

func limitDispatcherFactory(ctx context.Context, config interface{}) (interface{}, error) {
	orig, err := origDispatcherFactory(ctx, config)
	if err != nil {
		return nil, err
	}
	inner, ok := orig.(routing.Dispatcher)
	if !ok {
		return orig, nil
	}
	ld := &LimitDispatcher{
		inner:       orig,
		innerDisp:   inner,
		coreContext: ctx,
	}
	ld.deviceFilter, _ = ctx.Value(deviceFilterContextKey{}).(*deviceip.Filter)
	ld.blockLog, _ = ctx.Value(blockLogContextKey{}).(*accesslog.Recorder)
	if ld.deviceFilter == nil {
		ld.deviceFilter = deviceip.DefaultFilter()
	}
	globalLimitDispatcher.Store(ld)
	nlog.Core().Debug("xray: limit dispatcher installed")
	return ld, nil
}

// LimitDispatcher wraps xray's DefaultDispatcher to enforce per-user
// admission checks before a request is dispatched into xray-core.
//
// It intentionally does NOT mutate transport.Link.Reader/Writer. Xray's
// mux/XUDP close path requires the original concrete *pipe.Reader to remain
// intact, so the dispatcher is limited to gate-keeping and safe connection
// lifecycle bookkeeping.
type LimitDispatcher struct {
	probe     probeauth.Gate
	probeUUID string
	blockLog  *accesslog.Recorder
	// 核心创建时的上下文供 WG 入站复用，保留实例级调度与带宽管理。
	coreContext       context.Context
	relayAccess       kernel.RelayAccess
	relayConnectionID atomic.Uint64
	inner             interface{}        // original DefaultDispatcher (Feature + Dispatcher)
	innerDisp         routing.Dispatcher // same object, typed as Dispatcher
	deviceFilter      *deviceip.Filter
	deviceGate        atomic.Pointer[devicegate.Manager]

	// 限制和身份映射由读写锁保护，变更上限不迁移或清空已有连接。
	mu               sync.RWMutex
	deviceLimits     map[string]int          // email → max devices
	emailToUID       map[string]int          // email → panel user ID
	globalDevices    map[int]map[string]bool // 面板汇总的来源 IP 快照
	globalLastUpdate time.Time

	// 所有用户共用同一种连接记录；每个用户独立加锁，准入和关闭始终操作同一份计数。
	userIPs sync.Map // email → *ipCounter

	connCount atomic.Int64 // total active connections tracked by dispatcher

	// userConns 按面板 userID 统计活跃连接数，供并发上限判断。
	// xray 的 email 是 user@<id>，只有装了 connLimiter 才会开始计数。
	userConns sync.Map // int → *atomic.Int64

	// connLimiter 做连接数和新建速率准入，nil 表示不限制。
	connLimiter atomic.Pointer[model.ConnLimiter]

	// relayRoutes 把 VLESS 路由编号映射到落地节点 ID，只在中转入口设置；
	// 未命中的编号属于入口自身出网，记为节点 0。nil 表示不按实际节点拆分在线来源。
	relayRoutes  atomic.Pointer[map[net.Port]int]
	relayAliases atomic.Pointer[map[string]relayAlias]
	relayLanding atomic.Bool
	// relaySources 按用户和实际出网节点登记来源 IP，键为 relaySourceKey。
	relaySources sync.Map
}

// relaySourceKey 标识中转入口上的用户和实际出网节点，节点 0 表示入口直连。
type relaySourceKey struct {
	email string
	node  int
}

// relaySourceSet 记录同一用户经同一出网节点的来源 IP 引用计数。
// 连接建立和关闭时才会访问，使用互斥锁保证计数与删除一致。
type relaySourceSet struct {
	mu  sync.Mutex
	ips map[string]int
}

func (s *relaySourceSet) add(ip string) {
	s.mu.Lock()
	if s.ips == nil {
		s.ips = make(map[string]int)
	}
	s.ips[ip]++
	s.mu.Unlock()
}

func (s *relaySourceSet) remove(ip string) {
	s.mu.Lock()
	if s.ips[ip]--; s.ips[ip] <= 0 {
		delete(s.ips, ip)
	}
	s.mu.Unlock()
}

func (s *relaySourceSet) snapshot() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ips) == 0 {
		return nil
	}
	out := make(map[string]bool, len(s.ips))
	for ip := range s.ips {
		out[ip] = true
	}
	return out
}

func (s *relaySourceSet) connectionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, n := range s.ips {
		count += n
	}
	return count
}

func (d *LimitDispatcher) countKey(raw string) string {
	if d.deviceFilter != nil {
		return d.deviceFilter.CountKey(raw)
	}
	return deviceip.CountKey(raw)
}

// ipCounter 保存用户的实际连接引用数，不随是否设置设备上限而变化。
type ipCounter struct {
	mu  sync.Mutex
	ips map[string]int
}

// aliveIPs returns a snapshot of distinct IPs.
func (ic *ipCounter) aliveIPs() map[string]bool {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	result := make(map[string]bool)
	for ip := range ic.ips {
		result[ip] = true
	}
	return result
}

func (ic *ipCounter) connectionCount() int {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	count := 0
	for _, n := range ic.ips {
		count += n
	}
	return count
}

// ─── routing.Dispatcher ──────────────────────────────────────────────────────

func (d *LimitDispatcher) Dispatch(ctx context.Context, dest net.Destination) (*transport.Link, error) {
	ctx = d.relayContext(ctx)
	if d.isHealthProbe(ctx) {
		return d.dispatchHealthProbe(ctx, dest)
	}
	email, sourceIP, uid, isTCP, err := d.identifyAndCheck(ctx, dest)
	if err != nil {
		return nil, err
	}
	permit, err := d.acquireDevice(ctx, email, sourceIP)
	if err != nil {
		if uid > 0 {
			d.userConnCounter(uid).Add(-1)
		}
		return nil, err
	}

	ctx, cancel := trackedConnectionContext(ctx, email != "" && (d.relayRoutes.Load() != nil || permit != nil))
	access := relayTrackingFor(ctx, cancel)
	access.devicePermit = permit
	permit.Bind(cancel)
	ctx = d.accessContext(ctx, uid, dest)
	link, err := d.innerDisp.Dispatch(ctx, dest)
	if err != nil {
		cancel()
		if uid > 0 {
			d.userConnCounter(uid).Add(-1)
		}
		if email != "" {
			d.delConn(email, sourceIP)
		}
		permit.Release()
		return nil, err
	}

	if email != "" {
		d.trackLink(link, email, sourceIP, uid, isTCP, d.relaySourceSet(ctx, email), access)
	}
	if !permit.Valid() {
		return nil, devicegate.ErrRevoked
	}
	return link, nil
}

func (d *LimitDispatcher) DispatchLink(ctx context.Context, dest net.Destination, link *transport.Link) error {
	ctx = d.relayContext(ctx)
	if d.isHealthProbe(ctx) {
		return d.dispatchHealthProbeLink(ctx, dest, link)
	}
	email, sourceIP, uid, isTCP, err := d.identifyAndCheck(ctx, dest)
	if err != nil {
		return err
	}
	permit, err := d.acquireDevice(ctx, email, sourceIP)
	if err != nil {
		if uid > 0 {
			d.userConnCounter(uid).Add(-1)
		}
		return err
	}

	// Successful dispatch transfers cancellation to trackLink's close callback;
	// rejection and dispatch failure release the same owned connection below.
	ctx, cancel := trackedConnectionContext(ctx, email != "" && (d.relayRoutes.Load() != nil || permit != nil))
	var release func()
	if email != "" {
		access := relayTrackingFor(ctx, cancel)
		access.devicePermit = permit
		release = d.trackLink(link, email, sourceIP, uid, isTCP, d.relaySourceSet(ctx, email), access)
	}
	if !permit.Valid() {
		if release != nil {
			release()
		}
		cancel()
		return devicegate.ErrRevoked
	}
	ctx = d.accessContext(ctx, uid, dest)
	err = d.innerDisp.DispatchLink(ctx, dest, link)
	if err != nil && release != nil {
		// 内层可能已经关闭 writer；与关闭回调共用一次性回收，避免重复扣减。
		release()
	}
	if err != nil {
		cancel()
	}
	return err
}

func trackedConnectionContext(ctx context.Context, needed bool) (context.Context, context.CancelFunc) {
	if needed {
		return context.WithCancel(ctx)
	}
	return ctx, func() {}
}

// identifyAndCheck extracts user identity from the session context, enforces
// device and connection limits, and returns the user's email, source IP,
// panel user ID, and TCP flag.
// Returns a non-nil error only when the connection should be rejected.
func (d *LimitDispatcher) identifyAndCheck(ctx context.Context, dest net.Destination) (email, sourceIP string, uid int, isTCP bool, err error) {
	if internal, _ := ctx.Value(healthProbeContextKey{}).(bool); !internal && !d.relayAccess.Allows(relayAccessKey(ctx)) {
		return "", "", 0, false, errors.New("relay route access denied")
	}
	si := session.InboundFromContext(ctx)
	if si != nil && si.Tag == relayLandingInboundTag && d.relayLanding.Load() {
		return "", "", 0, false, nil
	}
	if si == nil || si.User == nil || len(si.User.Email) == 0 {
		return "", "", 0, false, nil
	}
	email = si.User.Email
	sourceIP = si.Source.Address.IP().String()
	isTCP = dest.Network == net.Network_TCP

	// 超限拒绝属于运营需要看到的事件，用 Info 级别，与 sing-box 侧保持一致；
	// 默认日志级别是 Info，用 Debug 会导致节点上完全看不到超限记录。
	managed := d.deviceGate.Load().Enabled()
	if !managed && d.checkDeviceLimit(email, sourceIP, isTCP) {
		nlog.Core().Info("xray: device limit exceeded", "email", email, "ip", sourceIP)
		return "", "", 0, false, errors.New("device limit exceeded for " + email)
	}

	uid, kind, limit, observed, reject := d.checkConnGate(email, sourceIP)
	if reject {
		nlog.Core().Info("xray: conn limit exceeded",
			"email", email, "ip", sourceIP, "kind", kind, "limit", limit, "observed", observed)
		// 设备检查已经登记了来源，拒绝前必须回退。
		if !managed {
			d.delConn(email, sourceIP)
		}
		return "", "", 0, false, errors.New("connection limit exceeded for " + email)
	}
	return email, sourceIP, uid, isTCP, nil
}

func (d *LimitDispatcher) acquireDevice(ctx context.Context, email, sourceIP string) (*devicegate.Permit, error) {
	gate := d.deviceGate.Load()
	if !gate.Enabled() || email == "" {
		return nil, nil
	}
	d.mu.RLock()
	uid := d.emailToUID[email]
	d.mu.RUnlock()
	if uid <= 0 {
		return nil, errors.New("设备来源用户已失效")
	}
	var permit *devicegate.Permit
	var err error
	if d.countKey(sourceIP) != "" {
		permit, err = gate.Acquire(ctx, uid, sourceIP)
	}
	if err != nil {
		var denied *devicegate.DeniedError
		if errors.As(err, &denied) {
			d.reportDeviceLimited(uid, denied.Limit, denied.Observed, sourceIP, func() *model.LimitSnapshot {
				if denied.Snapshot != nil {
					return denied.Snapshot
				}
				return model.NewLimitSnapshot(sourceIP, nil, false)
			})
		}
		return nil, err
	}
	d.mu.RLock()
	if d.emailToUID[email] != uid {
		d.mu.RUnlock()
		permit.Release()
		return nil, errors.New("设备来源用户已变更")
	}
	v, _ := d.userIPs.LoadOrStore(email, &ipCounter{})
	ic := v.(*ipCounter)
	ic.mu.Lock()
	if ic.ips == nil {
		ic.ips = make(map[string]int)
	}
	ic.ips[sourceIP]++
	ic.mu.Unlock()
	d.mu.RUnlock()
	return permit, nil
}

// checkConnGate 判断新连接是否超过该用户的并发或新建速率上限，
// 返回 (userID, 原因, 上限, 实测值, 是否拒绝)。
//
// 没装 connLimiter 时走无锁快速路径，不解析 userID 也不计数。
// 并发检查在速率检查之前，避免并发已超限时还白白消耗一个速率令牌。
// 放行时已占用并发名额，由调度失败分支或连接关闭回调归还。
func (d *LimitDispatcher) checkConnGate(email string, sources ...string) (int, string, int, int, bool) {
	sourceIP := ""
	if len(sources) > 0 {
		sourceIP = sources[0]
	}
	ptr := d.connLimiter.Load()
	if ptr == nil {
		return 0, "", 0, 0, false
	}
	cl := *ptr
	if cl == nil {
		return 0, "", 0, 0, false
	}

	d.mu.RLock()
	uid := d.emailToUID[email]
	d.mu.RUnlock()
	if uid <= 0 {
		return 0, "", 0, 0, false
	}

	counter := d.userConnCounter(uid)
	limit, limited := cl.MaxConnByUserID(uid)
	for {
		current := counter.Load()
		if limited && current >= int64(limit) {
			model.ReportLimit(cl, uid, model.ConnLimitKindConcurrent, limit, int(current), sourceIP, func() *model.LimitSnapshot { return d.connectionLimitSnapshot(email, sourceIP) })
			return uid, model.ConnLimitKindConcurrent, limit, int(current), true
		}
		if counter.CompareAndSwap(current, current+1) {
			break
		}
	}

	if !cl.AllowNewConn(uid) {
		counter.Add(-1)
		// 速率上限由 limiter 自己补全，内核不需要知道具体配置。
		model.ReportLimit(cl, uid, model.ConnLimitKindRate, 0, 0, sourceIP, func() *model.LimitSnapshot { return d.connectionLimitSnapshot(email, sourceIP) })
		return uid, model.ConnLimitKindRate, 0, 0, true
	}

	return uid, "", 0, 0, false
}

// reportDeviceLimited 把设备数超限记入本周期统计，随状态上报面板。
// 调用方持有 d.mu；limiter 不会回调 dispatcher，不存在锁顺序问题。
func (d *LimitDispatcher) reportDeviceLimited(uid, limit, observed int, sourceIP string, build func() *model.LimitSnapshot) {
	if uid <= 0 {
		return
	}
	ptr := d.connLimiter.Load()
	if ptr == nil {
		return
	}
	model.ReportLimit(*ptr, uid, model.ConnLimitKindDevice, limit, observed, sourceIP, build)
}

func (d *LimitDispatcher) connectionLimitSnapshot(email, source string) *model.LimitSnapshot {
	ips := []string{}
	if value, ok := d.userIPs.Load(email); ok {
		counter := value.(*ipCounter)
		counter.mu.Lock()
		defer counter.mu.Unlock()
		for ip, count := range counter.ips {
			// 旧设备检查已提前登记本请求；快照扣除这一次，保留同 IP 的其他连接。
			if !d.deviceGate.Load().Enabled() && ip == source {
				count--
			}
			if count > 0 {
				ips = append(ips, ip)
			}
		}
	}
	return model.NewLimitSnapshot(source, ips, true)
}

// userConnCounter 返回该用户的活跃连接计数器，不存在时创建。
func (d *LimitDispatcher) userConnCounter(uid int) *atomic.Int64 {
	if v, ok := d.userConns.Load(uid); ok {
		return v.(*atomic.Int64)
	}
	v, _ := d.userConns.LoadOrStore(uid, &atomic.Int64{})
	return v.(*atomic.Int64)
}

// relaySourceSet 返回本连接实际出网节点的来源登记表；非中转入口返回 nil。
// 路由编号与核心中转流量计数使用同一个会话字段，两类统计归属一致。
func (d *LimitDispatcher) relaySourceSet(ctx context.Context, email string) *relaySourceSet {
	routes := d.relayRoutes.Load()
	if routes == nil {
		return nil
	}
	node := 0
	if si := session.InboundFromContext(ctx); si != nil {
		node = (*routes)[si.VlessRoute]
	}
	v, _ := d.relaySources.LoadOrStore(relaySourceKey{email: email, node: node}, &relaySourceSet{})
	return v.(*relaySourceSet)
}

// trackLink records connection lifecycle without mutating xray-core owned
// transport primitives. This keeps mux/XUDP compatible while still allowing
// the dispatcher to release device-limit state when the link closes.
// relay 非空时同时登记实际出网节点的来源，关闭时一并回收。
func (d *LimitDispatcher) trackLink(link *transport.Link, email, sourceIP string, uid int, isTCP bool, relay *relaySourceSet, access ...relayTracking) func() {
	accessID := fmt.Sprint(d.relayConnectionID.Add(1))
	d.connCount.Add(1)
	if relay != nil {
		relay.add(sourceIP)
	}

	// 计数器在这里取一次，关闭回调直接复用，避免关闭路径再查 sync.Map。
	var userConns *atomic.Int64
	if uid > 0 {
		userConns = d.userConnCounter(uid)
	}

	onClose := func() {
		if len(access) > 0 {
			access[0].cancel()
		}
		d.relayAccess.Remove(accessID)
		d.delConn(email, sourceIP)
		if relay != nil {
			relay.remove(sourceIP)
		}
		if userConns != nil {
			userConns.Add(-1)
		}
		d.connCount.Add(-1)
		if len(access) > 0 {
			access[0].devicePermit.Release()
		}
	}

	writer := &closeTrackingWriter{
		Writer:  link.Writer,
		onClose: onClose,
	}
	link.Writer = writer
	if len(access) > 0 {
		// 保留核心的 Reader 类型；撤权通过其原生中断接口关闭连接。
		reader := link.Reader
		closeConnection := func() {
			access[0].cancel()
			if access[0].closeTransport != nil {
				access[0].closeTransport()
			}
			common.Interrupt(reader)
			writer.Interrupt()
		}
		if !d.relayAccess.Register(accessID, access[0].key, closeConnection) {
			closeConnection()
		}
		access[0].devicePermit.Bind(closeConnection)
		return closeConnection
	}
	return writer.release
}

// ─── features.Feature (delegated) ───────────────────────────────────────────

func (d *LimitDispatcher) Type() interface{} { return routing.DispatcherType() }

func (d *LimitDispatcher) Start() error {
	if s, ok := d.inner.(interface{ Start() error }); ok {
		return s.Start()
	}
	return nil
}

func (d *LimitDispatcher) Close() error {
	d.probe.Reset()
	if c, ok := d.inner.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

// ─── Limit management (called by Xray kernel) ──────────────────────────────

func (d *LimitDispatcher) UpdateLimits(emailToUID map[string]int, deviceLimits, _ map[string]int) {
	d.mu.Lock()
	d.emailToUID = emailToUID
	d.deviceLimits = deviceLimits
	d.mu.Unlock()

}

// UpdateGlobalDevices 用面板的全量快照更新跨节点设备状态。
func (d *LimitDispatcher) UpdateGlobalDevices(users map[int][]string, updatedAt time.Time) {
	devices := make(map[int]map[string]bool, len(users))
	for uid, ips := range users {
		set := make(map[string]bool, len(ips))
		for _, ip := range ips {
			if public := deviceip.Normalize(ip); public != "" {
				set[public] = true
			}
		}
		devices[uid] = set
	}
	d.mu.Lock()
	d.globalDevices = devices
	d.globalLastUpdate = updatedAt
	d.mu.Unlock()
}

// SetRelayRoutes 设置中转入口的路由编号到落地节点的映射；传 nil 表示不按实际节点拆分。
// 实例配置变化都会重建 Xray 实例，映射在实例开始接收连接前设置一次。
func (d *LimitDispatcher) SetRelayRoutes(routes map[net.Port]int) {
	if routes == nil {
		d.relayRoutes.Store(nil)
		return
	}
	d.relayRoutes.Store(&routes)
}

// RelayUserAlive 返回按用户和实际出网节点拆分的在线来源，节点 0 表示入口直连。
func (d *LimitDispatcher) RelayUserAlive() map[int]map[int]map[string]bool {
	d.mu.RLock()
	emailToUID := d.emailToUID
	d.mu.RUnlock()

	out := make(map[int]map[int]map[string]bool)
	d.relaySources.Range(func(key, value interface{}) bool {
		k := key.(relaySourceKey)
		uid := emailToUID[k.email]
		if uid <= 0 {
			return true
		}
		ips := value.(*relaySourceSet).snapshot()
		if len(ips) == 0 {
			return true
		}
		if out[uid] == nil {
			out[uid] = make(map[int]map[string]bool)
		}
		if out[uid][k.node] == nil {
			out[uid][k.node] = ips
			return true
		}
		for ip := range ips {
			out[uid][k.node][ip] = true
		}
		return true
	})
	return out
}

// ConnectionSnapshot 从连接引用计数读取真实连接条数，不受用户是否设置并发上限影响。
func (d *LimitDispatcher) ConnectionSnapshot() (map[int]int, map[int]map[int]int) {
	d.mu.RLock()
	emailToUID := d.emailToUID
	counts := make(map[int]int)
	d.userIPs.Range(func(key, value interface{}) bool {
		uid := emailToUID[key.(string)]
		if uid <= 0 {
			return true
		}
		if n := value.(*ipCounter).connectionCount(); n > 0 {
			counts[uid] += n
		}
		return true
	})
	d.mu.RUnlock()
	relay := make(map[int]map[int]int)
	d.relaySources.Range(func(key, value interface{}) bool {
		k := key.(relaySourceKey)
		uid := emailToUID[k.email]
		if uid <= 0 {
			return true
		}
		if n := value.(*relaySourceSet).connectionCount(); n > 0 {
			if relay[uid] == nil {
				relay[uid] = make(map[int]int)
			}
			relay[uid][k.node] += n
		}
		return true
	})
	return counts, relay
}

// SetConnLimiter 配置连接数与新建速率准入，传 nil 表示关闭。
func (d *LimitDispatcher) SetConnLimiter(limiter model.ConnLimiter) {
	if limiter == nil {
		d.connLimiter.Store(nil)
		return
	}
	d.connLimiter.Store(&limiter)
}

func (d *LimitDispatcher) ResetConns() {
	d.mu.Lock()
	d.userIPs.Clear()
	d.mu.Unlock()

	d.userConns.Range(func(key, _ interface{}) bool {
		d.userConns.Delete(key)
		return true
	})

	d.relaySources.Range(func(key, _ interface{}) bool {
		d.relaySources.Delete(key)
		return true
	})

	d.connCount.Store(0)
}

// GetConnectionState returns dispatcher-tracked alive IPs and connection count.
// Traffic bytes are intentionally left to xray's built-in stats pipeline.
func (d *LimitDispatcher) GetConnectionState() (aliveIPs map[int]map[string]bool, connCount int) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	emailToUID := d.emailToUID

	aliveIPs = make(map[int]map[string]bool)
	d.userIPs.Range(func(key, value interface{}) bool {
		email := key.(string)
		uid := emailToUID[email]
		if uid == 0 {
			return true
		}
		ic := value.(*ipCounter)
		if ips := ic.aliveIPs(); len(ips) > 0 {
			// 普通入口和中转认证身份可能对应同一面板用户，按来源合并。
			if existing, ok := aliveIPs[uid]; ok {
				for ip := range ips {
					existing[ip] = true
				}
			} else {
				aliveIPs[uid] = ips
			}
		}
		return true
	})

	connCount = int(d.connCount.Load())
	return
}

// ─── Internal helpers ───────────────────────────────────────────────────────

// checkDeviceLimit 在用户自己的锁内完成设备检查与连接登记。
// 所有来源都登记，供在线人数统计；非公网或名单内的来源不占名额，也不参与计数。
func (d *LimitDispatcher) checkDeviceLimit(email, sourceIP string, _ bool) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	limit, hasLimit := d.deviceLimits[email]
	v, _ := d.userIPs.LoadOrStore(email, &ipCounter{})
	ic := v.(*ipCounter)
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if ic.ips == nil {
		ic.ips = make(map[string]int)
	}
	ips := ic.ips
	if !hasLimit || limit <= 0 || ips[sourceIP] > 0 {
		ips[sourceIP]++
		return false
	}
	newKey := d.countKey(sourceIP)
	if newKey == "" {
		ips[sourceIP]++
		return false
	}
	// 名单可能在连接存续期间变化，已登记的来源按当前名单重新判断。
	seen := make(map[string]bool, len(ips))
	for ip := range ips {
		if key := d.countKey(ip); key != "" {
			seen[key] = true
		}
	}
	// 同一 IPv6 网段的新地址属于已在线的设备。
	if seen[newKey] {
		ips[sourceIP]++
		return false
	}
	uid := d.emailToUID[email]
	fresh := !d.globalLastUpdate.IsZero() && time.Since(d.globalLastUpdate) <= 2*time.Minute
	if fresh && d.globalDevices[uid][newKey] {
		ips[sourceIP]++
		return false
	}
	if fresh {
		for ip := range d.globalDevices[uid] {
			if key := deviceip.Normalize(ip); key != "" {
				seen[key] = true
			}
		}
	}
	if len(seen) >= limit {
		d.reportDeviceLimited(uid, limit, len(seen), sourceIP, func() *model.LimitSnapshot {
			return model.NewLimitSnapshot(sourceIP, model.DeviceLimitSources(seen), true)
		})
		return true
	}
	ips[sourceIP]++
	return false
}

// delConn decrements the IP refcount when a connection closes.
func (d *LimitDispatcher) delConn(email, sourceIP string) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if v, ok := d.userIPs.Load(email); ok {
		ic := v.(*ipCounter)
		ic.mu.Lock()
		defer ic.mu.Unlock()
		if n := ic.ips[sourceIP]; n > 1 {
			ic.ips[sourceIP] = n - 1
		} else {
			delete(ic.ips, sourceIP)
		}
	}
}

type closeTrackingWriter struct {
	buf.Writer
	onClose func()
	closed  atomic.Bool
}

// 关闭登记不改变数据，允许核心快速复制遍历其后的计数和限速包装。
func (w *closeTrackingWriter) UnwrapWriter() buf.Writer { return w.Writer }

func (w *closeTrackingWriter) release() {
	if w.closed.CompareAndSwap(false, true) {
		w.onClose()
	}
}

func (w *closeTrackingWriter) Close() error {
	err := common.Close(w.Writer)
	w.release()
	return err
}

func (w *closeTrackingWriter) Interrupt() {
	common.Interrupt(w.Writer)
	w.release()
}
