package model

import (
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestProxyProtocolConfigCompatibility(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want *bool
	}{
		{`{}`, new(false)},
		{`{"accept_proxy_protocol":true}`, new(true)},
		{`{"accept_proxy_protocol":false,"networkSettings":{"acceptProxyProtocol":true}}`, new(false)},
		{`{"networkSettings":{"acceptProxyProtocol":true}}`, new(false)},
		{`{"networkSettings":{"acceptProxyProtocol":false}}`, new(false)},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var spec NodeSpec
			if err := json.Unmarshal([]byte(tc.raw), &spec); err != nil {
				t.Fatal(err)
			}
			got := spec.ProxyProtocolSetting()
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatal("接收开关优先级或旧配置状态丢失")
			}
		})
	}
	for _, value := range []bool{true, false} {
		var cfg NodeSpec
		raw := "accept_proxy_protocol: false\n"
		if value {
			raw = "accept_proxy_protocol: true\n"
		}
		if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.AcceptProxyProtocol == nil || *cfg.AcceptProxyProtocol != value {
			t.Fatal("独立配置的开关状态丢失")
		}
	}
}
