package singbox

import (
	"context"
	"net"
	"sync"

	mux "github.com/sagernet/sing-mux"
	"github.com/sagernet/sing-shadowsocks2/cipher"
	ss2022 "github.com/sagernet/sing-shadowsocks2/shadowaead_2022"
	"github.com/sagernet/sing/common/metadata"
)

func init() {
	cipher.RegisterMethod(ss2022.MethodList, func(ctx context.Context, name string, options cipher.MethodOptions) (cipher.Method, error) {
		method, err := ss2022.NewMethod(ctx, name, options)
		if err != nil {
			return nil, err
		}
		return ss2022MuxMethod{method}, nil
	})
}

type ss2022MuxMethod struct{ cipher.Method }

func (m ss2022MuxMethod) DialEarlyConn(conn net.Conn, destination metadata.Socksaddr) net.Conn {
	if destination != mux.Destination {
		return m.Method.DialEarlyConn(conn, destination)
	}
	return &ss2022MuxConn{Conn: conn, handshake: sync.OnceValues(func() (net.Conn, error) {
		return m.Method.DialConn(conn, destination)
	})}
}

// The multiplexer starts reading and writing concurrently. Finish the SS2022
// request before either uses its salt, and close the socket directly to
// interrupt pending I/O without touching the cipher's lazy reader or writer.
type ss2022MuxConn struct {
	net.Conn
	handshake func() (net.Conn, error)
}

func (c *ss2022MuxConn) Read(p []byte) (int, error) {
	stream, err := c.handshake()
	if err != nil {
		return 0, err
	}
	return stream.Read(p)
}

func (c *ss2022MuxConn) Write(p []byte) (int, error) {
	stream, err := c.handshake()
	if err != nil {
		return 0, err
	}
	return stream.Write(p)
}

// TCP Brutal needs the transport socket for congestion control.
func (c *ss2022MuxConn) Upstream() any { return c.Conn }
