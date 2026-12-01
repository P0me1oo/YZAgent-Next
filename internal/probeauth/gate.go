// Package probeauth confines the dedicated diagnostic identity to a short-lived
// set of TCP destinations and source addresses. Knowing its credential alone
// never authorizes a connection.
package probeauth

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

const UserID = -1
const MaxDuration = 30 * time.Second

var ErrDenied = errors.New("system probe is not authorized")

type Identity struct {
	UUID        string         `json:"uuid"`
	WireGuard   *WireGuardPeer `json:"wireguard,omitempty"`
	RelayRoutes []int          `json:"relay_routes"`
}

type WireGuardPeer struct {
	PublicKey string   `json:"public_key"`
	Address   []string `json:"address"`
}

type Gate struct {
	mu     sync.Mutex
	active *round
}

type round struct {
	ctx          context.Context
	cancel       context.CancelFunc
	destinations map[netip.AddrPort]bool
	sources      map[netip.Addr]bool
	connections  map[*connection]func()
}
type connection struct{ marker byte }

// Begin replaces the previous round. The caller has already verified that the
// destinations are suitable probe endpoints; this boundary accepts numeric
// addresses only, so DNS cannot expand the grant afterwards.
func (g *Gate) Begin(ctx context.Context, destinations, sources []string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := &round{destinations: make(map[netip.AddrPort]bool), sources: make(map[netip.Addr]bool), connections: make(map[*connection]func())}
	for _, raw := range destinations {
		addr, err := netip.ParseAddrPort(raw)
		if err != nil || addr.Port() == 0 || addr.Addr().IsUnspecified() || addr.Addr().IsMulticast() {
			return nil, ErrDenied
		}
		r.destinations[netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())] = true
	}
	for _, raw := range sources {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.IsUnspecified() || addr.IsMulticast() {
			return nil, ErrDenied
		}
		r.sources[addr.Unmap()] = true
	}
	if len(r.destinations) == 0 || len(r.sources) == 0 {
		return nil, ErrDenied
	}
	r.ctx, r.cancel = context.WithTimeout(ctx, MaxDuration)
	g.mu.Lock()
	previous := g.active
	g.active = r
	g.mu.Unlock()
	g.finish(previous)
	context.AfterFunc(r.ctx, func() { g.finish(r) })
	return func() { g.finish(r) }, nil
}

// Admit atomically checks a grant and registers its connection for revocation.
// release unregisters a naturally closed connection; ending the round closes
// all remaining connections without holding the gate mutex.
func (g *Gate) Admit(network, source, destination string, closeConnection func()) (func(), error) {
	if g == nil || network != "tcp" || closeConnection == nil {
		return nil, ErrDenied
	}
	ip, err := netip.ParseAddr(source)
	if err != nil {
		return nil, ErrDenied
	}
	dest, err := netip.ParseAddrPort(destination)
	if err != nil {
		return nil, ErrDenied
	}
	dest = netip.AddrPortFrom(dest.Addr().Unmap(), dest.Port())
	g.mu.Lock()
	r := g.active
	if r == nil || r.ctx.Err() != nil || !r.sources[ip.Unmap()] || !r.destinations[dest] {
		g.mu.Unlock()
		return nil, ErrDenied
	}
	c := &connection{}
	r.connections[c] = closeConnection
	g.mu.Unlock()
	return func() { g.mu.Lock(); delete(r.connections, c); g.mu.Unlock() }, nil
}

func (g *Gate) Reset() {
	if g == nil {
		return
	}
	g.mu.Lock()
	r := g.active
	g.mu.Unlock()
	g.finish(r)
}

func (g *Gate) finish(r *round) {
	if r == nil {
		return
	}
	g.mu.Lock()
	if g.active == r {
		g.active = nil
	}
	closeConnections := r.connections
	r.connections = nil
	g.mu.Unlock()
	r.cancel()
	for _, closeConnection := range closeConnections {
		closeConnection()
	}
}

// TrackConn retains the original byte path without adding user accounting.
func (g *Gate) TrackConn(network, source, destination string, conn net.Conn) (net.Conn, error) {
	wrapped := &probeConn{Conn: conn}
	release, err := g.Admit(network, source, destination, func() { _ = wrapped.Close() })
	if err != nil {
		_ = wrapped.Close()
		return wrapped, err
	}
	wrapped.stateMu.Lock()
	wrapped.release = release
	closed := wrapped.closed
	wrapped.stateMu.Unlock()
	if closed {
		release()
	}
	return wrapped, nil
}

type probeConn struct {
	net.Conn
	stateMu    sync.Mutex
	release    func()
	closed     bool
	closeOnce  sync.Once
	closeError error
}

func (c *probeConn) Read(p []byte) (int, error) {
	c.stateMu.Lock()
	closed := c.closed
	c.stateMu.Unlock()
	if closed {
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Read(p)
	c.stateMu.Lock()
	closed = c.closed
	c.stateMu.Unlock()
	if closed {
		return 0, net.ErrClosed
	}
	return n, err
}

func (c *probeConn) Close() error {
	c.closeOnce.Do(func() {
		c.stateMu.Lock()
		c.closed = true
		release := c.release
		c.stateMu.Unlock()
		if release != nil {
			release()
		}
		c.closeError = c.Conn.Close()
	})
	return c.closeError
}

// AllowsSource is for an already authenticated WireGuard peer's outer packet
// admission. Destination restrictions still apply to every decrypted flow.
func (g *Gate) AllowsSource(source string) bool {
	if g == nil {
		return false
	}
	ip, err := netip.ParseAddr(source)
	if err != nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.active
	return r != nil && r.ctx.Err() == nil && r.sources[ip.Unmap()]
}
