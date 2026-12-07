package singbox

import (
	"context"
	"fmt"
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

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
)

// userStats 保存每用户的原子流量计数器与实时共享限速器。
// 连接准入、在线来源 IP 引用计数与并发门控统一委派给 kernel.SessionTracker。
type userStats struct {
	*userTraffic
	rate atomic.Pointer[rate.Limiter]
}

const connShardCount = 32

type connShard struct {
	mu    sync.RWMutex
	conns map[string]net.Conn
}

func connShardIndex(id string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return h & (connShardCount - 1)
}

type ConnTracker struct {
	probe           probeauth.Gate
	probeNames      map[string]bool
	blockLog        *accesslog.Recorder
	relayAccess     kernel.RelayAccess
	sessions        kernel.SessionTracker
	traffic         *trafficTotals
	usersMu         sync.RWMutex
	users           map[int]*userStats // userID → traffic & limiter stats
	uuidMap         map[string]int     // UUID/authName → userID
	connShards      [connShardCount]connShard
	identities      map[string]relayIdentity
	relayLoadKeys   map[string]int
	relayNodes      map[string]int
	relayEntry      bool
	relayAccounting bool
	anonymous       bool // 普通 WG 和私有中转落地由外层认证，不具有面板用户名称。

	idCounter atomic.Int64

	speedLimitFunc  atomic.Pointer[func(uuid string) *rate.Limiter]
	deviceLimitFunc atomic.Pointer[func(uuid string) (int, bool)]
}

// NewConnTracker creates a tracker.
func NewConnTracker(_ int) *ConnTracker {
	return &ConnTracker{
		traffic: newTrafficTotals(),
		users:   make(map[int]*userStats),
		uuidMap: make(map[string]int),
	}
}

func (t *ConnTracker) SetSpeedLimitFunc(fn func(uuid string) *rate.Limiter) {
	if fn == nil {
		t.speedLimitFunc.Store(nil)
	} else {
		t.speedLimitFunc.Store(&fn)
	}
	t.RefreshSpeedLimits()
}

