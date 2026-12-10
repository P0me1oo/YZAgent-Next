package singbox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
)

var testUsersPanel = []model.UserSpec{
	{ID: 1, UUID: "aaaaaaaa-1111-2222-3333-444444444444", SpeedLimit: 0, DeviceLimit: 0},
	{ID: 2, UUID: "bbbbbbbb-5555-6666-7777-888888888888", SpeedLimit: 3, DeviceLimit: 2},
}

var testUsers = model.CloneUsers(testUsersPanel)

func testNodeSpec(nc *model.NodeSpec) *model.NodeSpec {
	if nc == nil {
		return nil
	}
	c := nc.Clone()
	c.PanelManaged = true
	if c.Flow == "none" {
		c.Flow = ""
	}
	return c
}

func testRouteRules(r []model.RouteRule) []model.RouteRule {
	return r
}

func validTestTLSCert(t *testing.T) kernel.TLSCert {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		DNSNames:     []string{"example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return kernel.TLSCert{
		CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		KeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}
}

func TestBuildInbound(t *testing.T) {
	stubCert := kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")}
	cases := []struct {
		name  string
		nc    *model.NodeSpec
		cert  kernel.TLSCert
		check func(*testing.T, M)
	}{
		{
			name: "shadowsocks",
			nc:   &model.NodeSpec{Protocol: "shadowsocks", ServerPort: 111, Cipher: "aes-128-gcm"},
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "shadowsocks")
				assertMapValue(t, inbound, "method", "aes-128-gcm")
				assertMapValue(t, inbound, "listen_port", 111)
				users := inbound["users"].([]M)
				if len(users) != 2 {
					t.Fatalf("users: got %d, want 2", len(users))
				}
				assertMapValue(t, users[0], "name", testUsers[0].UUID)
				assertMapValue(t, users[0], "password", testUsers[0].UUID)
			},
		},
		{
			name: "shadowsocks_2022",
			nc:   &model.NodeSpec{Protocol: "shadowsocks", ServerPort: 222, Cipher: "2022-blake3-aes-128-gcm", ServerKey: "base64serverkey=="},
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "method", "2022-blake3-aes-128-gcm")
				assertMapValue(t, inbound, "password", "base64serverkey==")
			},
		},
		{
			name: "vmess_plain",
			nc:   &model.NodeSpec{Protocol: "vmess", ServerPort: 443},
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "vmess")
				assertMapValue(t, inbound, "tag", "vmess-in")
				users := inbound["users"].([]M)
				assertMapValue(t, users[0], "uuid", testUsers[0].UUID)
				assertMapValue(t, users[0], "alterId", 0)
				if _, exists := inbound["tls"]; exists {
					t.Error("should not have TLS when tls=0")
				}
			},
		},
		{
			name: "vmess_with_tls",
			nc:   &model.NodeSpec{Protocol: "vmess", ServerPort: 443, TLS: 1, ServerName: "example.com"},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				tls := inbound["tls"].(M)
				assertMapValue(t, tls, "enabled", true)
				assertMapValue(t, tls, "server_name", "example.com")
				assertMapValue(t, tls, "certificate", []string{"CERT"})
				assertMapValue(t, tls, "key", []string{"KEY"})
			},
		},
		{
			name: "vmess_tls_offloaded_no_cert",
			nc:   &model.NodeSpec{Protocol: "vmess", ServerPort: 8888, Network: "ws", TLS: 1, ServerName: "example.com"},
			check: func(t *testing.T, inbound M) {
				if _, exists := inbound["tls"]; exists {
					t.Fatal("expected no tls block when cert/key paths are empty (nginx offload)")
				}
			},
		},
		{
			name: "vmess_websocket",
			nc: &model.NodeSpec{
				Protocol: "vmess", ServerPort: 80, Network: "ws",
				NetworkSettings: map[string]any{"path": "/ws", "headers": map[string]any{"Host": "example.com"}},
			},
			check: func(t *testing.T, inbound M) {
				transport := inbound["transport"].(M)
				assertMapValue(t, transport, "type", "ws")
				assertMapValue(t, transport, "path", "/ws")
			},
		},
		{
			name: "vmess_grpc_camel",
			nc: &model.NodeSpec{
				Protocol: "vmess", ServerPort: 443, Network: "grpc",
				NetworkSettings: map[string]any{"serviceName": "mygrpc"},
			},
			check: func(t *testing.T, inbound M) {
				transport := inbound["transport"].(M)
				assertMapValue(t, transport, "type", "grpc")
				assertMapValue(t, transport, "service_name", "mygrpc")
			},
		},
		{
			name: "vmess_grpc_snake",
			nc: &model.NodeSpec{
				Protocol: "vmess", ServerPort: 443, Network: "grpc",
				NetworkSettings: map[string]any{"service_name": "mygrpc-snake"},
			},
			check: func(t *testing.T, inbound M) {
				transport := inbound["transport"].(M)
				assertMapValue(t, transport, "type", "grpc")
				assertMapValue(t, transport, "service_name", "mygrpc-snake")
			},
		},
		{
			name: "vmess_h2",
			nc: &model.NodeSpec{
				Protocol: "vmess", ServerPort: 443, Network: "h2",
				NetworkSettings: map[string]any{"path": "/h2path", "host": "example.com"},
			},
			check: func(t *testing.T, inbound M) {
				transport := inbound["transport"].(M)
				assertMapValue(t, transport, "type", "http")
				assertMapValue(t, transport, "path", "/h2path")
			},
		},
		{
			name: "vmess_httpupgrade",
			nc: &model.NodeSpec{
				Protocol: "vmess", ServerPort: 443, Network: "httpupgrade",
				NetworkSettings: map[string]any{"path": "/upgrade", "host": "example.com"},
			},
			check: func(t *testing.T, inbound M) {
				transport := inbound["transport"].(M)
				assertMapValue(t, transport, "type", "httpupgrade")
				assertMapValue(t, transport, "path", "/upgrade")
				assertMapValue(t, transport, "host", "example.com")
			},
		},
		{
			name: "vless_with_flow",
			nc:   &model.NodeSpec{Protocol: "vless", ServerPort: 443, Flow: "xtls-rprx-vision"},
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "vless")
				users := inbound["users"].([]M)
				assertMapValue(t, users[0], "uuid", testUsers[0].UUID)
				assertMapValue(t, users[0], "flow", "xtls-rprx-vision")
			},
		},
		{
			name: "vless_reality",
			nc: &model.NodeSpec{
				Protocol: "vless", ServerPort: 443, TLS: 2,
				TLSSettings: map[string]any{
					"private_key": "test-private-key",
					"short_id":    "abc123",
					"dest":        "www.example.com:443",
					"server_name": "www.example.com",
				},
			},
			check: func(t *testing.T, inbound M) {
				tls := inbound["tls"].(M)
				assertMapValue(t, tls, "enabled", true)
				reality := tls["reality"].(M)
				assertMapValue(t, reality, "enabled", true)
				assertMapValue(t, reality, "private_key", "test-private-key")
				handshake := reality["handshake"].(M)
				assertMapValue(t, handshake, "server", "www.example.com")
				assertMapValue(t, handshake, "server_port", 443)
			},
		},
		{
			name: "vless_reality_short_id_array",
			nc: &model.NodeSpec{
				Protocol: "vless", ServerPort: 443, TLS: 2,
				TLSSettings: map[string]any{
					"private_key": "pk",
					"short_id":    []any{"id1", "id2"},
					"dest":        "example.com",
				},
			},
			check: func(t *testing.T, inbound M) {
				ids := inbound["tls"].(M)["reality"].(M)["short_id"].([]string)
				if len(ids) != 2 {
					t.Errorf("short_id: got %d entries, want 2", len(ids))
				}
			},
		},
		{
			name: "trojan_reality",
			nc: &model.NodeSpec{
				Protocol: "trojan", ServerPort: 443, TLS: 2,
				TLSSettings: map[string]any{
					"private_key": "test-private-key",
					"dest":        "gateway.example.com:8443",
					"server_name": "cdn.example.com",
				},
			},
			check: func(t *testing.T, inbound M) {
				tls := inbound["tls"].(M)
				assertMapValue(t, tls, "enabled", true)
				assertMapValue(t, tls, "server_name", "cdn.example.com")
				reality := tls["reality"].(M)
				assertMapValue(t, reality, "enabled", true)
				assertMapValue(t, reality, "private_key", "test-private-key")
				handshake := reality["handshake"].(M)
				assertMapValue(t, handshake, "server", "gateway.example.com")
				assertMapValue(t, handshake, "server_port", 8443)
			},
		},
		{
			name: "trojan_no_tls_without_cert",
			nc:   &model.NodeSpec{Protocol: "trojan", ServerPort: 80, TLS: 0},
			check: func(t *testing.T, inbound M) {
				if _, exists := inbound["tls"]; exists {
					t.Fatal("expected no tls when cert paths are empty and tls=0")
				}
			},
		},
		{
			name: "trojan_with_tls",
			nc:   &model.NodeSpec{Protocol: "trojan", ServerPort: 443, TLS: 1, ServerName: "example.com"},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound["tls"].(M), "enabled", true)
			},
		},
		{
			name: "hysteria2_with_obfs",
			nc:   &model.NodeSpec{Protocol: "hysteria", ServerPort: 444, Version: 2, UpMbps: 20, DownMbps: 100, Obfs: "salamander", ObfsPassword: "secret"},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "hysteria2")
				assertMapValue(t, inbound, "up_mbps", 100)
				assertMapValue(t, inbound, "down_mbps", 20)
				assertMapValue(t, inbound["users"].([]M)[0], "password", testUsers[0].UUID)
				assertMapValue(t, inbound["tls"].(M), "enabled", true)
				obfs := inbound["obfs"].(M)
				assertMapValue(t, obfs, "type", "salamander")
				assertMapValue(t, obfs, "password", "secret")
			},
		},
		{
			name: "tuic",
			nc:   &model.NodeSpec{Protocol: "tuic", ServerPort: 555, CongestionControl: "bbr"},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "tuic")
				assertMapValue(t, inbound, "congestion_control", "bbr")
				users := inbound["users"].([]M)
				assertMapValue(t, users[0], "uuid", testUsers[0].UUID)
				assertMapValue(t, users[0], "password", testUsers[0].UUID)
			},
		},
		{
			name: "anytls_with_padding",
			nc:   &model.NodeSpec{Protocol: "anytls", ServerPort: 443, PaddingScheme: "stop=8\n0=30-30"},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "anytls")
				assertMapValue(t, inbound, "padding_scheme", "stop=8\n0=30-30")
				assertMapValue(t, inbound["users"].([]M)[0], "password", testUsers[0].UUID)
			},
		},
		{
			name: "anytls_no_padding",
			nc:   &model.NodeSpec{Protocol: "anytls", ServerPort: 443},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				if _, exists := inbound["padding_scheme"]; exists {
					t.Error("should not have padding_scheme when empty")
				}
			},
		},
		{
			name: "naive",
			nc:   &model.NodeSpec{Protocol: "naive", ServerPort: 443, TLS: 1},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "naive")
				users := inbound["users"].([]M)
				assertMapValue(t, users[0], "username", testUsers[0].UUID)
				assertMapValue(t, users[0], "password", testUsers[0].UUID)
				assertMapValue(t, inbound["tls"].(M), "enabled", true)
			},
		},
		{
			name: "socks",
			nc:   &model.NodeSpec{Protocol: "socks", ServerPort: 1080},
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "socks")
				users := inbound["users"].([]M)
				assertMapValue(t, users[0], "username", testUsers[0].UUID)
				assertMapValue(t, users[0], "password", testUsers[0].UUID)
				if _, exists := inbound["tls"]; exists {
					t.Error("socks should not have TLS")
				}
			},
		},
		{
			name: "http_plain_and_tls",
			nc:   &model.NodeSpec{Protocol: "http", ServerPort: 443, TLS: 1},
			cert: stubCert,
			check: func(t *testing.T, inbound M) {
				assertMapValue(t, inbound, "type", "http")
				assertMapValue(t, inbound["users"].([]M)[0], "username", testUsers[0].UUID)
				assertMapValue(t, inbound["tls"].(M), "enabled", true)
			},
		},
		{
			name: "unknown_protocol",
			nc:   &model.NodeSpec{Protocol: "unknown-proto", ServerPort: 999},
			check: func(t *testing.T, inbound M) {
				if inbound != nil {
					t.Errorf("unknown protocol should return nil, got %v", inbound)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inbound := buildInbound(testNodeSpec(tc.nc), testUsers, tc.cert)
			tc.check(t, inbound)
		})
	}
}

