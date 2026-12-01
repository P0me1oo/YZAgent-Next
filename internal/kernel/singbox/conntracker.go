package singbox

import (
	"context"
	"errors"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	singM "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/time/rate"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
)

// ipPool caches ipSnapshot maps to reduce allocations.
var ipPool = sync.Pool{
	New: func() interface{} {
		return make(map[string]struct{}, 16)
	},
}

// ─── Per-user statistics ────────────────────────────────────────────────────

// userStats holds per-user traffic counters and alive IP tracking.
// Traffic counters are lock-free atomics (read on every packet).
// IP tracking uses a lightweight mutex (only touched at connect/disconnect).
type userStats struct {
	*userTraffic

	admissionMu  sync.Mutex     // 同一用户的设备检查和连接登记必须连续完成。
	mu           sync.RWMutex   // RWMutex for concurrent reads
	ips          map[string]int // sourceIP → refcount (number of active conns from that IP)
	connCount    int            // total active connections
	pendingConns int            // 等待跨节点准入的连接只占并发额度，不上报为活跃连接。
	// rate 是该用户当前的共享限速器，nil 表示不限速。连接每次收发都读取它，
	// 面板调整或取消限速后，已建立的连接立即按新设置执行。
	rate atomic.Pointer[rate.Limiter]
}

// addConn registers a new connection from sourceIP.
func (u *userStats) addConn(sourceIP string) {
	u.mu.Lock()
	u.connCount++
	u.ips[sourceIP]++
	u.mu.Unlock()
}

// removeConn unregisters a connection from sourceIP.
func (u *userStats) removeConn(sourceIP string) {
	u.mu.Lock()
	u.connCount--
	u.ips[sourceIP]--
	if u.ips[sourceIP] <= 0 {
		delete(u.ips, sourceIP)
	}
	u.mu.Unlock()
}

// distinctIPs returns the number of distinct IPs currently connected.
func (u *userStats) distinctIPs() int {
	u.mu.Lock()
	n := len(u.ips)
	u.mu.Unlock()
	return n
}

// currentConns 返回该用户当前活跃连接数，用于并发上限判断。
func (u *userStats) currentConns() int {
	u.mu.RLock()
	n := u.connCount
	u.mu.RUnlock()
	return n
}

// ipSnapshot returns a pooled copy of the current IP set.
func (u *userStats) ipSnapshot() map[string]struct{} {
	cp := ipPool.Get().(map[string]struct{})
	for k := range cp {
		delete(cp, k)
	}
	u.mu.Lock()
	for ip := range u.ips {
		cp[ip] = struct{}{}
	}
	u.mu.Unlock()
	return cp
}

// releaseIPSnapshot returns the snapshot to pool.
// Large maps are discarded to prevent memory bloat.
func releaseIPSnapshot(m map[string]struct{}) {
	// Discard large maps to prevent pool memory bloat
	if len(m) > 64 {
		return
	}
	ipPool.Put(m)
}

// aliveIPList returns the set of alive IPs as a boolean map (for reporting).
func (u *userStats) aliveIPList() map[string]bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.ips) == 0 {
		return nil
	}
	result := make(map[string]bool, len(u.ips))
	for ip := range u.ips {
		result[ip] = true
	}
	return result
}

// ─── ConnTracker ────────────────────────────────────────────────────────────

