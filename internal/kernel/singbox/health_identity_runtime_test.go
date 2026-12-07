//go:build integration && with_quic

package singbox

import (
	"context"
	"io"
	"net"
	"strconv"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
	singM "github.com/sagernet/sing/common/metadata"
)

func TestIndependentHealthIdentityForwarding(t *testing.T) {
	for _, kind := range []string{"xray", "singbox"} {
		t.Run(kind, func(t *testing.T) {
			node := runtimeNode(t, "vless")
			user := runtimeUser(t, probeauth.UserID)
			node.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &model.HealthProbeIdentity{UUID: user.UUID}}
			echo := runtimeEcho(t)
			core := relayStartCore(t, kind, node, nil, kernel.TLSCert{}, echo.String())
			forward, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { forward.Close() })
			go func() {
				for {
					client, err := forward.Accept()
					if err != nil {
						return
					}
					go func() {
						defer client.Close()
						remote, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(node.ServerPort)))
						if err != nil {
							return
						}
						defer remote.Close()
						done := make(chan struct{})
						go func() { _, _ = io.Copy(remote, client); close(done) }()
						_, _ = io.Copy(client, remote)
						_ = client.Close()
						_ = remote.Close()
						<-done
					}()
				}
			}()
			clientNode := *node
			clientNode.ServerPort = forward.Addr().(*net.TCPAddr).Port
			client := runtimeClient(t, &clientNode, user)
			dest := singM.ParseSocksaddr("8.8.8.8:443")
			end, err := core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{dest.String()}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			runtimeExchange(t, runtimeDial(t, client, dest))
			traffic, alive, count, err := core.GetUserTraffic(t.Context())
			if err != nil || len(traffic) != 0 || len(alive) != 0 || count != 0 {
				t.Fatal("forwarded probe entered customer accounting")
			}
			end()
			runtimeReject(t, client, dest)
		})
	}
}

type probeAuthorizer interface {
	BeginHealthProbe(context.Context, []string, []string) (func(), error)
}

func TestIndependentHealthIdentityRuntime(t *testing.T) {
	for _, kind := range []string{"xray", "singbox"} {
		protocols := []string{"vmess", "vless", "trojan", "shadowsocks", "shadowsocks2022-128", "socks", "http"}
		if kind == "singbox" {
			protocols = append(protocols, "anytls", "mieru", "hysteria2", "tuic")
		}
		for _, protocol := range protocols {
			t.Run(kind+"/"+protocol, func(t *testing.T) {
				node := runtimeNode(t, protocol)
				node.CustomRoutes = nil
				identity := runtimeUser(t, probeauth.UserID)
				node.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &model.HealthProbeIdentity{UUID: identity.UUID}}
				certificate := runtimeCertificate(t)
				echo := runtimeEcho(t)
				core := relayStartCore(t, kind, node, nil, certificate, echo.String())
				target := singM.ParseSocksaddr("8.8.8.8:443")
				client := runtimeClient(t, node, identity)
				if protocol == "trojan" {
					client = runtimeClientWithTLS(t, node, identity, map[string]any{"enabled": true, "insecure": true, "server_name": "localhost", "alpn": []string{"h2", "http/1.1"}})
				}
				runtimeReject(t, client, target)
				authorize := func(sources []string) func() {
					end, err := core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, sources)
					if err != nil {
						t.Fatal(err)
					}
					return end
				}
				end := authorize([]string{"127.0.0.2"})
				runtimeReject(t, client, target)
				end()
				end = authorize([]string{"127.0.0.1"})
				conn := runtimeDial(t, client, target)
				runtimeExchange(t, conn)
				traffic, ips, count, err := core.GetUserTraffic(t.Context())
				if err != nil || len(traffic) != 0 || len(ips) != 0 || count != 0 {
					t.Fatalf("system probe entered user accounting: traffic=%v ips=%v count=%d err=%v", traffic, ips, count, err)
				}
				other := singM.ParseSocksaddr("8.8.4.4:443")
				runtimeReject(t, client, other)
				end()
				if runtimeExchangeResult(conn) == nil {
					t.Fatal("round end kept old connection alive")
				}
				user := runtimeUser(t, 801)
				if _, _, err := core.UpdateUsers([]model.UserSpec{user}); err != nil {
					t.Fatal(err)
				}
				if _, _, err := core.UpdateUsers([]model.UserSpec{user}); err != nil {
					t.Fatal(err)
				}
				end = authorize([]string{"127.0.0.1"})
				runtimeExchange(t, runtimeDial(t, client, target))
				end()
				if _, _, err := core.UpdateUsers(nil); err != nil {
					t.Fatal(err)
				}
				if !core.IsRunning() {
					t.Fatal("removing last real user stopped system probe")
				}
				end = authorize([]string{"127.0.0.1"})
				runtimeExchange(t, runtimeDial(t, client, target))
				end()
				disabled := *node
				disabled.HealthCheck = &model.HealthCheckConfig{Enabled: false}
				if err := core.Reload(t.Context(), &disabled, []model.UserSpec{user}, certificate); err != nil {
					t.Fatal(err)
				}
				if _, err := core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"}); err == nil {
					t.Fatal("disabled diagnostics authorized")
				}
				runtimeReject(t, client, target)
			})
		}
	}
}