func TestBuildConfig_RejectsHysteriaV1(t *testing.T) {
	stubCert := kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")}
	for _, version := range []int{0, 1} {
		nc := &model.NodeSpec{Protocol: "hysteria", ServerPort: 444, Version: version}
		if inbound := buildInbound(testNodeSpec(nc), testUsers, stubCert); inbound != nil {
			t.Fatalf("version %d: expected nil inbound, got %v", version, inbound)
		}
		if _, err := buildConfig(config.KernelConfig{LogLevel: "warn"}, testNodeSpec(nc), testUsers, stubCert); err == nil {
			t.Fatalf("version %d: expected buildConfig error for hysteria v1", version)
		}
	}
}

func TestBuildConfig(t *testing.T) {
	kcfg := config.KernelConfig{LogLevel: "info"}
	nc := &model.NodeSpec{Protocol: "shadowsocks", ServerPort: 111, Cipher: "aes-128-gcm"}
	cfg := mustBuildConfig(t, kcfg, testNodeSpec(nc), testUsers, kernel.TLSCert{})

	logCfg := cfg["log"].(M)
	assertMapValue(t, logCfg, "level", "info")
	assertMapValue(t, logCfg, "timestamp", true)

	outbounds := cfg["outbounds"].([]M)
	if len(outbounds) != 2 {
		t.Errorf("outbounds: got %d, want 2", len(outbounds))
	}
	assertMapValue(t, outbounds[0], "type", "direct")
	assertMapValue(t, outbounds[1], "type", "block")

	inbounds := cfg["inbounds"].([]M)
	if len(inbounds) != 1 {
		t.Fatalf("inbounds: got %d, want 1", len(inbounds))
	}
	assertMapValue(t, inbounds[0], "type", "shadowsocks")
}

