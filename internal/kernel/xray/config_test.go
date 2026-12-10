package xray

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	xrayprotocol "github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/infra/conf/serial"
	hysteriaaccount "github.com/xtls/xray-core/proxy/hysteria/account"
	"github.com/xtls/xray-core/proxy/shadowsocks"
	ss2022 "github.com/xtls/xray-core/proxy/shadowsocks_2022"
	"github.com/xtls/xray-core/proxy/trojan"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/proxy/vmess"
)

func TestNodeFieldsXrayProtocolSettings(t *testing.T) {
	var node model.NodeSpec
	const key = "streamSettings.sockopt.tcpKeepAliveInterval"
	if err := json.Unmarshal([]byte(`{"protocol":"socks","server_port":1080,"protocol_options":{"streamSettings.sockopt.tcpKeepAliveInterval":3}}`), &node); err != nil {
		t.Fatal(err)
	}
	copy := node.Clone()
	copy.ProtocolOptions[key] = float64(4)
	cfg := buildConfig(config.KernelConfig{}, &node, nil, kernel.TLSCert{})
	inbound := cfg["inbounds"].([]M)[0]
	settings := inbound["settings"].(M)
	socket := inbound["streamSettings"].(M)["sockopt"].(M)
	if socket["tcpKeepAliveInterval"] != float64(3) || inbound[key] != nil || settings["auth"] == nil {
		t.Fatal("Xray 未在协议设置内应用扩展值，或内置认证被改写")
	}
	if err := json.Unmarshal([]byte(`{"protocol_options":{"accounts":"invalid"}}`), &node); err == nil {
		t.Fatal("允许写入用户认证设置")
	}
	if err := json.Unmarshal([]byte(`{"protocol":"socks"}`), &node); err != nil || len(node.ProtocolOptions) != 0 {
		t.Fatal("新快照未撤回上一次的扩展参数")
	}
}

var testKernelCfg = config.KernelConfig{
	Type:     "xray",
	LogLevel: "warn",
}