// ConnTracker provides per-user traffic counting, alive IP tracking, device
// limit gate-keeping, and per-user speed limiting for the sing-box kernel.
//
// Architecture: instead of maintaining a per-connection map (O(connections)),
// it maintains per-user atomic counters and IP refcount sets (O(users)).
// This means:
//   - GetUserTraffic is O(users), not O(connections)
//   - No Snapshot/pending buffer needed
//   - No per-connection map lock contention
//   - Bytes are counted directly into per-user atomics via CountFunc callbacks
//
// The per-connection wrapper (trackedConn) is still needed for:
//   - Hooking into sing's ReadCounter/WriteCounter for zero-copy byte counting
//   - Close callback to decrement IP refcounts
//   - Per-connection rate limit token accumulation (amortized WaitN)
type ConnTracker struct {
	probe           probeauth.Gate
	probeNames      map[string]bool
	blockLog        *accesslog.Recorder
	relayAccess     kernel.RelayAccess
	deviceFilter    *deviceip.Filter
	deviceGate      atomic.Pointer[devicegate.Manager]
	traffic         *trafficTotals
	usersMu         sync.RWMutex
	users           map[int]*userStats  // userID → stats
	uuidMap         map[string]int      // UUID → userID (for lookup in RoutedConnection)
	connMap         map[string]net.Conn // connID → conn (only for force-close support)
	identities      map[string]relayIdentity
	relayLoadKeys   map[string]int
	relayNodes      map[string]int
	relayEntry      bool
	relayAccounting bool
	anonymous       bool // 普通 WG 和私有中转落地由外层认证，不具有面板用户名称。

	// relaySources 按用户和实际出网节点登记来源 IP 引用计数，只在中转入口使用。
	relaySourceMu sync.Mutex
	relaySources  map[relaySourceKey]map[string]int

	idCounter atomic.Int64

	// speedLimitFunc resolves a user UUID to a *rate.Limiter.
	speedLimitFunc atomic.Pointer[func(uuid string) *rate.Limiter]

	// deviceLimitFunc resolves a user UUID to their device limit.
	deviceLimitFunc atomic.Pointer[func(uuid string) (int, bool)]

	// connLimiter 做连接数和新建速率准入，nil 表示不限制。
	connLimiter atomic.Pointer[model.ConnLimiter]

	// Multi-node device state from panel
	globalDevices    map[int]map[string]bool // userID → IP → exists
	globalMu         sync.RWMutex
	globalLastUpdate time.Time
}

const globalDeviceStateTTL = 2 * time.Minute

// NewConnTracker creates a tracker.
func NewConnTracker(_ int) *ConnTracker {
	return &ConnTracker{
		deviceFilter:  deviceip.DefaultFilter(),
		traffic:       newTrafficTotals(),
		users:         make(map[int]*userStats),
		uuidMap:       make(map[string]int),
		connMap:       make(map[string]net.Conn),
		globalDevices: make(map[int]map[string]bool),
	}
}

// SetSpeedLimitFunc configures the per-user speed limit lookup.
func (t *ConnTracker) SetSpeedLimitFunc(fn func(uuid string) *rate.Limiter) {
	t.speedLimitFunc.Store(&fn)
	t.RefreshSpeedLimits()
}

// RefreshSpeedLimits 按当前套餐重新取得每个用户的限速器，已建立的连接随即生效。
func (t *ConnTracker) RefreshSpeedLimits() {
	fn := t.speedLimitFunc.Load()
	t.usersMu.RLock()
	defer t.usersMu.RUnlock()
	for name, uid := range t.uuidMap {
		us := t.users[uid]
		if us == nil {
			continue
		}
		if fn == nil {
			us.rate.Store(nil)
			continue
		}
		uuid := name
		if identity, ok := t.identities[name]; ok {
			uuid = identity.UUID
		}
		us.rate.Store((*fn)(uuid))
	}
}

// SetDeviceLimitFunc configures the per-user device limit lookup for gate-keeping.
func (t *ConnTracker) SetDeviceLimitFunc(fn func(uuid string) (int, bool)) {
	t.deviceLimitFunc.Store(&fn)
}

// SetConnLimiter 配置连接数与新建速率准入，传 nil 表示关闭。
func (t *ConnTracker) SetConnLimiter(limiter model.ConnLimiter) {
	if limiter == nil {
		t.connLimiter.Store(nil)
		return
	}
	t.connLimiter.Store(&limiter)
}

// SetUserMap replaces the UUID→userID mapping and ensures per-user stats
// structs exist for all users. Old users that are no longer present keep
// their stats until their connections drain.
func (t *ConnTracker) SetUserMap(m map[string]int) {
	t.usersMu.Lock()
	t.uuidMap = m
	for _, uid := range m {
		if _, ok := t.users[uid]; !ok {
			t.users[uid] = &userStats{userTraffic: t.traffic.user(uid), ips: make(map[string]int)}
		}
	}
	t.usersMu.Unlock()
	t.RefreshSpeedLimits()
}

// UpdateGlobalDevices syncs global device state from panel.
func (t *ConnTracker) UpdateGlobalDevices(users map[int][]string) {
	t.globalMu.Lock()
	t.globalDevices = make(map[int]map[string]bool, len(users))
	for uid, ips := range users {
		m := make(map[string]bool, len(ips))
		for _, ip := range ips {
			if public := deviceip.Normalize(ip); public != "" {
				m[public] = true
			}
		}
		t.globalDevices[uid] = m
	}
	t.globalLastUpdate = time.Now()
	t.globalMu.Unlock()
	nlog.Core().Debug("global device state updated", "users", len(users))
}

