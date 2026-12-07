package service

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/xtls/xray-core/transport/internet"
)

func TestProxyProtocolRequiresExplicitTrustedProxyPrefixes(t *testing.T) {
	trust := &internet.ProxyProtocolTrust{}
	ctx := internet.ContextWithProxyProtocolTrust(context.Background(), trust)
	listener, err := internet.ListenSystem(ctx, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, &internet.SocketConfig{AcceptProxyProtocol: true})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	remoteSeen := func() string {
		t.Helper()
		go func() {
			conn, err := net.Dial("tcp", listener.Addr().String())
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = io.WriteString(conn, "PROXY TCP4 203.0.113.9 127.0.0.1 40000 443\r\nhello")
			_ = conn.(*net.TCPConn).CloseWrite()
			_, _ = io.Copy(io.Discard, conn)
		}()
		conn, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		remote := conn.RemoteAddr().(*net.TCPAddr).IP.String()
		_, _ = io.ReadAll(conn)
		return remote
	}

	for _, tc := range []struct {
		name string
		node *model.NodeSpec
		want string
	}{
		{
			name: "explicit_trusted_proxy_ips",
			node: &model.NodeSpec{
				AcceptProxyProtocol: new(true),
				AccessPolicyVersion: 1,
				TrustedProxyIPs:     []string{"127.0.0.1/32"},
			},
			want: "203.0.113.9",
		},
		{
			name: "missing_trusted_proxy_ips_rejects_header",
			node: &model.NodeSpec{AcceptProxyProtocol: new(true)},
			want: "127.0.0.1",
		},
		{
			name: "disabled_switch_rejects_header",
			node: &model.NodeSpec{
				AcceptProxyProtocol: new(false),
				AccessPolicyVersion: 1,
				TrustedProxyIPs:     []string{"127.0.0.1/32"},
			},
			want: "127.0.0.1",
		},
		{
			name: "legacy_network_settings_ignored",
			node: &model.NodeSpec{
				AccessPolicyVersion: 1,
				TrustedProxyIPs:     []string{"127.0.0.1/32"},
				NetworkSettings:     map[string]any{"acceptProxyProtocol": true},
			},
			want: "127.0.0.1",
		},
		{
			name: "balancer_receiver_loopback_trusted",
			node: &model.NodeSpec{
				AcceptProxyProtocol: new(true),
				BalancerReceiver:    &balancer.ReceiverConfig{TrustedAddresses: []string{"127.0.0.1"}},
			},
			want: "203.0.113.9",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trust.Set(kernel.ProxyProtocolPrefixesForNode(tc.node))
			if got := remoteSeen(); got != tc.want {
				t.Fatalf("代理协议来源识别结果错误: got=%s want=%s", got, tc.want)
			}
		})
	}
}
