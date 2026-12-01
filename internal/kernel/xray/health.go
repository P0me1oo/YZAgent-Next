package xray

import (
	"context"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	"github.com/xtls/xray-core/common"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/transport"
	"net"
	"sync"
)

type healthProbeContextKey struct{}

func (x *Xray) ProbeDial(ctx context.Context, tag, network, address string) (net.Conn, error) {
	x.mu.Lock()
	inst := x.instance
	x.mu.Unlock()
	if inst == nil || !x.IsRunning() {
		return nil, fmt.Errorf("核心未运行")
	}
	dest, err := xnet.ParseDestination(network + ":" + address)
	if err != nil {
		return nil, err
	}
	if tag != "" {
		ctx = session.SetForcedOutboundTagToContext(ctx, tag)
	}
	ctx = context.WithValue(ctx, healthProbeContextKey{}, true)
	return xcore.Dial(ctx, inst, dest)
}

// BeginHealthProbe authorizes only this running instance. A replacement core
// starts with a closed gate and cannot inherit an earlier probe round.
func (x *Xray) BeginHealthProbe(ctx context.Context, destinations, sources []string) (func(), error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.running.Load() || x.limitDispatcher == nil || x.nodeConfig.HealthProbeIdentity() == nil {
		return nil, probeauth.ErrDenied
	}
	return x.limitDispatcher.probe.Begin(ctx, destinations, sources)
}

func (d *LimitDispatcher) isHealthProbe(ctx context.Context) bool {
	si := session.InboundFromContext(ctx)
	return si != nil && si.User != nil && (si.User.Email == userEmail(probeauth.UserID) || d.probeUUID != "" && si.User.Email == d.probeUUID)
}

// Keep the authenticated inbound and original routing context. The independent
// identity skips user limits and meters, but not route/source policy checks.
func (d *LimitDispatcher) admitHealthProbe(ctx context.Context, dest xnet.Destination) (context.Context, context.CancelFunc, func(), error) {
	if !d.relayAccess.Allows(relayAccessKey(ctx)) {
		return nil, nil, nil, probeauth.ErrDenied
	}
	si := session.InboundFromContext(ctx)
	if si == nil || si.Source.Address == nil || dest.Address == nil || dest.Network != xnet.Network_TCP || dest.Address.Family().IsDomain() {
		return nil, nil, nil, probeauth.ErrDenied
	}
	probeCtx, cancel := context.WithCancel(ctx)
	closeConnection := func() {
		cancel()
		if si.Conn != nil {
			_ = si.Conn.Close()
		}
	}
	release, err := d.probe.Admit("tcp", si.Source.Address.IP().String(), dest.NetAddr(), closeConnection)
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	return probeCtx, cancel, release, nil
}

func (d *LimitDispatcher) dispatchHealthProbe(ctx context.Context, dest xnet.Destination) (*transport.Link, error) {
	probeCtx, cancel, release, err := d.admitHealthProbe(ctx, dest)
	if err != nil {
		return nil, err
	}
	link, err := d.innerDisp.Dispatch(probeCtx, dest)
	if err != nil {
		release()
		cancel()
		return nil, err
	}
	reader, writer := link.Reader, link.Writer
	stop := context.AfterFunc(probeCtx, func() { common.Interrupt(reader); common.Interrupt(writer) })
	link.Writer = &closeTrackingWriter{Writer: link.Writer, onClose: func() { stop(); release(); cancel() }}
	return link, nil
}

func (d *LimitDispatcher) dispatchHealthProbeLink(ctx context.Context, dest xnet.Destination, link *transport.Link) error {
	probeCtx, cancel, release, err := d.admitHealthProbe(ctx, dest)
	if err != nil {
		return err
	}
	reader, writer := link.Reader, link.Writer
	stop := context.AfterFunc(probeCtx, func() { common.Interrupt(reader); common.Interrupt(writer) })
	var once sync.Once
	close := func() { once.Do(func() { stop(); release(); cancel() }) }
	link.Writer = &closeTrackingWriter{Writer: link.Writer, onClose: close}
	err = d.innerDisp.DispatchLink(probeCtx, dest, link)
	if err != nil {
		close()
	}
	return err
}
