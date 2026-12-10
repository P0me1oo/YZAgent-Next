package model

import (
	"strings"
	"testing"
)

func TestHysteriaSalamanderValidation(t *testing.T) {
	for _, tc := range []struct {
		name, core, obfs, password string
		valid                      bool
	}{
		{"disabled", "xray", "", "", true},
		{"enabled without password", "xray", "salamander", "", false},
		{"one byte", "xray", "salamander", "a", false},
		{"two bytes", "xray", "salamander", "ab", false},
		{"three bytes", "xray", "salamander", "界", false},
		{"four bytes", "xray", "salamander", "界a", true},
		{"ordinary sing-box", "singbox", "salamander", "a", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &NodeSpec{Protocol: "hysteria", Version: 2, Obfs: tc.obfs, ObfsPassword: tc.password}
			err := ValidateNodeSpec(n, KernelConfig{Type: tc.core})
			if (err == nil) != tc.valid {
				t.Fatalf("ValidateNodeSpec() = %v, want valid=%v", err, tc.valid)
			}
		})
	}
}

func TestValidateNodeSpec_CustomOutboundsAndRoutes(t *testing.T) {
	t.Run("valid custom outbounds and route targets", func(t *testing.T) {
		node := &NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []OutboundConfig{
				{Tag: "warp", Protocol: "wireguard", Settings: map[string]any{"server": "1.1.1.1", "server_port": 2408, "private_key": "pk"}},
				{Tag: "proxy", Protocol: "socks", ProxyTag: "warp", Settings: map[string]any{"server": "2.2.2.2", "server_port": 1080}},
			},
			CustomRouteRules: []CustomRouteRule{{
				Action: RouteAction{Type: "route", Target: "proxy"},
				Match:  RouteMatch{DomainSuffixes: []string{"example.com"}},
			}},
		}
		if err := ValidateNodeSpec(node, KernelConfig{Type: "singbox"}); err != nil {
			t.Fatalf("ValidateNodeSpec: %v", err)
		}
	})

	t.Run("invalid custom outbounds", func(t *testing.T) {
		err := ValidateNodeSpec(&NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []OutboundConfig{{
				Tag: "proxy", Protocol: "socks", ProxyTag: "missing", Settings: map[string]any{"server": "2.2.2.2", "server_port": 1080},
			}},
		}, KernelConfig{Type: "singbox"})
		if err == nil || !strings.Contains(err.Error(), `custom_outbounds[0].proxy_tag references unknown outbound "missing"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("reject unsupported protocol for kernel", func(t *testing.T) {
		err := ValidateNodeSpec(&NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []OutboundConfig{{
				Tag: "hy2", Protocol: "hysteria2", Settings: map[string]any{"server": "2.2.2.2", "server_port": 8443},
			}},
		}, KernelConfig{Type: "xray"})
		if err == nil || !strings.Contains(err.Error(), `protocol "hysteria2" is not supported by kernel "xray"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("reject unknown route target", func(t *testing.T) {
		err := ValidateNodeSpec(&NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []OutboundConfig{{
				Tag: "warp", Protocol: "wireguard", Settings: map[string]any{"server": "1.1.1.1", "server_port": 2408, "private_key": "pk"},
			}},
			CustomRouteRules: []CustomRouteRule{{
				Action: RouteAction{Type: "route", Target: "missing"},
				Match:  RouteMatch{DomainSuffixes: []string{"example.com"}},
			}},
		}, KernelConfig{Type: "singbox"})
		if err == nil || !strings.Contains(err.Error(), `custom_route_rules[0].action.target references unknown outbound "missing"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