// ClearGlobalDevices resets global device state (on WS disconnect).
func (t *ConnTracker) ClearGlobalDevices() {
	t.globalMu.Lock()
	t.globalDevices = make(map[int]map[string]bool)
	t.globalLastUpdate = time.Time{}
	t.globalMu.Unlock()
	nlog.Core().Debug("global device state cleared")
}

// ─── adapter.ConnectionTracker ──────────────────────────────────────────────

// RoutedFlow 对接 1.14 的三层转发接口。Node 的用户入站走 TCP/UDP 连接统计，
// 三层转发没有对应的面板用户身份，不计入用户流量。
func (t *ConnTracker) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

// RoutedConnection wraps a TCP conn to count bytes per-user, track IPs,
// and optionally rate-limit. Gate-keeps device limits at connection time.
func (t *ConnTracker) RoutedConnection(
	ctx context.Context, conn net.Conn,
	metadata adapter.InboundContext,
	_ adapter.Rule, outbound adapter.Outbound,
) net.Conn {
	if internal, _ := ctx.Value(healthProbeContextKey{}).(bool); internal {
		return conn
	}
	if t.isHealthProbe(metadata.User) {
		if !t.relayAccess.Allows(metadata.User) {
			_ = conn.Close()
			return conn
		}
		// Routing may redirect the socket after the client selected its target.
		// Authorization remains tied to the original requested endpoint.
		destination := metadata.Destination
		if metadata.RouteOriginalDestination.IsValid() {
			destination = metadata.RouteOriginalDestination
		}
		wrapped, err := t.probe.TrackConn("tcp", metadata.Source.Addr.Unmap().String(), destination.String(), prepareHealthProbeConn(conn))
		if err != nil {
			return conn
		}
		return wrapped
	}
	uuid, uid, us, relay, allowed := t.resolveUser(metadata.User, outbound)
	if !allowed {
		_ = conn.Close()
		return conn
	}
	sourceIP := metadata.Source.Addr.Unmap().String()
	if us != nil {
		us.admissionMu.Lock()
	}

	// Device limit gate-keeping
	if dlf := t.deviceLimitFunc.Load(); dlf != nil {
		if limit, hasLimit := (*dlf)(uuid); hasLimit {
			if t.checkDeviceGate(us, uid, sourceIP, limit) {
				if us != nil {
					us.admissionMu.Unlock()
				}
				nlog.Core().Info("singbox: device limit gate-keep, rejecting connection",
					"user_id", uid, "ip", sourceIP, "limit", limit)
				conn.Close()
				return conn
			}
		}
	}

	// 连接数 / 新建速率准入，超限只拒绝这一条新连接。
	if kind, limit, observed, reject := t.checkConnGate(us, uid, sourceIP); reject {
		if us != nil {
			us.admissionMu.Unlock()
		}
		nlog.Core().Info("singbox: conn limit gate-keep, rejecting connection",
			"user_id", uid, "ip", sourceIP, "kind", kind, "limit", limit, "observed", observed)
		conn.Close()
		return conn
	}
	if us != nil {
		us.admissionMu.Unlock()
	}

	permit, err := t.acquireDevice(ctx, uid, sourceIP, us)
	if err != nil {
		_ = conn.Close()
		return conn
	}
	connID := t.nextID()

	var lim *rate.Limiter
	if slf := t.speedLimitFunc.Load(); slf != nil {
		lim = (*slf)(uuid)
	}

	wrapped := &trackedConn{
		Conn:         conn,
		tracker:      t,
		us:           us,
		userID:       uid,
		connID:       connID,
		devicePermit: permit,
		sourceIP:     sourceIP,
		limiter:      lim,
		ctx:          ctx,
		relay:        relay,
		relaySource:  t.trackRelaySource(uid, outbound, sourceIP),
	}
	t.usersMu.Lock()
	t.connMap[connID] = wrapped
	t.usersMu.Unlock()
	registered := t.relayAccess.Register(connID, metadata.User, func() { _ = wrapped.Close() })
	if !registered {
		_ = wrapped.Close()
	}
	permit.Bind(func() { _ = wrapped.Close() })
	if registered && permit.Valid() {
		t.recordBlock(ctx, uid, metadata, outbound, "tcp")
	}
	return wrapped
}

