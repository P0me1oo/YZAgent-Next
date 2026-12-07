package model

import (
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPortHoppingPanelMappingAndValidation(t *testing.T) {
	var received NodeSpec
	if err := json.Unmarshal([]byte(`{"protocol":"hysteria","version":2,"server_port":8443,"port_hopping":"20000-20010,20300"}`), &received); err != nil {
		t.Fatal(err)
	}
	for _, kernel := range []string{"xray", "singbox"} {
		node := received.Clone()
		if err := ValidateNodeSpec(node, KernelConfig{Type: kernel}); err != nil {
			t.Fatal(err)
		}
		if node.ServerPort != 8443 || node.PortHopping != received.PortHopping {
			t.Fatal("配置解析丢失跳跃范围或改写实际监听端口")
		}
		for _, invalid := range []string{"20010-20000", "65536", "20000,", "0"} {
			node.PortHopping = invalid
			if ValidateNodeSpec(node, KernelConfig{Type: kernel}) == nil {
				t.Fatal("应拒绝无效跳跃范围")
			}
		}
		node.PortHopping, node.Protocol = received.PortHopping, "vless"
		if ValidateNodeSpec(node, KernelConfig{Type: kernel}) == nil {
			t.Fatal("应拒绝非 HY2 协议的跳跃配置")
		}
	}
}

func TestPortHoppingStandaloneMapping(t *testing.T) {
	var node NodeSpec
	if err := yaml.Unmarshal([]byte("protocol: hysteria\nversion: 2\nserver_port: 8443\nport_hopping: 20000-20010,20300\n"), &node); err != nil {
		t.Fatal(err)
	}
	if node.PortHopping != "20000-20010,20300" || node.ServerPort != 8443 {
		t.Fatal("独立模式 YAML 解析丢失端口设置")
	}
}
