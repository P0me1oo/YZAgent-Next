package singbox

import (
	"bytes"
	"context"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	singM "github.com/sagernet/sing/common/metadata"
	"io"
	"net"
)

type healthProbeContextKey struct{}

func (s *SingBox) ProbeDial(ctx context.Context, tag, network, address string) (net.Conn, error) {
	s.mu.RLock()
	instance := s.box
	s.mu.RUnlock()
	if instance == nil {
		return nil, fmt.Errorf("核心未运行")
	}
	if tag == "" {
		if network != "tcp" {
			return nil, fmt.Errorf("诊断路由仅支持 TCP")
		}
		client, peer := net.Pipe()
		probeContext := context.WithValue(ctx, healthProbeContextKey{}, true)
		stop := context.AfterFunc(ctx, func() { client.Close(); peer.Close() })
		instance.Router().RouteConnectionEx(probeContext, peer, adapter.InboundContext{Network: network, Destination: singM.ParseSocksaddr(address)}, func(error) { stop(); peer.Close() })
		return client, nil
	}
	out := instance.Outbound().Default()
	if tag != "" {
		var ok bool
		out, ok = instance.Outbound().Outbound(tag)
		if !ok {
			return nil, fmt.Errorf("出站不存在")
		}
	}
	if out == nil {
		return nil, fmt.Errorf("没有可用出站")
	}
	return out.DialContext(ctx, network, singM.ParseSocksaddr(address))
}

func (s *SingBox) BeginHealthProbe(ctx context.Context, destinations, sources []string) (func(), error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.box == nil || s.connTracker == nil || s.nodeConfig.HealthProbeIdentity() == nil {
		return nil, probeauth.ErrDenied
	}
	return s.connTracker.probe.Begin(ctx, destinations, sources)
}

func (t *ConnTracker) isHealthProbe(name string) bool {
	t.usersMu.RLock()
	defer t.usersMu.RUnlock()
	return t.probeNames[name]
}

// Take read-ahead data before any forwarding goroutine starts. CachedConn's
// ordinary Read and Close share its buffer without a lock; consuming it through
// ReadCached leaves the transport safe to revoke concurrently. The copy belongs
// only to the reader and is never touched by Close.
func prepareHealthProbeConn(conn net.Conn) net.Conn {
	cached, ok := conn.(interface{ ReadCached() *buf.Buffer })
	if !ok {
		return conn
	}
	initial := cached.ReadCached()
	if initial == nil {
		return conn
	}
	data := append([]byte(nil), initial.Bytes()...)
	initial.Release()
	return &healthProbeReaderConn{Conn: conn, reader: io.MultiReader(bytes.NewReader(data), conn)}
}

type healthProbeReaderConn struct {
	net.Conn
	reader io.Reader
}

func (c *healthProbeReaderConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