// RoutedPacketConnection wraps UDP with per-user counting (UDP not in connMap).
// Note: UDP connections are NOT stored in connMap because connMap is typed as
// map[string]net.Conn, but PacketConn is a different interface. Force-close
// for UDP connections is handled directly via trackedPacketConn.Close().
func (t *ConnTracker) RoutedPacketConnection(
	ctx context.Context, conn N.PacketConn,
	metadata adapter.InboundContext,
	_ adapter.Rule, outbound adapter.Outbound,
) N.PacketConn {
	if t.isHealthProbe(metadata.User) {
		_ = conn.Close()
		return conn
	}
	uuid, uid, us, relay, allowed := t.resolveUser(metadata.User, outbound)
	if !allowed {
		_ = conn.Close()
		return conn
	}
	sourceIP := metadata.Source.Addr.Unmap().String()
	if us != nil {
		us.admissionMu.Lock()
	}

	// Device limit gate-keeping
	if dlf := t.deviceLimitFunc.Load(); dlf != nil {
		if limit, hasLimit := (*dlf)(uuid); hasLimit {
			if t.checkDeviceGate(us, uid, sourceIP, limit) {
				if us != nil {
					us.admissionMu.Unlock()
				}
				nlog.Core().Info("singbox: device limit gate-keep, rejecting UDP connection",
					"user_id", uid, "ip", sourceIP, "limit", limit)
				conn.Close()
				return conn
			}
		}
	}

	// 连接数 / 新建速率准入，超限只拒绝这一条新连接。
	if kind, limit, observed, reject := t.checkConnGate(us, uid, sourceIP); reject {
		if us != nil {
			us.admissionMu.Unlock()
		}
		nlog.Core().Info("singbox: conn limit gate-keep, rejecting UDP connection",
			"user_id", uid, "ip", sourceIP, "kind", kind, "limit", limit, "observed", observed)
		conn.Close()
		return conn
	}
	if us != nil {
		us.admissionMu.Unlock()
	}

	permit, err := t.acquireDevice(ctx, uid, sourceIP, us)
	if err != nil {
		_ = conn.Close()
		return conn
	}
	// 可选核心接口只保存本次会话的日志身份，撤权后仍能归属已有连接。
	if capture, ok := conn.(interface{ SetDHTBlockContext(context.Context) }); ok {
		blockCtx := ctx
		if uid > 0 {
			blockCtx = accesslog.ContextWithUser(ctx, uid)
		}
		capture.SetDHTBlockContext(blockCtx)
	}
	connID := t.nextID()

	var lim *rate.Limiter
	if slf := t.speedLimitFunc.Load(); slf != nil {
		lim = (*slf)(uuid)
	}

	wrapped := &trackedPacketConn{
		PacketConn:   conn,
		tracker:      t,
		us:           us,
		userID:       uid,
		connID:       connID,
		devicePermit: permit,
		sourceIP:     sourceIP,
		limiter:      lim,
		ctx:          ctx,
		relay:        relay,
		relaySource:  t.trackRelaySource(uid, outbound, sourceIP),
	}
	registered := t.relayAccess.Register(connID, metadata.User, func() { _ = wrapped.Close() })
	if !registered {
		_ = wrapped.Close()
	}
	permit.Bind(func() { _ = wrapped.Close() })
	if registered && permit.Valid() {
		t.recordBlock(ctx, uid, metadata, outbound, "udp")
	}
	return wrapped
}

// checkConnGate 判断新连接是否超过该用户的并发或新建速率上限，
// 返回 (原因, 上限, 实测值, 是否拒绝)。
//
// 并发检查放在速率检查之前：并发已经超限时直接拒绝，
// 不再白白消耗一个速率令牌，否则用户恢复后还要额外等待桶回填。
// 检查与登记共用用户锁，放行后调用方不得再次登记。
func (t *ConnTracker) checkConnGate(us *userStats, userID int, sourceIP string) (string, int, int, bool) {
	if us != nil {
		us.mu.Lock()
		defer us.mu.Unlock()
	}
	var cl model.ConnLimiter
	if ptr := t.connLimiter.Load(); ptr != nil && userID > 0 {
		cl = *ptr
	}
	if cl == nil {
		if us != nil {
			if t.deviceGate.Load().Enabled() {
				us.pendingConns++
			} else {
				us.connCount++
				us.ips[sourceIP]++
			}
		}
		return "", 0, 0, false
	}

	if limit, ok := cl.MaxConnByUserID(userID); ok && us != nil {
		if current := us.connCount + us.pendingConns; current >= limit {
			model.ReportLimit(cl, userID, model.ConnLimitKindConcurrent, limit, current, sourceIP, func() *model.LimitSnapshot { return connectionLimitSnapshot(us, sourceIP) })
			return model.ConnLimitKindConcurrent, limit, current, true
		}
	}

	if !cl.AllowNewConn(userID) {
		// 速率上限由 limiter 自己补全，内核不需要知道具体配置。
		model.ReportLimit(cl, userID, model.ConnLimitKindRate, 0, 0, sourceIP, func() *model.LimitSnapshot { return connectionLimitSnapshot(us, sourceIP) })
		return model.ConnLimitKindRate, 0, 0, true
	}

	if us != nil {
		if t.deviceGate.Load().Enabled() {
			us.pendingConns++
		} else {
			us.connCount++
			us.ips[sourceIP]++
		}
	}
	return "", 0, 0, false
}

