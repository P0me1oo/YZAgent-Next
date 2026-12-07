//go:build with_quic

package singbox

import (
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestSingBoxRuntimeQUICUserLifecycle(t *testing.T) {
	for _, protocol := range []string{"hysteria2", "tuic"} {
		t.Run(protocol, func(t *testing.T) { testRuntimeUserLifecycle(t, protocol) })
	}
}

func TestSingBoxRuntimeQUICUDPUserLifecycle(t *testing.T) {
	for _, protocol := range []string{"hysteria2", "tuic"} {
		t.Run(protocol, func(t *testing.T) { testRuntimeUDPUserLifecycle(t, protocol) })
	}
}

func TestSingBoxRuntimeStandaloneRejectsHysteriaV1(t *testing.T) {
	for _, version := range []int{0, 1} {
		standaloneCfg := &config.Config{
			Kernel: config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()},
			Standalone: &config.StandaloneConfig{
				Enabled: true,
				Node: model.NodeSpec{
					Protocol:   "hysteria",
					ListenIP:   "127.0.0.1",
					ServerPort: runtimeDualPort(t),
					Version:    version,
					ServerName: "localhost",
				},
			},
		}
		node := standaloneCfg.Standalone.Node.Clone()
		s := New(standaloneCfg.Kernel)
		t.Cleanup(s.Stop)
		if err := s.Start(t.Context(), node, []model.UserSpec{runtimeUser(t, 701)}, runtimeCertificate(t)); err == nil {
			t.Fatalf("version %d: 独立模式不应再允许启动 Hysteria v1", version)
		}
	}
}