func TestBuildConfig_OutboundPriority(t *testing.T) {
	kcfg := config.KernelConfig{
		LogLevel: "info",
		CustomOutbound: []map[string]any{
			{"tag": "block", "type": "dns"},
		},
	}
	nc := &model.NodeSpec{
		Protocol:   "shadowsocks",
		ServerPort: 111,
		Cipher:     "aes-128-gcm",
		CustomOutbounds: []model.OutboundConfig{
			{Tag: "direct", Protocol: "socks", Settings: map[string]any{"address": "1.2.3.4"}},
		},
	}

	cfg := mustBuildConfig(t, kcfg, testNodeSpec(nc), testUsers, kernel.TLSCert{})
	outbounds := cfg["outbounds"].([]M)
	if len(outbounds) != 2 {
		t.Errorf("outbounds: got %d, want 2", len(outbounds))
	}

	var foundDirect, foundBlock bool
	for _, o := range outbounds {
		switch o["tag"].(string) {
		case "direct":
			foundDirect = true
			if o["type"] != "socks" {
				t.Errorf("expected 'direct' outbound to be type 'socks', got %v", o["type"])
			}
		case "block":
			foundBlock = true
			if o["type"] != "dns" {
				t.Errorf("expected 'block' outbound to be type 'dns', got %v", o["type"])
			}
		}
	}
	if !foundDirect || !foundBlock {
		t.Errorf("missing outbounds: direct=%v, block=%v", foundDirect, foundBlock)
	}
}