// checkDeviceGate rejects connections exceeding device limit.
// Strategy: merge local + global state when fresh; local-only when stale.
// 本地登记包含所有来源；非公网或名单内的来源不占名额，按当前名单现场筛选。
func (t *ConnTracker) checkDeviceGate(us *userStats, userID int, sourceIP string, limit int) bool {
	if t.deviceGate.Load().Enabled() {
		return false
	}
	newKey := t.deviceFilter.CountKey(sourceIP)
	if us == nil || limit <= 0 || newKey == "" {
		return false
	}

	us.mu.RLock()
	localIPs := make(map[string]bool, len(us.ips))
	for ip := range us.ips {
		if key := t.deviceFilter.CountKey(ip); key != "" {
			localIPs[key] = true
		}
	}
	us.mu.RUnlock()
	localCount := len(localIPs)

	// 本机已有同一来源（IPv6 为同一网段）的连接，属于已在线的设备。
	if localIPs[newKey] {
		return false
	}

	// Check global state freshness
	t.globalMu.RLock()
	globalStale := time.Since(t.globalLastUpdate) > globalDeviceStateTTL
	globalIPs := t.globalDevices[userID]
	t.globalMu.RUnlock()

	// 全局快照过期时只检查本节点；已有来源保留连接资格。
	if globalStale || globalIPs == nil {
		if localCount < limit {
			return false
		}
		nlog.Core().Debug("device limit: local over limit, rejecting",
			"userID", userID, "ip", sourceIP, "localIPs", localCount, "limit", limit)
		t.reportDeviceLimited(userID, limit, localCount, sourceIP, func() *model.LimitSnapshot {
			return model.NewLimitSnapshot(sourceIP, model.DeviceLimitSources(localIPs), true)
		})
		return true
	}

	// Known globally (from other node)
	if globalIPs[newKey] {
		return false
	}

	// Merge local + global
	allIPs := make(map[string]bool)
	for ip := range localIPs {
		allIPs[ip] = true
	}
	for ip := range globalIPs {
		if key := deviceip.Normalize(ip); key != "" {
			allIPs[key] = true
		}
	}

	if len(allIPs) < limit {
		return false
	}

	// 名额已满时只拒绝新来源，不按地址排序抢占已有来源。
	nlog.Core().Debug("device limit: total over limit, rejecting",
		"userID", userID, "ip", sourceIP, "totalIPs", len(allIPs), "limit", limit)
	t.reportDeviceLimited(userID, limit, len(allIPs), sourceIP, func() *model.LimitSnapshot {
		return model.NewLimitSnapshot(sourceIP, model.DeviceLimitSources(allIPs), true)
	})
	return true
}

func (t *ConnTracker) acquireDevice(ctx context.Context, userID int, sourceIP string, us *userStats) (*devicegate.Permit, error) {
	gate := t.deviceGate.Load()
	if !gate.Enabled() {
		return nil, nil
	}
	var permit *devicegate.Permit
	var err error
	if t.deviceFilter.CountKey(sourceIP) != "" {
		permit, err = gate.Acquire(ctx, userID, sourceIP)
	}
	if err == nil && us != nil {
		t.usersMu.RLock()
		valid := t.users[userID] == us
		t.usersMu.RUnlock()
		if !valid {
			permit.Release()
			err = errors.New("设备来源用户已变更")
		}
	}
	if us != nil {
		us.mu.Lock()
		us.pendingConns--
		if err == nil {
			us.connCount++
			us.ips[sourceIP]++
		}
		us.mu.Unlock()
	}
	if err != nil {
		var denied *devicegate.DeniedError
		if errors.As(err, &denied) {
			t.reportDeviceLimited(userID, denied.Limit, denied.Observed, sourceIP, func() *model.LimitSnapshot {
				if denied.Snapshot != nil {
					return denied.Snapshot
				}
				return model.NewLimitSnapshot(sourceIP, nil, false)
			})
		}
	}
	return permit, err
}

