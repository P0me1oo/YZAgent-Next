package controlplane

import (
	"context"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestLocalControlPlaneInitial(t *testing.T) {
	cp := NewLocalControlPlane(&config.Config{
		Kernel: config.KernelConfig{Type: "singbox", LogLevel: "warn"},
		Standalone: &config.StandaloneConfig{
			Enabled: true,
			Node:    model.NodeSpec{Protocol: "shadowsocks", ServerPort: 8388, Cipher: "aes-128-gcm"},
			Users:   []model.UserSpec{{ID: 1, UUID: "secret"}},
		},
	})
	bootstrap, err := cp.Initial(context.Background(), nil)
	if err != nil {
		t.Fatalf("Initial: %v", err)
	}
	if bootstrap.Config == nil || bootstrap.Config.Protocol != "shadowsocks" || bootstrap.Config.KernelType != "singbox" || bootstrap.Config.PanelManaged {
		t.Fatalf("config: %#v", bootstrap.Config)
	}
	if len(bootstrap.Users) != 1 || bootstrap.Users[0].UUID != "secret" {
		t.Fatalf("users: %#v", bootstrap.Users)
	}
}