func TestBuildConfig_AllProtocols_RealSingBoxDecoder(t *testing.T) {
	cert := validTestTLSCert(t)
	ss2022Key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	realityKey := base64.RawURLEncoding.EncodeToString(make([]byte, 32))

	protocols := []struct {
		name string
		nc   *model.NodeSpec
	}{
		{"shadowsocks", &model.NodeSpec{Protocol: "shadowsocks", ServerPort: 111, Cipher: "aes-128-gcm"}},
		{"shadowsocks-2022", &model.NodeSpec{Protocol: "shadowsocks", ServerPort: 222, Cipher: "2022-blake3-aes-128-gcm", ServerKey: ss2022Key}},
		{"vmess-ws-tls", &model.NodeSpec{Protocol: "vmess", ServerPort: 443, Network: "ws", TLS: 1, ServerName: "example.com", NetworkSettings: map[string]any{"path": "/ws"}}},
		{"vless-vision-tls", &model.NodeSpec{Protocol: "vless", ServerPort: 443, Flow: "xtls-rprx-vision", TLS: 1, ServerName: "example.com"}},
		{"vless-reality", &model.NodeSpec{
			Protocol: "vless", ServerPort: 443, TLS: 2, Flow: "xtls-rprx-vision",
			TLSSettings: map[string]any{"private_key": realityKey, "short_id": "01234567", "dest": "www.example.com:443", "server_name": "www.example.com"},
		}},
		{"trojan", &model.NodeSpec{Protocol: "trojan", ServerPort: 443, TLS: 1, ServerName: "example.com"}},
		{"hysteria2", &model.NodeSpec{Protocol: "hysteria", ServerPort: 444, Version: 2, Obfs: "salamander", ObfsPassword: "secret"}},
		{"tuic", &model.NodeSpec{Protocol: "tuic", ServerPort: 555, CongestionControl: "bbr"}},
		{"anytls", &model.NodeSpec{Protocol: "anytls", ServerPort: 443, PaddingScheme: "stop=8\n0=30-30"}},
		{"naive", &model.NodeSpec{Protocol: "naive", ServerPort: 443, TLS: 1, ServerName: "example.com"}},
		{"socks", &model.NodeSpec{Protocol: "socks", ServerPort: 1080}},
		{"http", &model.NodeSpec{Protocol: "http", ServerPort: 8080, TLS: 1, ServerName: "example.com"}},
	}

	ctx := ProtocolContext(t.Context())
	for _, tc := range protocols {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mustBuildConfig(t, config.KernelConfig{LogLevel: "warn"}, testNodeSpec(tc.nc), testUsers, cert)
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatalf("marshal %s: %v", tc.name, err)
			}
			var opts option.Options
			if err := singjson.UnmarshalContext(ctx, data, &opts); err != nil {
				t.Fatalf("sing-box rejected %s config: %v\njson: %s", tc.name, err, data)
			}
			if len(opts.Inbounds) != 1 || len(opts.Outbounds) < 2 {
				t.Fatalf("unexpected decoded sing-box counts: inbounds=%d outbounds=%d", len(opts.Inbounds), len(opts.Outbounds))
			}
		})
	}
}

