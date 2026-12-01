package directwg_test

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/directwg"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/singbox"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/xray"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	M "github.com/sagernet/sing/common/metadata"
)

func TestIndependentWireGuardProbeHasNoCustomerOrAccounting(t *testing.T) {
	for _, name := range []string{"xray", "singbox"} {
		t.Run(name, func(t *testing.T) {
			private, public := keys(t)
			probePrivate, probePublic := keys(t)
			socket, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := socket.LocalAddr().(*net.UDPAddr).Port
			socket.Close()
			cfg := config.KernelConfig{Type: name, LogLevel: "error", ConfigDir: t.TempDir()}
			if name == "singbox" {
				cfg.CustomRoute = []map[string]any{{"action": "route", "outbound": "direct", "override_address": "127.0.0.1"}}
			} else {
				cfg.CustomOutbound = []map[string]any{{"protocol": "freedom", "tag": "direct", "settings": map[string]any{
					"redirect": "127.0.0.1:0", "finalRules": []map[string]any{{"action": "allow", "network": "tcp", "ip": []string{"127.0.0.1/32"}}},
				}}}
			}
			var base kernel.Kernel
			if name == "xray" {
				base = xray.New(cfg)
			} else {
				base = singbox.New(cfg)
			}
			core := directwg.Wrap(base)
			t.Cleanup(core.Stop)
			addresses := []string{"10.255.255.254/32"}
			node := &model.NodeSpec{
				Protocol: "wireguard", KernelType: name, ListenIP: "127.0.0.1", ServerPort: port,
				WireGuard: &panel.WireGuardConfig{PrivateKey: private, Address: []string{"10.0.0.1/32"}, MTU: 1420},
				HealthCheck: &healthcheck.Config{Enabled: true, Identity: &probeauth.Identity{
					UUID:      "00000000-0000-4000-8000-000000000001",
					WireGuard: &probeauth.WireGuardPeer{PublicKey: probePublic, Address: addresses},
				}},
			}
			if err := core.Start(t.Context(), node, nil, kernel.TLSCert{}); err != nil {
				t.Fatal(err)
			}
			target, _ := echoTargets(t)
			_, targetPort, _ := net.SplitHostPort(target)
			dest := net.JoinHostPort("198.51.100.10", targetPort)
			probe := core.(interface {
				BeginHealthProbe(context.Context, []string, []string) (func(), error)
			})
			end, err := probe.BeginHealthProbe(t.Context(), []string{dest}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			client := wgClient(t, probePrivate, public, port, addresses)
			exchange(t, client, "tcp", target)
			if _, _, err := core.UpdateUsers(nil); err != nil {
				t.Fatal(err)
			}
			exchange(t, client, "tcp", target)
			traffic, alive, count, err := core.GetUserTraffic(t.Context())
			if err != nil || len(traffic) != 0 || len(alive) != 0 || count != 0 {
				t.Fatalf("probe entered customer accounting: traffic=%v alive=%v count=%d err=%v", traffic, alive, count, err)
			}
			end()
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			conn, err := client.DialContext(ctx, "tcp", M.ParseSocksaddr(dest))
			if err == nil {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
				_, err = io.CopyN(conn, strings.NewReader("denied"), 6)
				if err == nil {
					_, err = io.ReadFull(conn, make([]byte, 6))
				}
			}
			if err == nil {
				t.Fatal("ended diagnostic identity still reached target")
			}
		})
	}
}
