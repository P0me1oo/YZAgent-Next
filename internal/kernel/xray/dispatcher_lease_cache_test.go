package xray

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate/gatetest"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"
)

func TestLeaseCacheExpiryClosesXrayTransport(t *testing.T) {
	gate := gatetest.Manager(t, &gatetest.Remote{CacheDuration: 300 * time.Millisecond})
	gate.SetUsers([]int{1})
	dispatcher := newTestDispatcher()
	dispatcher.innerDisp = &admissionDispatcher{}
	dispatcher.UpdateLimits(map[string]int{userEmail(1): 1}, nil, nil)
	dispatcher.deviceGate.Store(gate)
	server, peer := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = peer.Close() })
	ctx := session.ContextWithInbound(t.Context(), &session.Inbound{User: &protocol.MemoryUser{Email: userEmail(1)},
		Conn: server, Source: xnet.TCPDestination(xnet.ParseAddress("8.8.8.8"), 12345)})
	link, err := dispatcher.Dispatch(ctx, xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), 443))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Writer.(*closeTrackingWriter).Close() })
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("许可到期没有关闭 Xray 连接：%v", err)
	}
	deadline := time.Now().Add(time.Second)
	for len(gate.Snapshot().Sources) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	_, count := dispatcher.GetConnectionState()
	if count != 0 || len(gate.Snapshot().Sources) != 0 {
		t.Fatal("关闭后设备或连接计数未归还")
	}
}

type interruptibleReader struct {
	interrupted atomic.Bool
}

func (r *interruptibleReader) ReadMultiBuffer() (buf.MultiBuffer, error) { return nil, io.EOF }
func (r *interruptibleReader) Interrupt()                                { r.interrupted.Store(true) }

type interruptibleWriter struct {
	interrupted atomic.Bool
	closed      atomic.Bool
}

func (w *interruptibleWriter) WriteMultiBuffer(mb buf.MultiBuffer) error {
	buf.ReleaseMulti(mb)
	return nil
}
func (w *interruptibleWriter) Close() error { w.closed.Store(true); return nil }
func (w *interruptibleWriter) Interrupt()   { w.interrupted.Store(true) }

type expiringDispatchInner struct {
	routing.Dispatcher
	onDispatch    func(context.Context)
	dispatchedCtx context.Context
	reader        *interruptibleReader
	writer        *interruptibleWriter
}

func (d *expiringDispatchInner) Dispatch(ctx context.Context, _ xnet.Destination) (*transport.Link, error) {
	d.dispatchedCtx = ctx
	d.reader = &interruptibleReader{}
	d.writer = &interruptibleWriter{}
	if d.onDispatch != nil {
		d.onDispatch(ctx)
	}
	return &transport.Link{Reader: d.reader, Writer: d.writer}, nil
}

func TestDispatchInvalidPermitReleasesTrackedCountersAndPipes(t *testing.T) {
	gate := gatetest.Manager(t, &gatetest.Remote{CacheDuration: 35 * time.Millisecond})
	gate.SetUsers([]int{1})

	dispatcher := newTestDispatcher()
	dispatcher.UpdateLimits(map[string]int{userEmail(1): 1}, nil, nil)
	dispatcher.deviceGate.Store(gate)
	dispatcher.SetRelayRoutes(map[xnet.Port]int{0: 9})
	cl := limiter.New()
	cl.UpdateUsers([]model.UserSpec{{ID: 1, ConnLimit: 1}})
	dispatcher.SetConnLimiter(cl)

	inner := &expiringDispatchInner{
		onDispatch: func(context.Context) {
			// Wait past the 35ms lease cache deadline so !permit.Valid() triggers on return.
			time.Sleep(55 * time.Millisecond)
		},
	}
	dispatcher.innerDisp = inner

	server, peer := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = peer.Close() })
	ctx := session.ContextWithInbound(t.Context(), &session.Inbound{
		User:   &protocol.MemoryUser{Email: userEmail(1)},
		Conn:   server,
		Source: xnet.TCPDestination(xnet.ParseAddress("8.8.8.8"), 12345),
	})
	dest := xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), 443)

	link, err := dispatcher.Dispatch(ctx, dest)
	if !errors.Is(err, devicegate.ErrRevoked) || link != nil {
		t.Fatalf("Dispatch() = (%v, %v), want (nil, ErrRevoked)", link, err)
	}
	if !errors.Is(inner.dispatchedCtx.Err(), context.Canceled) {
		t.Fatalf("dispatched context err = %v, want Canceled", inner.dispatchedCtx.Err())
	}
	if !inner.reader.interrupted.Load() || !inner.writer.interrupted.Load() {
		t.Fatalf("expected link pipes interrupted on revoked permit: reader=%v writer=%v",
			inner.reader.interrupted.Load(), inner.writer.interrupted.Load())
	}
	if got := dispatcher.userConnCounter(1).Load(); got != 0 {
		t.Fatalf("concurrent connection quota leaked: %d", got)
	}
	alive, connCount := dispatcher.GetConnectionState()
	counts, relayCounts := dispatcher.ConnectionSnapshot()
	if connCount != 0 || len(alive) != 0 || len(counts) != 0 || len(relayCounts) != 0 {
		t.Fatalf("tracked connection state leaked: connCount=%d alive=%v counts=%v relay=%v",
			connCount, alive, counts, relayCounts)
	}
	if len(gate.Snapshot().Sources) != 0 {
		t.Fatalf("device permit leaked: %+v", gate.Snapshot().Sources)
	}

	// Next connection with ConnLimit=1 must be admitted immediately without quota exhaustion.
	inner.onDispatch = nil
	nextServer, nextPeer := net.Pipe()
	t.Cleanup(func() { _ = nextServer.Close(); _ = nextPeer.Close() })
	nextCtx := session.ContextWithInbound(t.Context(), &session.Inbound{
		User:   &protocol.MemoryUser{Email: userEmail(1)},
		Conn:   nextServer,
		Source: xnet.TCPDestination(xnet.ParseAddress("8.8.4.4"), 12346),
	})
	nextLink, err := dispatcher.Dispatch(nextCtx, dest)
	if err != nil {
		t.Fatalf("subsequent Dispatch failed due to leaked quota: %v", err)
	}
	_ = nextLink.Writer.(*closeTrackingWriter).Close()
}