// reportDeviceLimited 把设备数超限记入本周期统计，随状态上报面板。
func (t *ConnTracker) reportDeviceLimited(userID, limit, observed int, sourceIP string, build func() *model.LimitSnapshot) {
	if userID <= 0 {
		return
	}
	ptr := t.connLimiter.Load()
	if ptr == nil {
		return
	}
	model.ReportLimit(*ptr, userID, model.ConnLimitKindDevice, limit, observed, sourceIP, build)
}

// 调用方持有用户锁；新请求尚未登记，因此列表只包含已有连接。
func connectionLimitSnapshot(us *userStats, source string) *model.LimitSnapshot {
	ips := []string{}
	if us != nil {
		for ip, count := range us.ips {
			if count > 0 {
				ips = append(ips, ip)
			}
		}
	}
	return model.NewLimitSnapshot(source, ips, us != nil)
}

func (t *ConnTracker) nextID() string {
	return "sb-" + formatInt36(t.idCounter.Add(1))
}

func formatInt36(n int64) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	if n == 0 {
		return "0"
	}
	var buf [13]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%36]
		n /= 36
	}
	return string(buf[i:])
}

// ─── Public API ─────────────────────────────────────────────────────────────

// GetUserTraffic returns per-user cumulative traffic and alive IPs.
// This is O(users), not O(connections).
func (t *ConnTracker) GetUserTraffic() (traffic map[int][2]int64, aliveIPs map[int]map[string]bool, connCount int) {
	t.usersMu.RLock()
	traffic = make(map[int][2]int64, len(t.users))
	aliveIPs = make(map[int]map[string]bool, len(t.users))
	for uid, us := range t.users {
		up := us.upload.Load()
		down := us.download.Load()
		if up > 0 || down > 0 {
			traffic[uid] = [2]int64{up, down}
		}

		ips := us.aliveIPList()
		if ips != nil {
			aliveIPs[uid] = ips
		}

		us.mu.Lock()
		connCount += us.connCount
		us.mu.Unlock()
	}
	t.usersMu.RUnlock()
	return
}

// CloseByID force-closes a connection by its ID.
func (t *ConnTracker) CloseByID(id string) bool {
	t.usersMu.RLock()
	conn, ok := t.connMap[id]
	t.usersMu.RUnlock()
	if !ok {
		return false
	}
	if conn != nil {
		conn.Close()
	}
	return true
}

// CloseByUUID force-closes ALL connections for a given user UUID.
func (t *ConnTracker) CloseByUUID(uuid string) int {
	// This is a no-op for now — sing-box doesn't expose per-user connection
	// kill easily. The kernel's RemoveUsers removes the inbound user which
	// prevents new connections, and existing connections will fail on next I/O.
	return 0
}

// ActiveCount returns the total number of active connections.
func (t *ConnTracker) ActiveCount() int {
	t.usersMu.RLock()
	total := 0
	for _, us := range t.users {
		us.mu.Lock()
		total += us.connCount
		us.mu.Unlock()
	}
	t.usersMu.RUnlock()
	return total
}

// removeConnRef removes the connection reference from connMap on close.
func (t *ConnTracker) removeConnRef(connID string) {
	t.relayAccess.Remove(connID)
	t.usersMu.Lock()
	delete(t.connMap, connID)
	t.usersMu.Unlock()
}

// ─── trackedConn (TCP) ──────────────────────────────────────────────────────

// RateLimitedWriter wraps a Writer with non-blocking rate limiting.
// Uses AllowN for instant checks and context-aware waiting when needed.
type RateLimitedWriter struct {
	writer  io.Writer
	limiter *rate.Limiter
	ctx     context.Context
}

// Write implements io.Writer with rate limiting.
func (w *RateLimitedWriter) Write(b []byte) (int, error) {
	// Truncate to burst size
	if burst := w.limiter.Burst(); len(b) > burst {
		b = b[:burst]
	}

	// Fast path: check if tokens available (non-blocking)
	if w.limiter.AllowN(time.Now(), len(b)) {
		return w.writer.Write(b)
	}

	// Slow path: wait for tokens with context cancellation support
	resv := w.limiter.ReserveN(time.Now(), len(b))
	if delay := resv.Delay(); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			// Tokens available, proceed
		case <-w.ctx.Done():
			resv.Cancel()
			return 0, w.ctx.Err()
		}
	}

	return w.writer.Write(b)
}

