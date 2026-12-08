package model

import (
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
	"gopkg.in/yaml.v3"
)

func TestNodeSpecCloneIsolatesAllNestedStructures(t *testing.T) {
	orig := &NodeSpec{
		Protocol:            "vless",
		ServerPort:          8443,
		HealthCheck:         &HealthCheckConfig{Enabled: true, Identity: &HealthProbeIdentity{UUID: "probe-id", RelayRoutes: []int{11}, WireGuard: &WireGuardPeer{PublicKey: "pk", Address: []string{"10.0.0.2/32"}}}},
		SchedulingTargets:   []scheduling.Target{{NodeID: 7, Address: "1.1.1.1", Port: 443}},
		Balancer:            &balancer.Config{Network: "tcp"},
		BalancerReceiver:    &balancer.ReceiverConfig{TrustedAddresses: []string{"192.0.2.1"}},
		WireGuard:           &WireGuardConfig{PrivateKey: "sk", Address: []string{"10.0.0.1/32"}, MTU: 1420},
		NetworkSettings:     map[string]any{"headers": map[string]any{"Host": "a.test"}},
		TLSSettings:         map[string]any{"short_id": []string{"abcd"}},
		Routes:              []RouteRule{{ID: 1, Match: []string{"example.com"}, Action: "block", Protocols: []string{"bittorrent"}}},
		SourcePolicy:        &sourcepolicy.Policy{Mode: "blacklist", BlockIPs: []string{"203.0.113.1"}, AllowIPs: []string{"198.51.100.1"}},
		CustomOutbounds:     []OutboundConfig{{Tag: "warp", Protocol: "socks", Settings: map[string]any{"server": "1.1.1.1"}}},
		CustomRoutes:        []map[string]any{{"outbound": "direct"}},
		CustomRouteRules:    []CustomRouteRule{{Name: "r1", Match: RouteMatch{Domains: []string{"a.com"}}, Action: RouteAction{Type: "direct"}}},
		CertConfig:          &CertConfig{CertMode: "dns", DNSEnv: map[string]string{"CF_TOKEN": "tok"}},
		Multiplex:           &MultiplexConfig{Enabled: true, Brutal: &BrutalConfig{Enabled: true, UpMbps: 100}},
		TrustedProxyIPs:     []string{"127.0.0.1"},
		AcceptProxyProtocol: new(true),
		AutoFirewall:        new(false),
		Relay: &RelayConfig{
			Mode:            RelayModeEntry,
			BlockedRouteIDs: []int{99},
			Firewall:        &RelayFirewallConfig{Version: 1, Sources: []string{"192.0.2.9"}},
			Proxy:           &RelayProxyConfig{NetworkSettings: map[string]any{"path": "/p"}},
			WireGuard:       &RelayWireGuardConfig{Address: []string{"10.9.0.1/32"}, Peers: []RelayWireGuardPeer{{PublicKey: "p1", AllowedIPs: []string{"10.9.0.2/32"}}}},
			Children: []RelayChild{{
				NodeID:    7,
				Tag:       "relay-7",
				Multiplex: &OutboundMultiplexConfig{MultiplexConfig: MultiplexConfig{Enabled: true, Brutal: &BrutalConfig{Enabled: true, UpMbps: 9, DownMbps: 70}}},
				Proxy:     &RelayProxyConfig{TLSSettings: map[string]any{"server_name": "s.test"}},
				WireGuard: &RelayWireGuardConfig{AllowedIPs: []string{"0.0.0.0/0"}},
			}},
		},
	}

	beforeConfigHash := orig.ConfigHash()
	beforeKernelHash := orig.KernelHash()
	cloned := orig.Clone()

	// Mutate every nested field on cloned and ensure orig is completely untouched.
	cloned.HealthCheck.Identity.RelayRoutes[0] = 22
	cloned.HealthCheck.Identity.WireGuard.Address[0] = "10.0.0.9/32"
	cloned.SchedulingTargets[0].Port = 80
	cloned.BalancerReceiver.TrustedAddresses[0] = "192.0.2.9"
	cloned.WireGuard.Address[0] = "10.0.0.99/32"
	cloned.NetworkSettings["headers"].(map[string]any)["Host"] = "b.test"
	cloned.TLSSettings["short_id"].([]string)[0] = "ffff"
	cloned.Routes[0].Match[0] = "changed.com"
	cloned.SourcePolicy.BlockIPs[0] = "203.0.113.9"
	cloned.CustomOutbounds[0].Settings["server"] = "9.9.9.9"
	cloned.CustomRoutes[0]["outbound"] = "block"
	cloned.CustomRouteRules[0].Match.Domains[0] = "b.com"
	cloned.CertConfig.DNSEnv["CF_TOKEN"] = "changed"
	cloned.Multiplex.Brutal.UpMbps = 999
	cloned.TrustedProxyIPs[0] = "127.0.0.2"
	*cloned.AcceptProxyProtocol = false
	*cloned.AutoFirewall = true
	cloned.Relay.BlockedRouteIDs[0] = 1
	cloned.Relay.Firewall.Sources[0] = "192.0.2.99"
	cloned.Relay.Proxy.NetworkSettings["path"] = "/other"
	cloned.Relay.WireGuard.Peers[0].AllowedIPs[0] = "10.9.0.9/32"
	cloned.Relay.Children[0].Proxy.TLSSettings["server_name"] = "other.test"
	cloned.Relay.Children[0].Multiplex.Brutal.UpMbps = 77

	if orig.ConfigHash() != beforeConfigHash || orig.KernelHash() != beforeKernelHash {
		t.Fatal("mutating cloned NodeSpec altered original NodeSpec hashes")
	}
}