func TestIndependentHealthIdentityRelayAndSourcePolicy(t *testing.T) {
	for _, kind := range []string{"xray", "singbox"} {
		t.Run(kind, func(t *testing.T) {
			landing := runtimeNode(t, "vless")
			landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: "vless", Proxy: &model.RelayProxyConfig{ID: runtimeUser(t, 900).UUID, Network: "tcp", Encryption: "none"}}
			relayStartCore(t, "singbox", landing, nil, kernel.TLSCert{}, relayMarkerEcho(t, "landing"))
			entry := runtimeNode(t, "vless")
			identity := runtimeUser(t, probeauth.UserID)
			entry.Relay = &model.RelayConfig{Mode: "entry", RouteID: 11, Accounting: "routes", Children: []model.RelayChild{{NodeID: 7, Tag: "relay-7", RouteID: 12, Protocol: "vless", Address: "127.0.0.1", Port: landing.ServerPort, Proxy: landing.Relay.Proxy}}}
			entry.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &model.HealthProbeIdentity{UUID: identity.UUID, RelayRoutes: []int{12}}}
			core := relayStartCore(t, kind, entry, nil, kernel.TLSCert{}, relayMarkerEcho(t, "direct"))
			target := singM.ParseSocksaddr("198.51.100.10:80")
			identity.UUID = model.RelayCredential(identity, 12)
			client := runtimeClient(t, entry, identity)
			end, err := core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			relayMarkerExchange(t, client, "landing", "tcp")
			relayMarkerReject(t, client, "udp")
			traffic, ips, count, _ := core.GetUserTraffic(t.Context())
			relay, _ := core.(kernel.RelayTelemetry).GetRelayUserTraffic(t.Context())
			if len(traffic) != 0 || len(ips) != 0 || count != 0 || len(relay) != 0 {
				t.Fatalf("probe charged: traffic=%v ips=%v count=%d relay=%v", traffic, ips, count, relay)
			}
			forbidden := identity
			forbidden.UUID = model.RelayCredential(identity, 11)
			relayMarkerReject(t, runtimeClient(t, entry, forbidden), "tcp")
			end()
			revoked := *entry
			identityWithoutRoute := *entry.HealthCheck.Identity
			identityWithoutRoute.RelayRoutes = []int{11}
			revoked.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &identityWithoutRoute}
			if err := core.Reload(t.Context(), &revoked, nil, kernel.TLSCert{}); err != nil {
				t.Fatal(err)
			}
			end, err = core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			relayMarkerReject(t, client, "tcp")
			end()
			blocked := *entry
			blocked.SourcePolicy = &sourcepolicy.Policy{Mode: "blacklist", BlockIPs: []string{"127.0.0.1"}}
			blocked.SourcePolicyReady = true
			blocked.SourceBlockCIDRs = []string{"127.0.0.1/32"}
			if err := core.Reload(t.Context(), &blocked, nil, kernel.TLSCert{}); err != nil {
				t.Fatal(err)
			}
			end, err = core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			relayMarkerReject(t, runtimeClient(t, &blocked, identity), "tcp")
		})
	}
}

func TestIndependentHealthIdentitySurvivesUserHotUpdates(t *testing.T) {
	for _, kind := range []string{"xray", "singbox"} {
		t.Run(kind, func(t *testing.T) {
			node := runtimeNode(t, "vless")
			identity := runtimeUser(t, probeauth.UserID)
			node.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &model.HealthProbeIdentity{UUID: identity.UUID}}
			target := singM.ParseSocksaddr("8.8.8.8:443")
			echo := runtimeEcho(t)
			core := relayStartCore(t, kind, node, nil, kernel.TLSCert{}, echo.String())
			end, err := core.(probeAuthorizer).BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			client := runtimeClient(t, node, identity)
			conn := runtimeDial(t, client, target)
			runtimeExchange(t, conn)
			user := runtimeUser(t, 400)
			if _, _, err := core.UpdateUsers([]model.UserSpec{user}); err != nil {
				t.Fatal(err)
			}
			runtimeExchange(t, conn)
			user = runtimeUser(t, user.ID)
			if _, _, err := core.UpdateUsers([]model.UserSpec{user}); err != nil {
				t.Fatal(err)
			}
			runtimeExchange(t, conn)
			if _, _, err := core.UpdateUsers(nil); err != nil {
				t.Fatal(err)
			}
			runtimeExchange(t, conn)
			core.Stop()
			if runtimeExchangeResult(conn) == nil {
				t.Fatal("stopping core did not revoke probe connection")
			}
		})
	}
}

// Route overrides change the actual socket target, but may not expand or
// invalidate the probe's grant for the original client destination.
func TestIndependentHealthIdentityRouteOverride(t *testing.T) {
	node := runtimeNode(t, "vless")
	identity := runtimeUser(t, probeauth.UserID)
	node.HealthCheck = &model.HealthCheckConfig{Enabled: true, Identity: &model.HealthProbeIdentity{UUID: identity.UUID}}
	echo := runtimeEcho(t)
	node.CustomRoutes = []map[string]any{{"action": "route", "outbound": "direct", "override_address": "127.0.0.1", "override_port": int(echo.Port)}}
	core := New(config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()})
	if err := core.Start(t.Context(), node, nil, kernel.TLSCert{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Stop)
	client := runtimeClient(t, node, identity)
	target := singM.ParseSocksaddr("8.8.8.8:443")
	end, err := core.BeginHealthProbe(t.Context(), []string{target.String()}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	runtimeExchange(t, runtimeDial(t, client, target))
	// Both addresses use the identical redirected socket, but only the original
	// allowed endpoint may pass the diagnostic gate.
	runtimeReject(t, client, singM.ParseSocksaddr("8.8.4.4:443"))
	runtimeReject(t, client, echo)
	traffic, ips, count, err := core.GetUserTraffic(t.Context())
	if err != nil || len(traffic) != 0 || len(ips) != 0 || count != 0 {
		t.Fatalf("redirected probe entered user accounting: traffic=%v ips=%v count=%d err=%v", traffic, ips, count, err)
	}
	end()
	end, err = core.BeginHealthProbe(t.Context(), []string{echo.String()}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	runtimeReject(t, client, target)
}
