package singbox

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestMultiplexRuntime(t *testing.T) {
	for _, tc := range []struct{ protocol, mux string }{
		{"vless", "smux"}, {"vmess", "h2mux"}, {"trojan", "yamux"}, {"shadowsocks2022-128", "smux"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			node := runtimeNode(t, tc.protocol)
			if node.Protocol == "trojan" {
				node.TLS = 1
			}
			if err := json.Unmarshal([]byte(`{"multiplex":{"enabled":true,"padding":true}}`), node); err != nil {
				t.Fatal(err)
			}
			user := runtimeUser(t, 101)
			users := []model.UserSpec{user}
			cert := runtimeCertificate(t)
			core := New(config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()})
			if err := core.Start(t.Context(), node, users, cert); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(core.Stop)
			opts := runtimeClientOptions(t, node, user)
			opts["multiplex"] = M{"enabled": true, "protocol": tc.mux, "max_connections": 1, "padding": true}
			client, echo := runtimeOutbound(t, opts), runtimeEcho(t)
			first := runtimeDial(t, client, echo)
			second := runtimeDial(t, client, echo)
			runtimeExchange(t, first)
			runtimeExchange(t, second)
			first.Close()
			runtimeExchange(t, second)
			second.Close()
			runtimeExchange(t, runtimeDial(t, runtimeClient(t, node, user), echo))
			next := node.Clone()
			next.Multiplex = nil
			if err := core.Reload(t.Context(), next, users, cert); err != nil {
				t.Fatal(err)
			}
			runtimeReject(t, runtimeOutbound(t, opts), echo)
			runtimeExchange(t, runtimeDial(t, runtimeClient(t, next, user), echo))
		})
	}
}

func TestTCPBrutalHandshake(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("TCP Brutal 服务端需要 Linux")
	}
	node := runtimeNode(t, "shadowsocks2022-128")
	node.Multiplex = &model.MultiplexConfig{Enabled: true, Brutal: &model.BrutalConfig{Enabled: true, UpMbps: 70, DownMbps: 9}}
	user := runtimeUser(t, 101)
	core := New(config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()})
	if err := core.Start(t.Context(), node, []model.UserSpec{user}, kernel.TLSCert{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Stop)
	opts := runtimeClientOptions(t, node, user)
	opts["multiplex"] = M{"enabled": true, "brutal": M{"enabled": true, "up_mbps": 9, "down_mbps": 70}}
	conn, err := runtimeConnect(t.Context(), runtimeOutbound(t, opts), runtimeEcho(t))
	if err != nil {
		if strings.Contains(err.Error(), "setsockopt IPPROTO_TCP TCP_CONGESTION brutal: no such file") {
			t.Skip("服务端收到 Brutal 协商请求，当前系统缺少 tcp-brutal 内核模块")
		}
		t.Fatal(err)
	}
	defer conn.Close()
	runtimeExchange(t, conn)
}