var testUsersPanel = []model.UserSpec{
	{ID: 1, UUID: "279d4f89-3a2c-488d-a67c-2d39a72acdde"},
	{ID: 5, UUID: "4d5965c8-a60c-452a-a943-af83ec0bb0db"},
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

func TestBuildConfig_OutboundPriority(t *testing.T) {
	kcfg := config.KernelConfig{
		LogLevel: "info",
		CustomOutbound: []map[string]any{
			{"tag": "block", "protocol": "dns"},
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

	cfg := buildConfig(kcfg, testNodeSpec(nc), testUsers, kernel.TLSCert{})
	outbounds := cfg["outbounds"].([]M)
	if len(outbounds) != 2 {
		t.Errorf("outbounds: got %d, want 2", len(outbounds))
	}

	var foundDirect, foundBlock bool
	for _, o := range outbounds {
		switch o["tag"].(string) {
		case "direct":
			foundDirect = true
			if o["protocol"] != "socks" {
				t.Errorf("expected 'direct' protocol to be 'socks', got %v", o["protocol"])
			}
		case "block":
			foundBlock = true
			if o["protocol"] != "dns" {
				t.Errorf("expected 'block' protocol to be 'dns', got %v", o["protocol"])
			}
		}
	}
	if !foundDirect || !foundBlock {
		t.Errorf("missing outbounds: direct=%v, block=%v", foundDirect, foundBlock)
	}
}

func TestBuildConfig_AllProtocols_RealXrayDecoder(t *testing.T) {
	cert := validTestTLSCert(t)
	ss2022Key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	realityKey := base64.RawURLEncoding.EncodeToString(make([]byte, 32))

	protocols := []struct {
		name string
		nc   model.NodeSpec
	}{
		{
			name: "vmess-ws-tls",
			nc: model.NodeSpec{
				Protocol: "vmess", ServerPort: 10086, Network: "ws", TLS: 1,
				NetworkSettings: map[string]any{"path": "/vmess", "host": "example.com"},
			},
		},
		{
			name: "vless-reality",
			nc: model.NodeSpec{
				Protocol: "vless", ServerPort: 443, Network: "tcp", TLS: 2, Flow: "xtls-rprx-vision",
				TLSSettings: map[string]any{
					"private_key": realityKey,
					"short_id":    "0123456789abcdef",
					"server_name": "www.example.com",
					"dest":        "www.example.com:443",
				},
			},
		},
		{
			name: "trojan-grpc-tls",
			nc: model.NodeSpec{
				Protocol: "trojan", ServerPort: 443, Network: "grpc", TLS: 1, ServerName: "example.com",
				NetworkSettings: map[string]any{"service_name": "trojan-grpc"},
			},
		},
		{
			name: "shadowsocks-aes",
			nc:   model.NodeSpec{Protocol: "shadowsocks", ServerPort: 8388, Cipher: "aes-128-gcm"},
		},
		{
			name: "shadowsocks-2022",
			nc:   model.NodeSpec{Protocol: "shadowsocks", ServerPort: 8388, Cipher: "2022-blake3-aes-128-gcm", ServerKey: ss2022Key},
		},
		{
			name: "hysteria2",
			nc:   model.NodeSpec{Protocol: "hysteria", ServerPort: 24443, Version: 2},
		},
		{
			name: "socks",
			nc:   model.NodeSpec{Protocol: "socks", ServerPort: 1080},
		},
		{
			name: "http",
			nc:   model.NodeSpec{Protocol: "http", ServerPort: 8080},
		},
	}

	for _, tc := range protocols {
		t.Run(tc.name, func(t *testing.T) {
			data, err := marshalConfig(testKernelCfg, testNodeSpec(&tc.nc), testUsers, cert)
			if err != nil {
				t.Fatalf("marshalConfig(%s): %v", tc.name, err)
			}
			pbCfg, err := serial.LoadJSONConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("xray serial.LoadJSONConfig rejected %s: %v\njson: %s", tc.name, err, data)
			}
			if len(pbCfg.Inbound) == 0 || len(pbCfg.Outbound) < 2 {
				t.Fatalf("unexpected decoded xray counts: inbounds=%d outbounds=%d", len(pbCfg.Inbound), len(pbCfg.Outbound))
			}
		})
	}
}

func TestBuildInbound(t *testing.T) {
	stubCert := kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")}
	cases := []struct {
		name  string
		nc    model.NodeSpec
		cert  kernel.TLSCert
		check func(*testing.T, M)
	}{
		{
			name: "vmess_users_and_stats",
			nc:   model.NodeSpec{Protocol: "vmess", ServerPort: 10086},
			check: func(t *testing.T, cfg M) {
				if _, ok := cfg["stats"]; !ok {
					t.Error("stats not enabled")
				}
				level0 := cfg["policy"].(M)["levels"].(M)["0"].(M)
				if level0["statsUserUplink"] != true || level0["statsUserDownlink"] != true {
					t.Error("user stats policy not enabled")
				}
				ib := cfg["inbounds"].([]M)[0]
				if ib["protocol"] != "vmess" {
					t.Fatalf("expected protocol vmess, got %v", ib["protocol"])
				}
				clients := ib["settings"].(M)["clients"].([]M)
				if len(clients) != 2 || clients[0]["email"] != "user@1" || clients[0]["id"] != testUsers[0].UUID {
					t.Fatalf("unexpected vmess clients: %#v", clients)
				}
			},
		},
		{
			name: "vless_flow_and_reality",
			nc: model.NodeSpec{
				Protocol: "vless", ServerPort: 443, Flow: "xtls-rprx-vision", TLS: 2,
				TLSSettings: map[string]any{"private_key": "pk", "server_name": "example.com"},
			},
			check: func(t *testing.T, cfg M) {
				ib := cfg["inbounds"].([]M)[0]
				clients := ib["settings"].(M)["clients"].([]M)
				if clients[0]["flow"] != "xtls-rprx-vision" {
					t.Errorf("expected flow xtls-rprx-vision, got %v", clients[0]["flow"])
				}
				if ib["streamSettings"].(M)["security"] != "reality" {
					t.Errorf("expected security reality, got %v", ib["streamSettings"].(M)["security"])
				}
			},
		},
		{
			name: "hysteria2_users",
			nc:   model.NodeSpec{Protocol: "hysteria", ServerPort: 24443, Version: 2, UpMbps: 20, DownMbps: 100},
			cert: stubCert,
			check: func(t *testing.T, cfg M) {
				inbounds := cfg["inbounds"].([]M)
				rates := inbounds[0]["streamSettings"].(M)["finalMask"].(M)["quicParams"].(M)
				if rates["brutalUp"] != "100 mbps" || rates["brutalDown"] != "20 mbps" {
					t.Errorf("server send and receive rates = %v", rates)
				}
				settings := inbounds[0]["settings"].(M)
				if settings["version"] != 2 {
					t.Fatalf("settings.version = %#v, want 2", settings["version"])
				}
				clients := settings["clients"].([]M)
				if len(clients) != len(testUsers) || clients[0]["auth"] != testUsers[0].UUID || clients[0]["email"] != "user@1" {
					t.Fatalf("unexpected Hysteria clients: %#v", clients)
				}
			},
		},
		{
			name: "shadowsocks_traditional_multiuser",
			nc:   model.NodeSpec{Protocol: "shadowsocks", ServerPort: 8388, Cipher: "aes-128-gcm"},
			check: func(t *testing.T, cfg M) {
				settings := cfg["inbounds"].([]M)[0]["settings"].(M)
				if settings["method"] != "aes-128-gcm" {
					t.Errorf("expected method aes-128-gcm, got %v", settings["method"])
				}
				clients := settings["clients"].([]M)
				if len(clients) != len(testUsers) || clients[0]["method"] != "aes-128-gcm" || clients[0]["password"] != testUsers[0].UUID {
					t.Fatalf("unexpected shadowsocks clients: %#v", clients)
				}
			},
		},
		{
			name: "shadowsocks_2022_multiuser",
			nc:   model.NodeSpec{Protocol: "shadowsocks", ServerPort: 8388, Cipher: "2022-blake3-aes-128-gcm", ServerKey: "server-key"},
			check: func(t *testing.T, cfg M) {
				settings := cfg["inbounds"].([]M)[0]["settings"].(M)
				if settings["password"] != "server-key" {
					t.Errorf("expected server key, got %v", settings["password"])
				}
				clients := settings["clients"].([]M)
				want := base64.StdEncoding.EncodeToString([]byte(testUsers[0].UUID[:16]))
				if len(clients) != 2 || clients[0]["password"] != want {
					t.Fatalf("first SS2022 user password = %v, want %q", clients[0]["password"], want)
				}
			},
		},
		{
			name: "socks_accounts",
			nc:   model.NodeSpec{Protocol: "socks", ServerPort: 1080},
			check: func(t *testing.T, cfg M) {
				accounts := cfg["inbounds"].([]M)[0]["settings"].(M)["accounts"].([]M)
				if len(accounts) == 0 || accounts[0]["email"] != "user@1" {
					t.Fatalf("unexpected socks accounts: %#v", accounts)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := buildConfig(testKernelCfg, testNodeSpec(&tc.nc), testUsers, tc.cert)
			tc.check(t, cfg)
		})
	}
}

func TestToMemoryUser(t *testing.T) {
	user := model.UserSpec{ID: 42, UUID: "11111111-1111-1111-1111-111111111111"}
	tests := []struct {
		name     string
		protocol string
		node     model.NodeSpec
		check    func(*testing.T, any)
	}{
		{
			name: "hysteria2", protocol: "hysteria", node: model.NodeSpec{Protocol: "hysteria", Version: 2},
			check: func(t *testing.T, account any) {
				got, ok := account.(*hysteriaaccount.MemoryAccount)
				if !ok || got.Auth != user.UUID {
					t.Fatalf("Hysteria2 account = %#v", account)
				}
			},
		},
		{
			name: "vmess", protocol: "vmess", node: model.NodeSpec{Protocol: "vmess"},
			check: func(t *testing.T, account any) {
				got, ok := account.(*vmess.MemoryAccount)
				if !ok || got.ID == nil || got.Security != xrayprotocol.SecurityType_AUTO {
					t.Fatalf("VMess account = %#v", account)
				}
			},
		},
		{
			name: "vless", protocol: "vless", node: model.NodeSpec{Protocol: "vless", Flow: "xtls-rprx-vision"},
			check: func(t *testing.T, account any) {
				got, ok := account.(*vless.MemoryAccount)
				if !ok || got.ID == nil || got.Flow != "xtls-rprx-vision" || got.Encryption != "none" {
					t.Fatalf("VLESS account = %#v", account)
				}
			},
		},
		{
			name: "trojan", protocol: "trojan", node: model.NodeSpec{Protocol: "trojan"},
			check: func(t *testing.T, account any) {
				got, ok := account.(*trojan.MemoryAccount)
				if !ok || got.Password != user.UUID || len(got.Key) != 56 {
					t.Fatalf("Trojan account = %#v", account)
				}
			},
		},
		{
			name: "shadowsocks-traditional", protocol: "shadowsocks", node: model.NodeSpec{Protocol: "shadowsocks", Cipher: "aes-128-gcm"},
			check: func(t *testing.T, account any) {
				got, ok := account.(*shadowsocks.MemoryAccount)
				if !ok || got.Password != user.UUID || got.CipherType != shadowsocks.CipherType_AES_128_GCM {
					t.Fatalf("Shadowsocks account = %#v", account)
				}
			},
		},
		{
			name: "shadowsocks-2022", protocol: "shadowsocks", node: model.NodeSpec{Protocol: "shadowsocks", Cipher: "2022-blake3-aes-128-gcm"},
			check: func(t *testing.T, account any) {
				got, ok := account.(*ss2022.MemoryAccount)
				want := base64.StdEncoding.EncodeToString([]byte(user.UUID[:16]))
				if !ok || got.ToProto().(*ss2022.Account).Key != want {
					t.Fatalf("Shadowsocks 2022 account = %#v", account)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := toMemoryUser(tc.protocol, &tc.node, user)
			if err != nil {
				t.Fatalf("toMemoryUser() error = %v", err)
			}
			if got.Email != "user@42" || got.Level != 0 {
				t.Fatalf("MemoryUser = %#v", got)
			}
			tc.check(t, got.Account)
		})
	}

	for _, cipher := range []string{"none", "plain"} {
		t.Run("reject_"+cipher, func(t *testing.T) {
			if _, err := toMemoryUser("shadowsocks", &model.NodeSpec{Protocol: "shadowsocks", Cipher: cipher}, user); err == nil {
				t.Fatalf("toMemoryUser(%q) succeeded; removed plaintext cipher must fail", cipher)
			}
		})
	}
}

func TestBuildRouting(t *testing.T) {
	cases := []struct {
		name   string
		panel  []model.RouteRule
		custom []model.CustomRouteRule
		raw    []map[string]any
		check  func(*testing.T, []M)
	}{
		{
			name: "default",
			check: func(t *testing.T, rules []M) {
				if len(rules) != 1 || rules[0]["outboundTag"] != "block" || len(rules[0]["ip"].([]string)) < 5 {
					t.Fatalf("unexpected default routing rules: %#v", rules)
				}
			},
		},
		{
			name: "panel_rules",
			panel: []model.RouteRule{
				{ID: 1, Match: []string{"*.baidu.com", "*.qq.com", "10.0.0.0/8"}, Action: "block"},
				{ID: 2, Match: []string{"*.google.com"}, Action: "direct"},
			},
			check: func(t *testing.T, rules []M) {
				if len(rules) != 4 {
					t.Fatalf("expected 4 rules, got %d", len(rules))
				}
				domains := rules[1]["domain"].([]string)
				if len(domains) != 2 || domains[0] != "domain:baidu.com" || domains[1] != "domain:qq.com" || rules[1]["outboundTag"] != "yz-panel-block-1" {
					t.Fatalf("unexpected domain block rule: %#v", rules[1])
				}
				ips := rules[2]["ip"].([]string)
				if len(ips) != 1 || ips[0] != "10.0.0.0/8" {
					t.Fatalf("unexpected IP block rule: %#v", rules[2])
				}
				if rules[3]["outboundTag"] != "direct" {
					t.Fatalf("expected direct rule, got %v", rules[3]["outboundTag"])
				}
			},
		},
		{
			name: "custom_route_rules",
			custom: []model.CustomRouteRule{{
				Name: "proxy-web",
				Match: model.RouteMatch{
					Domains:        []string{"full.example.com"},
					DomainSuffixes: []string{"example.org"},
					Ports:          []string{"80", "443-445"},
					Networks:       []string{"tcp", "udp"},
					SourceCIDRs:    []string{"192.168.1.0/24"},
					SourcePorts:    []string{"1000-1002"},
				},
				Action: model.RouteAction{Type: "route", Target: "warp-jp"},
			}},
			check: func(t *testing.T, rules []M) {
				if len(rules) != 2 || rules[0]["outboundTag"] != "warp-jp" {
					t.Fatalf("unexpected custom route rules: %#v", rules)
				}
				if got := rules[0]["domain"].([]string); len(got) != 2 || got[0] != "full.example.com" || got[1] != "domain:example.org" {
					t.Fatalf("unexpected custom domains: %v", got)
				}
				if rules[0]["port"] != "80,443-445" || rules[0]["network"] != "tcp,udp" || rules[0]["source"].([]string)[0] != "192.168.1.0/24" || rules[0]["sourcePort"] != "1000-1002" {
					t.Fatalf("unexpected custom matchers: %#v", rules[0])
				}
			},
		},
		{
			name: "structured_custom_rules_first",
			custom: []model.CustomRouteRule{{
				Match:  model.RouteMatch{DomainSuffixes: []string{"structured.example"}},
				Action: model.RouteAction{Type: "direct"},
			}},
			raw: []map[string]any{{"type": "field", "domain": []string{"keyword:raw"}, "outboundTag": "raw-tag"}},
			check: func(t *testing.T, rules []M) {
				if rules[0]["outboundTag"] != "direct" || rules[1]["outboundTag"] != "raw-tag" {
					t.Fatalf("unexpected rule priority: %#v", rules[:2])
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			routing := buildRouting(testRouteRules(tc.panel), tc.custom, tc.raw, nil, nil)
			tc.check(t, routing["rules"].([]M))
		})
	}
}

func TestBuildConfig_LogLevel(t *testing.T) {
	for _, tc := range []struct {
		input, expected string
	}{
		{"debug", "debug"},
		{"info", "info"},
		{"warn", "warning"},
		{"error", "error"},
		{"", "warning"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if result := xrayLogLevel(tc.input); result != tc.expected {
				t.Errorf("xrayLogLevel(%q) = %q, want %q", tc.input, result, tc.expected)
			}
		})
	}
}

func TestSS2022DynamicUserKeyMatchesStaticConfig(t *testing.T) {
	user := model.UserSpec{ID: 15, UUID: "01234567-89ab-cdef-0123-456789abcdef"}
	for _, tc := range []struct {
		cipher string
		size   int
	}{
		{cipher: "2022-blake3-aes-128-gcm", size: 16},
		{cipher: "2022-blake3-aes-256-gcm", size: 32},
	} {
		t.Run(tc.cipher, func(t *testing.T) {
			node := &model.NodeSpec{Protocol: "shadowsocks", Cipher: tc.cipher, ServerKey: "server-key"}
			inbound := buildShadowsocks(M{}, node, []model.UserSpec{user})
			staticKey := inbound["settings"].(M)["clients"].([]M)[0]["password"].(string)
			memoryUser, err := toMemoryUser("shadowsocks", node, user)
			if err != nil {
				t.Fatalf("toMemoryUser() error = %v", err)
			}
			dynamicKey := memoryUser.Account.(*ss2022.MemoryAccount).ToProto().(*ss2022.Account).Key
			want := base64.StdEncoding.EncodeToString([]byte(user.UUID[:tc.size]))
			if staticKey != want || dynamicKey != want {
				t.Fatalf("SS2022 keys differ: static=%q dynamic=%q want=%q", staticKey, dynamicKey, want)
			}
		})
	}
}

func TestEchPEMToBase64AndExtractECHServerKeys(t *testing.T) {
	rawBytes := []byte{0x00, 0x04, 0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x03, 0xCA, 0xFE, 0x00}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "ECH KEYS", Bytes: rawBytes}))
	expected := base64.StdEncoding.EncodeToString(rawBytes)

	if got := kernel.ECHPEMToBase64([]byte(pemStr)); got != expected {
		t.Errorf("echPEMToBase64 got %q, want %q", got, expected)
	}
	wrongPEM := string(pem.EncodeToMemory(&pem.Block{Type: "ECH CONFIGS", Bytes: rawBytes}))
	if got := kernel.ECHPEMToBase64([]byte(wrongPEM)); got != "" {
		t.Errorf("echPEMToBase64 should reject ECH CONFIGS, got %q", got)
	}
	if got := kernel.ECHPEMToBase64([]byte("-----BEGIN GARBAGE-----\nwhat\n-----END GARBAGE-----")); got != "" {
		t.Errorf("echPEMToBase64 should reject invalid PEM, got %q", got)
	}
	if got := kernel.ECHPEMToBase64([]byte("AAQDQKDIAAMD")); got != "AAQDQKDIAAMD" {
		t.Errorf("echPEMToBase64 raw passthrough: got %q", got)
	}

	for _, tt := range []struct {
		name   string
		tls    map[string]any
		expect string
	}{
		{"no ech", map[string]any{}, ""},
		{"disabled", map[string]any{"ech": map[string]any{"enabled": false, "key": pemStr}}, ""},
		{"enabled with key", map[string]any{"ech": map[string]any{"enabled": true, "key": pemStr}}, expected},
		{"enabled no key", map[string]any{"ech": map[string]any{"enabled": true}}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := kernel.ExtractECHServerKeys(tt.tls); got != tt.expect {
				t.Errorf("got %q, want %q", got, tt.expect)
			}
		})
	}
}

