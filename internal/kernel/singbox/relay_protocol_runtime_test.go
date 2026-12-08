//go:build with_quic

package singbox

import (
	"fmt"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestRelayMultiplexRuntime(t *testing.T) {
	landing := runtimeNode(t, "shadowsocks2022-128")
	landing.Multiplex = &model.MultiplexConfig{Enabled: true, Padding: true}
	landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: "shadowsocks", Cipher: landing.Cipher, Password: landing.ServerKey}
	relayStartCore(t, "singbox", landing, nil, kernel.TLSCert{}, relayMarkerEcho(t, "landing"))
	child := model.RelayChild{NodeID: 7, RouteID: 12, Tag: "relay-7", Protocol: "shadowsocks", Address: "127.0.0.1",
		Port: landing.ServerPort, Cipher: landing.Cipher, Password: landing.ServerKey,
		Multiplex: &model.OutboundMultiplexConfig{MultiplexConfig: *landing.Multiplex, Protocol: "yamux", MaxStreams: 4}}
	entry := runtimeNode(t, "vless")
	entry.Relay = &model.RelayConfig{Mode: "entry", RouteID: 11, Children: []model.RelayChild{child}}
	user := runtimeUser(t, 8101)
	user.RelayRoutes = []int{12}
	users := []model.UserSpec{user}
	core := relayStartCore(t, "singbox", entry, users, kernel.TLSCert{}, relayMarkerEcho(t, "direct"))
	user.UUID = model.RelayCredential(user, 12)
	client := runtimeClient(t, entry, user)
	relayMarkerExchange(t, client, "landing", "tcp")
	relayMarkerExchange(t, client, "landing", "udp")

	// A plain Shadowsocks connection would still work. Rejection proves that
	// the entry really dials the padded multiplex listener on the landing.
	next := entry.Clone()
	next.Relay.Children[0].Multiplex.Padding = false
	if err := core.Reload(t.Context(), next, users, kernel.TLSCert{}); err != nil {
		t.Fatal(err)
	}
	relayMarkerReject(t, runtimeClient(t, next, user), "tcp")
}