func TestBuildRoutes(t *testing.T) {
	cases := []struct {
		name   string
		panel  []model.RouteRule
		custom []model.CustomRouteRule
		raw    []map[string]any
		check  func(*testing.T, M, []M)
	}{
		{
			name: "default",
			check: func(t *testing.T, route M, rules []M) {
				assertMapValue(t, route, "final", "direct")
				if len(rules) < 5 {
					t.Fatalf("expected at least 5 default rules, got %d", len(rules))
				}
				assertMapValue(t, rules[0], "outbound", "block")
				assertMapValue(t, rules[1], "outbound", "block")
				assertMapValue(t, rules[2], "action", "resolve")
				assertMapValue(t, rules[3], "outbound", "block")
				assertMapValue(t, rules[4], "outbound", "block")
			},
		},
		{
			name: "panel_rules",
			panel: []model.RouteRule{
				{ID: 1, Match: []string{"blocked.com"}, Action: "block"},
				{ID: 2, Match: []string{"10.0.0.0/8"}, Action: "block"},
				{ID: 3, Match: []string{"allowed.com"}, Action: "direct"},
			},
			check: func(t *testing.T, _ M, rules []M) {
				if len(rules) != 8 {
					t.Fatalf("rules count: got %d, want 8", len(rules))
				}
				assertMapValue(t, rules[3], "outbound", "yz-panel-block-1")
				if _, ok := rules[3]["domain_suffix"]; !ok {
					t.Error("domain rule should use domain_suffix")
				}
				assertMapValue(t, rules[4], "outbound", "yz-panel-block-2")
				if _, ok := rules[4]["ip_cidr"]; !ok {
					t.Error("IP rule should use ip_cidr")
				}
			},
		},
		{
			name: "multi_match",
			panel: []model.RouteRule{
				{ID: 1, Match: []string{"*.evil.com", "bad.org", "192.168.1.0/24"}, Action: "block"},
				{ID: 2, Match: []string{"*.bypass.com"}, Action: "direct"},
			},
			check: func(t *testing.T, _ M, rules []M) {
				if len(rules) != 8 {
					t.Fatalf("rules count: got %d, want 8", len(rules))
				}
				domains := rules[3]["domain_suffix"].([]string)
				if len(domains) != 2 || domains[0] != "evil.com" || domains[1] != "bad.org" {
					t.Errorf("domain_suffix: got %v, want [evil.com bad.org]", domains)
				}
				assertMapValue(t, rules[3], "outbound", "yz-panel-block-1")
				cidrs := rules[4]["ip_cidr"].([]string)
				if len(cidrs) != 1 || cidrs[0] != "192.168.1.0/24" {
					t.Errorf("ip_cidr: got %v, want [192.168.1.0/24]", cidrs)
				}
				assertMapValue(t, rules[4], "outbound", "yz-panel-block-1")
				directDomains := rules[7]["domain_suffix"].([]string)
				if len(directDomains) != 1 || directDomains[0] != "bypass.com" {
					t.Errorf("direct domain_suffix: got %v, want [bypass.com]", directDomains)
				}
				assertMapValue(t, rules[7], "outbound", "direct")
			},
		},
		{
			name: "custom_route_rules",
			custom: []model.CustomRouteRule{{
				Name: "direct-mixed",
				Match: model.RouteMatch{
					Domains:        []string{"full.example.com"},
					DomainSuffixes: []string{"example.org"},
					IPCIDRs:        []string{"1.1.1.0/24"},
					Ports:          []string{"53", "1000-1002"},
					Networks:       []string{"tcp"},
					SourceCIDRs:    []string{"10.10.0.0/16"},
					SourcePorts:    []string{"2000-2001"},
				},
				Action: model.RouteAction{Type: "direct"},
			}},
			check: func(t *testing.T, _ M, rules []M) {
				if len(rules) != 9 {
					t.Fatalf("rules count: got %d, want 9", len(rules))
				}
				if rules[0]["domain"].([]string)[0] != "full.example.com" {
					t.Fatalf("unexpected exact domain rule: %v", rules[0])
				}
				if rules[1]["domain_suffix"].([]string)[0] != "example.org" {
					t.Fatalf("unexpected domain suffix rule: %v", rules[1])
				}
				if rules[2]["ip_cidr"].([]string)[0] != "1.1.1.0/24" {
					t.Fatalf("unexpected ip cidr rule: %v", rules[2])
				}
				for _, rule := range rules[:3] {
					if rule["port"].([]int)[0] != 53 || rule["network"].([]string)[0] != "tcp" ||
						rule["source_ip_cidr"].([]string)[0] != "10.10.0.0/16" || rule["source_port_range"].([]string)[0] != "2000:2001" {
						t.Fatalf("custom address rule lost its other conditions: %v", rule)
					}
				}
			},
		},
		{
			name: "structured_custom_rules_first",
			custom: []model.CustomRouteRule{{
				Match:  model.RouteMatch{DomainSuffixes: []string{"structured.example"}},
				Action: model.RouteAction{Type: "direct"},
			}},
			raw: []map[string]any{{"domain": []string{"raw.example.com"}, "outbound": "raw-tag"}},
			check: func(t *testing.T, _ M, rules []M) {
				if rules[0]["outbound"] != "direct" {
					t.Fatalf("expected structured route first, got %v", rules[0]["outbound"])
				}
				if rules[1]["outbound"] != "raw-tag" {
					t.Fatalf("expected raw custom route second, got %v", rules[1]["outbound"])
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			route := buildRoutes(testRouteRules(tc.panel), tc.custom, tc.raw)
			tc.check(t, route, route["rules"].([]M))
		})
	}
}

func TestBuildTLSConfig(t *testing.T) {
	stubCert := kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")}
	cases := []struct {
		name       string
		nc         *model.NodeSpec
		cert       kernel.TLSCert
		expectNil  bool
		serverName string
	}{
		{"with_cert", &model.NodeSpec{ServerName: "example.com"}, stubCert, false, "example.com"},
		{"no_cert", &model.NodeSpec{ServerName: "example.com"}, kernel.TLSCert{}, true, ""},
		{"fallback_to_host", &model.NodeSpec{Host: "fallback.com"}, stubCert, false, "fallback.com"},
		{"tls_settings_override", &model.NodeSpec{ServerName: "original.com", TLSSettings: map[string]any{"server_name": "override.com"}}, stubCert, false, "override.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tls := buildTLSConfig(testNodeSpec(tc.nc), tc.cert)
			if tc.expectNil {
				if tls != nil {
					t.Fatalf("expected nil tls config, got %+v", tls)
				}
				return
			}
			assertMapValue(t, tls, "enabled", true)
			assertMapValue(t, tls, "server_name", tc.serverName)
			assertMapValue(t, tls, "certificate", []string{"CERT"})
			assertMapValue(t, tls, "key", []string{"KEY"})
		})
	}
}