func realityNodeConfig() *model.NodeSpec {
	return &model.NodeSpec{
		Protocol:   "vless",
		ServerPort: 443,
		Flow:       "xtls-rprx-vision",
		TLS:        2,
		TLSSettings: map[string]any{
			"private_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
			"server_name": "www.example.com",
			"short_id":    "0123456789abcdef",
		},
	}
}

func realitySettingsOf(t *testing.T, kcfg config.KernelConfig, nc *model.NodeSpec) map[string]any {
	t.Helper()
	cfg := buildConfig(kcfg, testNodeSpec(nc), testUsers, kernel.TLSCert{})
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	inbounds := parsed["inbounds"].([]any)
	ss := inbounds[0].(map[string]any)["streamSettings"].(map[string]any)
	reality, ok := ss["realitySettings"].(map[string]any)
	if !ok {
		t.Fatalf("realitySettings = %#v, want object", ss["realitySettings"])
	}
	return reality
}

func TestBuildConfig_RealityMinClientVer(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"default", "", config.DefaultRealityMinClientVer},
		{"override", "1.8.4", "1.8.4"},
		{"invalid_fallback", "not-a-version", config.DefaultRealityMinClientVer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kcfg := testKernelCfg
			kcfg.RealityMinClientVer = tc.input
			reality := realitySettingsOf(t, kcfg, realityNodeConfig())
			if reality["minClientVer"] != tc.want {
				t.Errorf("minClientVer = %v, want %v", reality["minClientVer"], tc.want)
			}
		})
	}

	for _, minVer := range []string{"", "0.0.0", "1.8.4", "26.3.27"} {
		kcfg := testKernelCfg
		kcfg.RealityMinClientVer = minVer
		data, err := marshalConfig(kcfg, testNodeSpec(realityNodeConfig()), testUsers, kernel.TLSCert{})
		if err != nil {
			t.Fatalf("marshalConfig(%q) error = %v", minVer, err)
		}
		if _, err := serial.LoadJSONConfig(bytes.NewReader(data)); err != nil {
			t.Fatalf("Xray rejected REALITY config with reality_min_client_ver %q: %v", minVer, err)
		}
	}
}

func TestSocksTLSAndExplicitALPN(t *testing.T) {
	for _, protocol := range []string{"socks", "http", "trojan", "vless"} {
		t.Run(protocol, func(t *testing.T) {
			n := &model.NodeSpec{
				Protocol: protocol, ServerPort: 24443, Network: "tcp", TLS: 1,
				TLSSettings: map[string]any{"server_name": "proxy.example", "alpn": []string{"http/1.1"}},
			}
			inbound := buildInbound(testKernelCfg, n, testUsers, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
			stream, ok := inbound["streamSettings"].(M)
			if !ok || stream["security"] != "tls" {
				t.Fatal("TLS setting ignored")
			}
			alpn := stream["tlsSettings"].(M)["alpn"].([]string)
			if len(alpn) != 1 || alpn[0] != "http/1.1" {
				t.Fatal("ALPN setting ignored")
			}
		})
	}
}