func TestKernelHashStripsNonKernelFieldsConsistently(t *testing.T) {
	base := &NodeSpec{
		Protocol:   "hysteria",
		Version:    2,
		ServerPort: 8443,
		Relay: &RelayConfig{
			Mode:     RelayModeLanding,
			Protocol: "shadowsocks",
			Cipher:   "2022-blake3-aes-128-gcm",
		},
	}
	want := base.KernelHash()

	variant := base.Clone()
	variant.PortHopping = "20000-20100"
	variant.CertificateRenew = "req-1"
	variant.SchedulingTargets = []scheduling.Target{{NodeID: 7, Address: "1.1.1.1", Port: 443}}
	variant.HealthCheck = &HealthCheckConfig{Enabled: true, URL: "https://example.com", Generation: "g2"}
	variant.Relay.Firewall = &RelayFirewallConfig{Version: 1, Status: "ready", Sources: []string{"192.0.2.1"}}

	if got := variant.KernelHash(); got != want {
		t.Fatalf("non-kernel fields changed KernelHash: got %s, want %s", got, want)
	}
	if base.ConfigHash() == variant.ConfigHash() {
		t.Fatal("ConfigHash must still detect firewall/port_hopping/health changes")
	}

	// SchedulingTargets alone must not alter ConfigHash either.
	withTargets := base.Clone()
	withTargets.SchedulingTargets = []scheduling.Target{{NodeID: 7, Address: "1.1.1.1", Port: 443}}
	if withTargets.ConfigHash() != base.ConfigHash() {
		t.Fatal("SchedulingTargets must not alter ConfigHash")
	}

	// On non-landing nodes, an active HealthCheck.Identity MUST affect KernelHash.
	entryA := &NodeSpec{Protocol: "vless", ServerPort: 443, HealthCheck: &HealthCheckConfig{Enabled: true, Identity: &HealthProbeIdentity{UUID: "id-a"}}}
	entryB := &NodeSpec{Protocol: "vless", ServerPort: 443, HealthCheck: &HealthCheckConfig{Enabled: true, Identity: &HealthProbeIdentity{UUID: "id-b"}}}
	if entryA.KernelHash() == entryB.KernelHash() {
		t.Fatal("probe identity change must update KernelHash")
	}
}

func TestHashUsersDeterministicAndZeroMarshalCollisionFree(t *testing.T) {
	u1 := UserSpec{
		ID:            1,
		UUID:          "u-1",
		SpeedLimit:    100,
		DeviceLimit:   3,
		ConnLimit:     64,
		ConnRateLimit: 20,
		AutoSpeedLimit: &autospeed.Rule{
			Enabled: true, Mode: "continuous", Direction: "download", Threshold: 50, Target: 10, Duration: 5, Hold: 60,
		},
		RelayRoutes: []int{12, 11, 12},
		WireGuard:   &WireGuardPeer{PublicKey: "pk1", Address: []string{"10.0.0.2/32"}, ExpiresAt: 12345},
	}
	u2 := UserSpec{ID: 2, UUID: "u-2"}

	// Order independence & duplicate route compaction.
	u1Reordered := u1
	u1Reordered.RelayRoutes = []int{11, 12}
	if HashUsers([]UserSpec{u1, u2}) != HashUsers([]UserSpec{u2, u1Reordered}) {
		t.Fatal("HashUsers must be independent of user slice order and route order")
	}

	// Distinguish nil RelayRoutes (legacy allow-all) from empty []int{} (deny-all).
	nilRoutes := UserSpec{ID: 1, UUID: "u-1", RelayRoutes: nil}
	emptyRoutes := UserSpec{ID: 1, UUID: "u-1", RelayRoutes: []int{}}
	if HashUsers([]UserSpec{nilRoutes}) == HashUsers([]UserSpec{emptyRoutes}) {
		t.Fatal("HashUsers must distinguish nil RelayRoutes from empty []int{}")
	}

	// Distinguish AutoSpeedLimit and WireGuard changes.
	u1ChangedRule := u1
	ruleCopy := *u1.AutoSpeedLimit
	ruleCopy.Target = 15
	u1ChangedRule.AutoSpeedLimit = &ruleCopy
	if HashUsers([]UserSpec{u1}) == HashUsers([]UserSpec{u1ChangedRule}) {
		t.Fatal("HashUsers missed AutoSpeedLimit change")
	}

	u1ChangedWG := u1
	wgCopy := *u1.WireGuard
	wgCopy.ExpiresAt = 99999
	u1ChangedWG.WireGuard = &wgCopy
	if HashUsers([]UserSpec{u1}) == HashUsers([]UserSpec{u1ChangedWG}) {
		t.Fatal("HashUsers missed WireGuardPeer change")
	}
}

func TestStandaloneYAMLDecodingOnModelTypes(t *testing.T) {
	raw := `
protocol: anytls
server_port: 8443
flow: none
padding_scheme:
  - stop=8
  - 0=30-30
routes:
  - id: 1
    match: [example.com]
    action: block
    protocol: [bittorrent]
    port: "25, 6881-6889"
    network: tcp,udp
`
	var spec NodeSpec
	if err := yaml.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatalf("yaml.Unmarshal NodeSpec: %v", err)
	}
	if spec.Flow != "" {
		t.Fatalf("expected flow 'none' normalized to empty, got %q", spec.Flow)
	}
	if spec.PaddingScheme != "stop=8\n0=30-30" {
		t.Fatalf("unexpected padding_scheme: %q", spec.PaddingScheme)
	}
	if len(spec.Routes) != 1 || len(spec.Routes[0].Ports) != 2 || len(spec.Routes[0].Networks) != 2 || len(spec.Routes[0].Protocols) != 1 {
		t.Fatalf("unexpected decoded route: %#v", spec.Routes)
	}
}