func TestApplyTransport(t *testing.T) {
	cases := []struct {
		name  string
		nc    *model.NodeSpec
		check func(*testing.T, M)
	}{
		{
			name: "tcp_omits_transport",
			nc:   &model.NodeSpec{Network: "tcp"},
			check: func(t *testing.T, base M) {
				if _, exists := base["transport"]; exists {
					t.Error("tcp should not add transport")
				}
			},
		},
		{
			name: "empty_omits_transport",
			nc:   &model.NodeSpec{Network: ""},
			check: func(t *testing.T, base M) {
				if _, exists := base["transport"]; exists {
					t.Error("empty network should not add transport")
				}
			},
		},
		{
			name: "ws_max_early_data",
			nc: &model.NodeSpec{
				Network: "ws",
				NetworkSettings: map[string]any{
					"path":                   "/ws",
					"max_early_data":         2048,
					"early_data_header_name": "Sec-WebSocket-Protocol",
				},
			},
			check: func(t *testing.T, base M) {
				transport := base["transport"].(M)
				assertMapValue(t, transport, "max_early_data", 2048)
				assertMapValue(t, transport, "early_data_header_name", "Sec-WebSocket-Protocol")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := M{}
			applyTransport(base, testNodeSpec(tc.nc))
			tc.check(t, base)
		})
	}
}