func TestRelayExpandedProtocolsRuntime(t *testing.T) {
	protocols := []string{"vmess", "trojan", "shadowsocks2022-128", "shadowsocks2022-256", "socks", "http", "hysteria2", "tuic", "anytls", "mieru", "mieru-udp"}
	for _, kind := range []string{"xray", "singbox"} {
		for _, protocol := range protocols {
			if kind == "xray" && (protocol == "tuic" || protocol == "anytls" || protocol == "mieru" || protocol == "mieru-udp") {
				continue
			}
			t.Run("entry/"+kind+"/"+protocol, func(t *testing.T) {
				cert := runtimeCertificate(t)
				landing := runtimeNode(t, "vless")
				landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: "vless", Proxy: &model.RelayProxyConfig{ID: runtimeUser(t, 8100).UUID}}
				landingKind := "xray"
				if kind == "xray" {
					landingKind = "singbox"
				}
				relayStartCore(t, landingKind, landing, nil, kernel.TLSCert{}, relayMarkerEcho(t, "landing"))
				node := runtimeNode(t, protocol)
				if protocol == "trojan" {
					node.TLS = 1
					node.TLSSettings = map[string]any{"alpn": []string{"h3"}}
				}
				node.Relay = &model.RelayConfig{Mode: "entry", Accounting: "routes", RouteID: 11, Children: []model.RelayChild{{NodeID: 7, RouteID: 12, Tag: "relay-7", Protocol: "vless", Address: "127.0.0.1", Port: landing.ServerPort, Proxy: &model.RelayProxyConfig{ID: landing.Relay.Proxy.ID, Network: "tcp", Encryption: "none"}}}}
				user := runtimeUser(t, 8101)
				user.RelayRoutes = []int{12}
				entry := relayStartCore(t, kind, node, []model.UserSpec{user}, cert, relayMarkerEcho(t, "direct"))
				clientUser := user
				clientUser.UUID = model.RelayCredential(user, 12)
				client := runtimeClient(t, node, clientUser)
				relayMarkerExchange(t, client, "landing", "tcp")
				if protocol != "http" {
					relayMarkerExchange(t, client, "landing", "udp")
				}
				deadline := time.Now().Add(3 * time.Second)
				for {
					traffic, err := entry.(kernel.RelayTelemetry).GetRelayUserTraffic(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if traffic[user.ID][7][0] > 0 && traffic[user.ID][7][1] > 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("missing user route traffic: %v", traffic)
					}
					time.Sleep(20 * time.Millisecond)
				}
				clientUser.UUID = model.RelayCredential(user, 11)
				relayMarkerReject(t, runtimeClient(t, node, clientUser), "tcp")
				user.RelayRoutes = []int{}
				if _, _, err := entry.UpdateUsers([]model.UserSpec{user}); err != nil {
					t.Fatal(err)
				}
				relayMarkerReject(t, client, "tcp")
				user.RelayRoutes = []int{12}
				if _, _, err := entry.UpdateUsers([]model.UserSpec{user}); err != nil {
					t.Fatal(err)
				}
				clientUser.UUID = model.RelayCredential(user, 12)
				relayMarkerExchange(t, runtimeClient(t, node, clientUser), "landing", "tcp")
			})
		}
	}
	for _, landingKind := range []string{"xray", "singbox"} {
		for _, protocol := range []string{"vmess", "trojan", "socks", "http", "hysteria2", "tuic", "anytls", "mieru", "mieru-udp"} {
			if landingKind == "xray" && (protocol == "tuic" || protocol == "anytls" || protocol == "mieru" || protocol == "mieru-udp") {
				continue
			}
			for _, entryKind := range []string{"xray", "singbox"} {
				if entryKind == "xray" && (protocol == "tuic" || protocol == "anytls" || protocol == "mieru" || protocol == "mieru-udp") {
					continue
				}
				t.Run("landing/"+entryKind+"/"+landingKind+"/"+protocol, func(t *testing.T) {
					cert := runtimeCertificate(t)
					landing := runtimeNode(t, protocol)
					proxy := &model.RelayProxyConfig{ID: runtimeUser(t, 8200).UUID, Network: "tcp", Encryption: "none", Transport: landing.Transport, CongestionControl: "cubic", UDPRelayMode: "native"}
					if protocol == "trojan" || protocol == "hysteria2" || protocol == "tuic" || protocol == "anytls" {
						landing.TLS = 1
						landing.TLSSettings = map[string]any{"server_name": "localhost"}
						proxy.TLS = 1
						proxy.TLSSettings = map[string]any{"server_name": "localhost", "certificate": string(cert.CertPEM)}
					}
					landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: landing.Protocol, Proxy: proxy}
					land := relayStartCore(t, landingKind, landing, nil, cert, relayMarkerEcho(t, "landing"))
					node := runtimeNode(t, "vless")
					node.Relay = &model.RelayConfig{Mode: "entry", Accounting: "routes", RouteID: 11, Children: []model.RelayChild{{NodeID: 7, RouteID: 12, Tag: "relay-7", Protocol: landing.Protocol, Address: "127.0.0.1", Port: landing.ServerPort, Proxy: proxy}}}
					user := runtimeUser(t, 8201)
					user.RelayRoutes = []int{12}
					relayStartCore(t, entryKind, node, []model.UserSpec{user}, kernel.TLSCert{}, relayMarkerEcho(t, "direct"))
					user.UUID = model.RelayCredential(user, 12)
					client := runtimeClient(t, node, user)
					relayMarkerExchange(t, client, "landing", "tcp")
					if protocol != "http" {
						relayMarkerExchange(t, client, "landing", "udp")
					}
					traffic, _, _, err := land.GetUserTraffic(t.Context())
					if err != nil || len(traffic) > 0 {
						t.Fatalf("landing must not bill users twice: %v %v", traffic, err)
					}
				})
			}
		}
	}
}