// RateLimitedReadCloser wraps a Reader with non-blocking rate limiting.
type RateLimitedReadCloser struct {
	reader  io.Reader
	limiter *rate.Limiter
	ctx     context.Context
}

// Read implements io.Reader with rate limiting.
func (r *RateLimitedReadCloser) Read(b []byte) (int, error) {
	// Truncate to burst size
	if burst := r.limiter.Burst(); len(b) > burst {
		b = b[:burst]
	}

	n, err := r.reader.Read(b)
	if n > 0 && r.limiter != nil {
		// Fast path: check if tokens available
		if !r.limiter.AllowN(time.Now(), n) {
			// Slow path: wait with context cancellation
			resv := r.limiter.ReserveN(time.Now(), n)
			if delay := resv.Delay(); delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
					// Tokens available
				case <-r.ctx.Done():
					resv.Cancel()
					return n, r.ctx.Err()
				}
			}
		}
	}
	return n, err
}

type trackedConn struct {
	net.Conn
	tracker      *ConnTracker
	us           *userStats // per-user stats (upload/download atomics + IP tracking)
	userID       int        // user ID for device tracking
	connID       string
	devicePermit *devicegate.Permit
	sourceIP     string
	limiter      *rate.Limiter
	ctx          context.Context
	closed       atomic.Bool
	relay        relayCounters
	// relaySource 回收中转入口按实际出网节点登记的来源，非入口连接为 nil。
	relaySource func()
}

// waitRate 按限速器等待 n 字节的额度；lim 为 nil 时不限速。
func waitRate(ctx context.Context, lim *rate.Limiter, n int) error {
	// UDP 数据包、零拷贝计数可能超过当前突发额度，分段申请避免无限等待。
	if lim != nil && n > lim.Burst() {
		for n > 0 {
			chunk := min(n, lim.Burst())
			if chunk <= 0 {
				return fmt.Errorf("invalid rate limiter burst")
			}
			if err := waitRate(ctx, lim, chunk); err != nil {
				return err
			}
			n -= chunk
		}
		return nil
	}
	if lim == nil || n <= 0 || lim.AllowN(time.Now(), n) {
		return nil
	}
	resv := lim.ReserveN(time.Now(), n)
	if !resv.OK() {
		return fmt.Errorf("rate limiter burst changed during reservation")
	}
	delay := resv.Delay()
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		resv.Cancel()
		return ctx.Err()
	}
}

// currentLimiter 返回本次收发使用的限速器。已知用户每次读取实时设置，
// 套餐调整或取消限速对已有连接立即生效；其他连接沿用建立时的限速器。
func (c *trackedConn) currentLimiter() *rate.Limiter {
	if c.us != nil {
		return c.us.rate.Load()
	}
	return c.limiter
}