func (t *ConnTracker) RefreshSpeedLimits() {
	fn := t.speedLimitFunc.Load()
	t.usersMu.RLock()
	defer t.usersMu.RUnlock()
	seen := make(map[int]struct{}, len(t.users))
	for name, uid := range t.uuidMap {
		if _, done := seen[uid]; done {
			continue
		}
		us := t.users[uid]
		if us == nil {
			continue
		}
		seen[uid] = struct{}{}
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

func (t *ConnTracker) SetDeviceLimitFunc(fn func(uuid string) (int, bool)) {
	t.deviceLimitFunc.Store(&fn)
}

func (t *ConnTracker) SetDeviceGate(gate *devicegate.Manager) {
	t.sessions.SetDeviceGate(gate)
}

func (t *ConnTracker) SetConnLimiter(limiter model.ConnLimiter) {
	t.sessions.SetConnLimiter(limiter)
}

func (t *ConnTracker) SetUserMap(m map[string]int) {
	ids := make([]int, 0, len(m))
	t.usersMu.Lock()
	t.uuidMap = m
	for _, uid := range m {
		if uid > 0 {
			ids = append(ids, uid)
		}
		if _, ok := t.users[uid]; !ok {
			t.users[uid] = &userStats{userTraffic: t.traffic.user(uid)}
		}
	}
	t.usersMu.Unlock()
	t.sessions.EnsureUsers(ids...)
	t.RefreshSpeedLimits()
}

func (t *ConnTracker) admitConnection(ctx context.Context, authName, uuid string, uid int, us *userStats, sourceIP, protoLabel string) (*devicegate.Permit, bool) {
	var devLimit int
	var hasDevLimit bool
	if dlf := t.deviceLimitFunc.Load(); dlf != nil && *dlf != nil {
		devLimit, hasDevLimit = (*dlf)(uuid)
	}
	if rej, ok := t.sessions.AdmitLocal(uid, sourceIP, devLimit, hasDevLimit); !ok {
		if rej.Kind == model.ConnLimitKindDevice {
			nlog.Core().Info("singbox: device limit gate-keep, rejecting "+protoLabel+"connection",
				"user_id", uid, "ip", sourceIP, "limit", rej.Limit)
		} else {
			nlog.Core().Info("singbox: conn limit gate-keep, rejecting "+protoLabel+"connection",
				"user_id", uid, "ip", sourceIP, "kind", rej.Kind, "limit", rej.Limit, "observed", rej.Observed)
		}
		return nil, false
	}

	permit, err := t.sessions.AcquireDevice(ctx, uid, sourceIP, func() bool {
		if us == nil {
			return true
		}
		t.usersMu.RLock()
		valid := t.users[uid] == us && t.uuidMap[authName] == uid
		t.usersMu.RUnlock()
		return valid
	})
	if err != nil {
		return nil, false
	}
	return permit, true
}

// ─── adapter.ConnectionTracker ──────────────────────────────────────────────

func (t *ConnTracker) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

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
	permit, admitted := t.admitConnection(ctx, metadata.User, uuid, uid, us, sourceIP, "")
	if !admitted {
		_ = conn.Close()
		return conn
	}
	connID := t.nextID()

	var lim *rate.Limiter
	if us == nil {
		if slf := t.speedLimitFunc.Load(); slf != nil && *slf != nil {
			lim = (*slf)(uuid)
		}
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
	t.storeConnRef(connID, wrapped)
	registered := true
	if t.relayAccess.Enabled() {
		registered = t.relayAccess.Register(connID, metadata.User, wrapped.closeVoid)
		if !registered {
			_ = wrapped.Close()
		}
	}
	if permit != nil {
		permit.Bind(wrapped.closeVoid)
	}
	if registered && permit.Valid() {
		t.recordBlock(ctx, uid, metadata, outbound, "tcp")
	}
	return wrapped
}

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
	permit, admitted := t.admitConnection(ctx, metadata.User, uuid, uid, us, sourceIP, "UDP ")
	if !admitted {
		_ = conn.Close()
		return conn
	}
	if capture, ok := conn.(interface{ SetDHTBlockContext(context.Context) }); ok {
		blockCtx := ctx
		if uid > 0 {
			blockCtx = accesslog.ContextWithUser(ctx, uid)
		}
		capture.SetDHTBlockContext(blockCtx)
	}
	connID := t.nextID()

	var lim *rate.Limiter
	if us == nil {
		if slf := t.speedLimitFunc.Load(); slf != nil && *slf != nil {
			lim = (*slf)(uuid)
		}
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
	registered := true
	if t.relayAccess.Enabled() {
		registered = t.relayAccess.Register(connID, metadata.User, wrapped.closeVoid)
		if !registered {
			_ = wrapped.Close()
		}
	}
	if permit != nil {
		permit.Bind(wrapped.closeVoid)
	}
	if registered && permit.Valid() {
		t.recordBlock(ctx, uid, metadata, outbound, "udp")
	}
	return wrapped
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

func (t *ConnTracker) GetUserTraffic() (traffic map[int][2]int64, aliveIPs map[int]map[string]bool, connCount int) {
	t.usersMu.RLock()
	traffic = make(map[int][2]int64, len(t.users))
	for uid, us := range t.users {
		up := us.upload.Load()
		down := us.download.Load()
		if up > 0 || down > 0 {
			traffic[uid] = [2]int64{up, down}
		}
	}
	t.usersMu.RUnlock()
	aliveIPs, connCount = t.sessions.AliveSnapshot()
	return
}

func (t *ConnTracker) CloseByID(id string) bool {
	shard := &t.connShards[connShardIndex(id)]
	shard.mu.RLock()
	conn, ok := shard.conns[id]
	shard.mu.RUnlock()
	if !ok {
		return false
	}
	if conn != nil {
		conn.Close()
	}
	return true
}

func (t *ConnTracker) CloseByUUID(_ string) int {
	return 0
}

func (t *ConnTracker) ActiveCount() int {
	return t.sessions.ActiveCount()
}

func (t *ConnTracker) storeConnRef(connID string, conn net.Conn) {
	shard := &t.connShards[connShardIndex(connID)]
	shard.mu.Lock()
	if shard.conns == nil {
		shard.conns = make(map[string]net.Conn)
	}
	shard.conns[connID] = conn
	shard.mu.Unlock()
}

func (t *ConnTracker) removeConnRef(connID string) {
	t.relayAccess.Remove(connID)
	shard := &t.connShards[connShardIndex(connID)]
	shard.mu.Lock()
	delete(shard.conns, connID)
	shard.mu.Unlock()
}

// ─── trackedConn (TCP) ──────────────────────────────────────────────────────

var rateTimerPool = sync.Pool{}

func acquireRateTimer(d time.Duration) *time.Timer {
	if v := rateTimerPool.Get(); v != nil {
		t := v.(*time.Timer)
		t.Reset(d)
		return t
	}
	return time.NewTimer(d)
}

func releaseRateTimer(t *time.Timer) {
	t.Stop()
	rateTimerPool.Put(t)
}

type trackedConn struct {
	net.Conn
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
	relaySource  func()
}

func waitRate(ctx context.Context, lim *rate.Limiter, n int) error {
	if lim == nil || n <= 0 {
		return nil
	}
	var timer *time.Timer
	defer func() {
		if timer != nil {
			releaseRateTimer(timer)
		}
	}()
	for n > 0 {
		burst := lim.Burst()
		if burst <= 0 {
			return fmt.Errorf("invalid rate limiter burst")
		}
		chunk := min(n, burst)
		now := time.Now()
		resv := lim.ReserveN(now, chunk)
		if !resv.OK() {
			return fmt.Errorf("rate limiter burst changed during reservation")
		}
		if delay := resv.DelayFrom(now); delay > 0 {
			if err := ctx.Err(); err != nil {
				resv.CancelAt(now)
				return err
			}
			if timer == nil {
				timer = acquireRateTimer(delay)
			} else {
				timer.Reset(delay)
			}
			select {
			case <-timer.C:
			case <-ctx.Done():
				resv.Cancel()
				return ctx.Err()
			}
		}
		n -= chunk
	}
	return nil
}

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
			c.us.upload.Add(int64(n))
		}
		if waitErr := waitRate(c.ctx, lim, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func (c *trackedConn) Write(b []byte) (int, error) {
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
		c.us.download.Add(int64(n))
	}
	return n, err
}

func (c *trackedConn) closeVoid() {
	_ = c.Close()
}

func (c *trackedConn) Close() error {
	first := c.closed.CompareAndSwap(false, true)
	if first {
		if c.userID > 0 {
			c.tracker.sessions.ReleaseConn(c.userID, c.sourceIP)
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
	return c.Conn, []N.CountFunc{c.makeCountFunc(&c.us.upload), c.relay.upload}
}

func (c *trackedConn) UnwrapWriter() (io.Writer, []N.CountFunc) {
	if c.us == nil {
		return c.Conn, nil
	}
	return c.Conn, []N.CountFunc{c.makeCountFunc(&c.us.download), c.relay.download}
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
	relaySource  func()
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
			c.us.upload.Add(n)
		}
		if waitErr := waitRate(c.ctx, c.currentLimiter(), int(n)); waitErr != nil {
			return dest, waitErr
		}
	}
	return dest, err
}

func (c *trackedPacketConn) WritePacket(buffer *buf.Buffer, dest singM.Socksaddr) error {
	n := int64(buffer.Len())
	if err := waitRate(c.ctx, c.currentLimiter(), int(n)); err != nil {
		return err
	}

	err := c.PacketConn.WritePacket(buffer, dest)
	if err == nil {
		c.relay.download(n)
	}
	if err == nil && c.us != nil {
		c.us.download.Add(n)
	}
	return err
}

func (c *trackedPacketConn) closeVoid() {
	_ = c.Close()
}

func (c *trackedPacketConn) Close() error {
	first := c.closed.CompareAndSwap(false, true)
	if first {
		if c.userID > 0 {
			c.tracker.sessions.ReleaseConn(c.userID, c.sourceIP)
		}
		if c.relaySource != nil {
			c.relaySource()
		}
		c.tracker.relayAccess.Remove(c.connID)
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
	return c.PacketConn, []N.CountFunc{c.makeCountFunc(&c.us.upload), c.relay.upload}
}

func (c *trackedPacketConn) UnwrapPacketWriter() (N.PacketWriter, []N.CountFunc) {
	if c.us == nil {
		return c.PacketConn, nil
	}
	return c.PacketConn, []N.CountFunc{c.makeCountFunc(&c.us.download), c.relay.download}
}

func (c *trackedPacketConn) Upstream() any           { return c.PacketConn }
func (c *trackedPacketConn) ReaderReplaceable() bool { return true }
func (c *trackedPacketConn) WriterReplaceable() bool { return false }
