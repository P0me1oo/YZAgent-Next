package xray

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	_ "unsafe"

	xrayDispatcher "github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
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
	ld.blockLog, _ = ctx.Value(blockLogContextKey{}).(*accesslog.Recorder)
	globalLimitDispatcher.Store(ld)
	nlog.Core().Debug("xray: limit dispatcher installed")
	return ld, nil
}

// LimitDispatcher wraps xray's DefaultDispatcher to enforce per-user
// admission checks before a request is dispatched into xray-core.
//
// Per-user IP refcounting, IPv6 /64 device normalization, concurrency/rate
// gates, relay source tracking, and cross-node devicegate permits are unified
// in kernel.SessionTracker.
type LimitDispatcher struct {
	probe             probeauth.Gate
	probeUUID         string
	blockLog          *accesslog.Recorder
	coreContext       context.Context
	relayAccess       kernel.RelayAccess
	relayConnectionID atomic.Uint64
	inner             interface{}
	innerDisp         routing.Dispatcher
	sessions          kernel.SessionTracker

	mu           sync.RWMutex
	deviceLimits map[string]int // email → max devices
	emailToUID   map[string]int // email → panel user ID

	connCount atomic.Int64 // total active links tracked by dispatcher

	relayRoutes  atomic.Pointer[map[net.Port]int]
	relayAliases atomic.Pointer[map[string]relayAlias]
	relayLanding atomic.Bool
}

func (d *LimitDispatcher) lookupAccount(email string) (uid int, limit int, hasLimit bool) {
	d.mu.RLock()
	uid = d.emailToUID[email]
	limit, hasLimit = d.deviceLimits[email]
	d.mu.RUnlock()
	return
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
		if email != "" {
			d.delConn(email, sourceIP)
		}
		permit.Release()
		return nil, err
	}

	var release func()
	if email != "" {
		release = d.trackLink(link, email, sourceIP, uid, isTCP, d.trackRelaySource(ctx, uid, sourceIP), access)
	}
	if !permit.Valid() {
		if release != nil {
			release()
		}
		cancel()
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
		return err
	}

	ctx, cancel := trackedConnectionContext(ctx, email != "" && (d.relayRoutes.Load() != nil || permit != nil))
	var release func()
	if email != "" {
		access := relayTrackingFor(ctx, cancel)
		access.devicePermit = permit
		release = d.trackLink(link, email, sourceIP, uid, isTCP, d.trackRelaySource(ctx, uid, sourceIP), access)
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

	uid, devLimit, hasDevLimit := d.lookupAccount(email)
	if rej, ok := d.sessions.AdmitLocal(uid, sourceIP, devLimit, hasDevLimit); !ok {
		if rej.Kind == model.ConnLimitKindDevice {
			nlog.Core().Info("xray: device limit exceeded", "email", email, "ip", sourceIP)
			return "", "", 0, false, errors.New("device limit exceeded for " + email)
		}
		nlog.Core().Info("xray: conn limit exceeded",
			"email", email, "ip", sourceIP, "kind", rej.Kind, "limit", rej.Limit, "observed", rej.Observed)
		return "", "", 0, false, errors.New("connection limit exceeded for " + email)
	}
	return email, sourceIP, uid, isTCP, nil
}

func (d *LimitDispatcher) acquireDevice(ctx context.Context, email, sourceIP string) (*devicegate.Permit, error) {
	if !d.sessions.DeviceGateEnabled() || email == "" {
		return nil, nil
	}
	uid, _, _ := d.lookupAccount(email)
	if uid <= 0 {
		return nil, errors.New("设备来源用户已失效")
	}
	return d.sessions.AcquireDevice(ctx, uid, sourceIP, func() bool {
		currentUID, _, _ := d.lookupAccount(email)
		return currentUID == uid
	})
}

func (d *LimitDispatcher) checkConnGate(email string, sources ...string) (int, string, int, int, bool) {
	if d.sessions.ConnLimiter() == nil {
		return 0, "", 0, 0, false
	}
	uid, _, _ := d.lookupAccount(email)
	if uid <= 0 {
		return 0, "", 0, 0, false
	}
	sourceIP := ""
	preRegistered := false
	if len(sources) > 0 {
		sourceIP = sources[0]
		preRegistered = !d.sessions.DeviceGateEnabled()
	}
	kind, limit, observed, rejected := d.sessions.AdmitConnOnly(uid, sourceIP, preRegistered)
	return uid, kind, limit, observed, rejected
}

func (d *LimitDispatcher) trackRelaySource(ctx context.Context, uid int, sourceIP string) func() {
	routes := d.relayRoutes.Load()
	if routes == nil || uid <= 0 {
		return nil
	}
	node := 0
	if si := session.InboundFromContext(ctx); si != nil {
		node = (*routes)[si.VlessRoute]
	}
	return d.sessions.TrackRelaySource(uid, node, sourceIP)
}

func (d *LimitDispatcher) trackLink(link *transport.Link, email, sourceIP string, _ int, _ bool, relayRelease func(), access ...relayTracking) func() {
	accessID := fmt.Sprint(d.relayConnectionID.Add(1))
	d.connCount.Add(1)

	onClose := func() {
		if len(access) > 0 {
			access[0].cancel()
		}
		d.relayAccess.Remove(accessID)
		d.delConn(email, sourceIP)
		if relayRelease != nil {
			relayRelease()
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

func (d *LimitDispatcher) SetDeviceGate(gate *devicegate.Manager) {
	d.sessions.SetDeviceGate(gate)
}

func (d *LimitDispatcher) SetRelayRoutes(routes map[net.Port]int) {
	if routes == nil {
		d.relayRoutes.Store(nil)
		return
	}
	d.relayRoutes.Store(&routes)
}

func (d *LimitDispatcher) RelayUserAlive() map[int]map[int]map[string]bool {
	return d.sessions.RelayUserAlive()
}

func (d *LimitDispatcher) ConnectionSnapshot() (map[int]int, map[int]map[int]int) {
	return d.sessions.ConnectionCounts()
}

func (d *LimitDispatcher) SetConnLimiter(limiter model.ConnLimiter) {
	d.sessions.SetConnLimiter(limiter)
}

func (d *LimitDispatcher) ResetConns() {
	d.sessions.Reset()
	d.connCount.Store(0)
}

func (d *LimitDispatcher) GetConnectionState() (aliveIPs map[int]map[string]bool, connCount int) {
	aliveIPs, _ = d.sessions.AliveSnapshot()
	connCount = int(d.connCount.Load())
	return
}

func (d *LimitDispatcher) checkDeviceLimit(email, sourceIP string, _ bool) bool {
	uid, limit, hasLimit := d.lookupAccount(email)
	return d.sessions.AdmitDeviceOnly(uid, sourceIP, limit, hasLimit)
}

func (d *LimitDispatcher) delConn(email, sourceIP string) {
	uid, _, _ := d.lookupAccount(email)
	d.sessions.ReleaseConn(uid, sourceIP)
}

type closeTrackingWriter struct {
	buf.Writer
	onClose func()
	closed  atomic.Bool
}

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