func (c *trackedConn) Read(b []byte) (int, error) {
	lim := c.currentLimiter()
	if lim != nil {
		if burst := lim.Burst(); len(b) > burst {
			b = b[:burst]
		}
	}
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.relay.upload(int64(n))
		if c.us != nil {
			c.us.upload.Add(int64(n)) // 从入站读取 = 用户上传
		}
		if waitErr := waitRate(c.ctx, lim, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func (c *trackedConn) Write(b []byte) (int, error) {
	// Apply rate limiting before write
	if lim := c.currentLimiter(); lim != nil {
		if burst := lim.Burst(); len(b) > burst {
			b = b[:burst]
		}
		if err := waitRate(c.ctx, lim, len(b)); err != nil {
			return 0, err
		}
	}

	n, err := c.Conn.Write(b)
	if n > 0 {
		c.relay.download(int64(n))
	}
	if n > 0 && c.us != nil {
		c.us.download.Add(int64(n)) // 向入站写入 = 用户下载
	}
	return n, err
}

func (c *trackedConn) Close() error {
	first := c.closed.CompareAndSwap(false, true)
	if first {
		if c.us != nil {
			c.us.removeConn(c.sourceIP)
		}
		if c.relaySource != nil {
			c.relaySource()
		}
		c.tracker.removeConnRef(c.connID)
	}
	err := c.Conn.Close()
	if first {
		c.devicePermit.Release()
	}
	return err
}

// makeCountFunc builds a CountFunc for zero-copy byte counting via sing's
// ReadCounter/WriteCounter unwrap interfaces. 每次计数时读取当前限速设置。
func (c *trackedConn) makeCountFunc(counter *trafficCounter) N.CountFunc {
	return func(n int64) {
		counter.Add(n)
		_ = waitRate(c.ctx, c.currentLimiter(), int(n))
	}
}

func (c *trackedConn) UnwrapReader() (io.Reader, []N.CountFunc) {
	if c.us == nil {
		return c.Conn, nil
	}
	return c.Conn, []N.CountFunc{c.makeCountFunc(&c.us.upload), c.relay.upload} // 从入站读取 = 用户上传
}

func (c *trackedConn) UnwrapWriter() (io.Writer, []N.CountFunc) {
	if c.us == nil {
		return c.Conn, nil
	}
	return c.Conn, []N.CountFunc{c.makeCountFunc(&c.us.download), c.relay.download} // 向入站写入 = 用户下载
}

func (c *trackedConn) Upstream() any           { return c.Conn }
func (c *trackedConn) ReaderReplaceable() bool { return true }
func (c *trackedConn) WriterReplaceable() bool { return true }

// ─── trackedPacketConn (UDP / QUIC) ─────────────────────────────────────────

type trackedPacketConn struct {
	N.PacketConn
	tracker      *ConnTracker
	us           *userStats
	userID       int
	connID       string
	devicePermit *devicegate.Permit
	sourceIP     string
	limiter      *rate.Limiter
	ctx          context.Context
	closed       atomic.Bool
	relay        relayCounters
	// relaySource 回收中转入口按实际出网节点登记的来源，非入口连接为 nil。
	relaySource func()
}

func (c *trackedPacketConn) currentLimiter() *rate.Limiter {
	if c.us != nil {
		return c.us.rate.Load()
	}
	return c.limiter
}

func (c *trackedPacketConn) ReadPacket(buffer *buf.Buffer) (singM.Socksaddr, error) {
	dest, err := c.PacketConn.ReadPacket(buffer)
	if err == nil {
		n := int64(buffer.Len())
		c.relay.upload(n)
		if c.us != nil {
			c.us.upload.Add(n) // 从入站读取 = 用户上传
		}
		if waitErr := waitRate(c.ctx, c.currentLimiter(), int(n)); waitErr != nil {
			return dest, waitErr
		}
	}
	return dest, err
}

func (c *trackedPacketConn) WritePacket(buffer *buf.Buffer, dest singM.Socksaddr) error {
	n := int64(buffer.Len())

	// Apply rate limiting before write
	if err := waitRate(c.ctx, c.currentLimiter(), int(n)); err != nil {
		return err
	}

	err := c.PacketConn.WritePacket(buffer, dest)
	if err == nil {
		c.relay.download(n)
	}
	if err == nil && c.us != nil {
		c.us.download.Add(n) // 向入站写入 = 用户下载
	}
	return err
}

func (c *trackedPacketConn) Close() error {
	first := c.closed.CompareAndSwap(false, true)
	if first {
		if c.us != nil {
			c.us.removeConn(c.sourceIP)
		}
		if c.relaySource != nil {
			c.relaySource()
		}
		c.tracker.removeConnRef(c.connID)
	}
	err := c.PacketConn.Close()
	if first {
		c.devicePermit.Release()
	}
	return err
}

func (c *trackedPacketConn) makeCountFunc(counter *trafficCounter) N.CountFunc {
	return func(n int64) {
		counter.Add(n)
		_ = waitRate(c.ctx, c.currentLimiter(), int(n))
	}
}

func (c *trackedPacketConn) UnwrapPacketReader() (N.PacketReader, []N.CountFunc) {
	if c.us == nil {
		return c.PacketConn, nil
	}
	return c.PacketConn, []N.CountFunc{c.makeCountFunc(&c.us.upload), c.relay.upload} // 从入站读取 = 用户上传
}

func (c *trackedPacketConn) UnwrapPacketWriter() (N.PacketWriter, []N.CountFunc) {
	if c.us == nil {
		return c.PacketConn, nil
	}
	return c.PacketConn, []N.CountFunc{c.makeCountFunc(&c.us.download), c.relay.download} // 向入站写入 = 用户下载
}

func (c *trackedPacketConn) Upstream() any           { return c.PacketConn }
func (c *trackedPacketConn) ReaderReplaceable() bool { return true }

// 1.14 的 UDP 写入解包会先检查此值；保留包装层，才能提取计数和限速回调。
func (c *trackedPacketConn) WriterReplaceable() bool { return false }