func assertMapValue(t *testing.T, m M, key string, expected interface{}) {
	t.Helper()
	val, ok := m[key]
	if !ok {
		t.Errorf("key %q not found in map", key)
		return
	}
	switch e := expected.(type) {
	case int:
		switch v := val.(type) {
		case int:
			if v != e {
				t.Errorf("%s: got %d, want %d", key, v, e)
			}
		case float64:
			if int(v) != e {
				t.Errorf("%s: got %v, want %d", key, v, e)
			}
		default:
			t.Errorf("%s: got %v (type %T), want %d", key, val, val, e)
		}
	default:
		if !reflect.DeepEqual(val, expected) {
			t.Errorf("%s: got %v, want %v", key, val, expected)
		}
	}
}

func TestExtractECHInbound(t *testing.T) {
	tests := []struct {
		name      string
		tls       map[string]interface{}
		expectNil bool
		expectKey []string
	}{
		{"no ech", map[string]interface{}{}, true, nil},
		{"disabled", map[string]interface{}{"ech": map[string]interface{}{"enabled": false}}, true, nil},
		{"enabled with key", map[string]interface{}{"ech": map[string]interface{}{
			"enabled": true,
			"key":     "-----BEGIN ECH KEYS-----\nABCD\n-----END ECH KEYS-----\n",
		}}, false, []string{"-----BEGIN ECH KEYS-----\nABCD\n-----END ECH KEYS-----\n"}},
		{"enabled with key_path", map[string]interface{}{"ech": map[string]interface{}{
			"enabled":  true,
			"key_path": "/etc/ech/keys.pem",
		}}, false, nil},
		{"enabled no key", map[string]interface{}{"ech": map[string]interface{}{"enabled": true}}, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := kernel.ExtractECHSpec(tt.tls).SingBoxInbound()
			if tt.expectNil {
				if result != nil {
					t.Errorf("expected nil, got %v", result)
				}
				return
			}
			if result == nil {
				t.Fatal("expected non-nil result")
			}
			if result["enabled"] != true {
				t.Errorf("expected enabled=true, got %v", result["enabled"])
			}
			if tt.expectKey != nil && !reflect.DeepEqual(result["key"], tt.expectKey) {
				t.Errorf("key: got %v, want %v", result["key"], tt.expectKey)
			}
		})
	}
}

func TestNaiveUUIDIdentityMapping(t *testing.T) {
	n := &model.NodeSpec{Protocol: "naive", ServerPort: 443, TLS: 1}
	spec := testNodeSpec(n)
	inbound := buildInbound(spec, testUsers, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	users := inbound["users"].([]M)
	if users[0]["username"] != testUsers[0].UUID {
		t.Fatal("authentication identity differs from accounting identity")
	}
	tracker := NewConnTracker(0)
	tracker.setNodeUsers(spec, testUsers)
	canonical, id, _, _, allowed := tracker.resolveUser(testUsers[0].UUID, nil)
	if !allowed || id != testUsers[0].ID || canonical != testUsers[0].UUID {
		t.Fatal("Naive authenticated user rejected")
	}
	rotated := append([]model.UserSpec{}, testUsers...)
	rotated[0].UUID = "22222222-3333-4444-5555-666666666666"
	tracker.setNodeUsers(spec, rotated)
	if _, _, _, _, allowed = tracker.resolveUser(testUsers[0].UUID, nil); allowed {
		t.Fatal("rotated Naive session accepted")
	}
}