func TestRelayHTTP2EmptyHostRuntime(t *testing.T) {
	for _, protocol := range []string{"vless", "vmess", "trojan"} {
		t.Run(protocol, func(t *testing.T) {
			cert := runtimeCertificate(t)
			landing := runtimeNode(t, protocol)
			landing.Network, landing.TLS = "http", 1
			landing.NetworkSettings = map[string]any{"path": "/relay", "host": ""}
			landing.TLSSettings = map[string]any{"server_name": "localhost"}
			proxy := &model.RelayProxyConfig{ID: runtimeUser(t, 8300).UUID, Network: "http", Encryption: "none", NetworkSettings: landing.NetworkSettings, TLS: 1, TLSSettings: map[string]any{"server_name": "localhost", "certificate": string(cert.CertPEM)}}
			landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: protocol, Proxy: proxy}
			relayStartCore(t, "singbox", landing, nil, cert, relayMarkerEcho(t, "landing"))
			entry := runtimeNode(t, "vless")
			entry.Relay = &model.RelayConfig{Mode: "entry", RouteID: 11, Children: []model.RelayChild{{NodeID: 7, RouteID: 12, Tag: "relay-7", Protocol: protocol, Address: "127.0.0.1", Port: landing.ServerPort, Proxy: proxy}}}
			user := runtimeUser(t, 8301)
			user.RelayRoutes = []int{12}
			relayStartCore(t, "singbox", entry, []model.UserSpec{user}, kernel.TLSCert{}, relayMarkerEcho(t, "direct"))
			user.UUID = model.RelayCredential(user, 12)
			for _, network := range []string{"tcp", "udp"} {
				relayMarkerExchange(t, runtimeClient(t, entry, user), "landing", network)
			}
		})
	}
}

func TestRelayShadowsocksPluginLandingRuntime(t *testing.T) {
	for _, entryKind := range []string{"xray", "singbox"} {
		for _, encrypted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tls=%t", entryKind, encrypted), func(t *testing.T) {
				cert := runtimeCertificate(t)
				landing := runtimeNode(t, "shadowsocks2022-128")
				landing.Plugin, landing.PluginOpt, landing.Network = "v2ray-plugin", "mode=websocket;mux=0", "ws"
				landing.NetworkSettings = map[string]any{"path": "/relay-plugin", "host": "localhost"}
				proxy := &model.RelayProxyConfig{ID: runtimeUser(t, 8400).UUID, Plugin: "v2ray-plugin", Network: "ws", NetworkSettings: landing.NetworkSettings}
				if encrypted {
					landing.TLS = 1
					landing.TLSSettings = map[string]any{"server_name": "localhost"}
					proxy.TLS = 1
					proxy.TLSSettings = map[string]any{"server_name": "localhost", "certificate": string(cert.CertPEM)}
				}
				landing.Relay = &model.RelayConfig{Mode: "landing", Protocol: "shadowsocks", Cipher: landing.Cipher, Password: landing.ServerKey, Proxy: proxy}
				relayStartCore(t, "xray", landing, nil, cert, relayMarkerEcho(t, "landing"))
				entry := runtimeNode(t, "vless")
				entry.Relay = &model.RelayConfig{Mode: "entry", RouteID: 11, Children: []model.RelayChild{{NodeID: 7, RouteID: 12, Tag: "relay-7", Protocol: "shadowsocks", Address: "127.0.0.1", Port: landing.ServerPort, Cipher: landing.Cipher, Password: landing.ServerKey, Proxy: proxy}}}
				user := runtimeUser(t, 8401)
				user.RelayRoutes = []int{12}
				relayStartCore(t, entryKind, entry, []model.UserSpec{user}, kernel.TLSCert{}, relayMarkerEcho(t, "direct"))
				user.UUID = model.RelayCredential(user, 12)
				relayMarkerExchange(t, runtimeClient(t, entry, user), "landing", "tcp")
			})
		}
	}
}
