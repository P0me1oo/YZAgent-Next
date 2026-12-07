package model

import (
	"encoding/json"
	"testing"
)

func TestAutoFirewallDefaultsAndPanelMapping(t *testing.T) {
	if !(*NodeSpec)(nil).ManagesFirewall() || !(&NodeSpec{}).ManagesFirewall() {
		t.Fatal("旧配置缺少开关时必须默认开启")
	}
	for _, enabled := range []bool{false, true} {
		var input NodeSpec
		if err := json.Unmarshal([]byte(`{"protocol":"vless","server_port":43222,"auto_firewall":`+map[bool]string{false: "false", true: "true"}[enabled]+`}`), &input); err != nil {
			t.Fatal(err)
		}
		node := input.Clone()
		if node.ManagesFirewall() != enabled {
			t.Fatal("开关在配置解析或克隆时丢失")
		}
		*input.AutoFirewall = !enabled
		if node.ManagesFirewall() != enabled {
			t.Fatal("运行配置与原配置共用了开关指针")
		}
	}
}
