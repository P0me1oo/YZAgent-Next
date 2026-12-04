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

func TestSingBoxRuntimeStandaloneHysteriaV1UpdateUsersRebuilds(t *testing.T) {
	port := runtimeDualPort(t)
	standaloneCfg := &config.Config{
		Kernel: config.KernelConfig{Type: "singbox", LogLevel: "fatal", ConfigDir: t.TempDir()},
		Standalone: &config.StandaloneConfig{
			Enabled: true,
			Node: config.StandaloneNodeConfig{
				Protocol:   "hysteria",
				ListenIP:   "127.0.0.1",
				ServerPort: port,
				UpMbps:     100,
				DownMbps:   100,
				ServerName: "localhost",
			},
		},
	}
	node := model.NodeSpecFromStandalone(standaloneCfg)
	node.CustomRoutes = []map[string]any{{"ip_cidr": []string{"127.0.0.1/32"}, "outbound": "direct"}}

	cert := runtimeCertificate(t)
	first, second := runtimeUser(t, 701), runtimeUser(t, 702)
	s := New(standaloneCfg.Kernel)
	if err := s.Start(t.Context(), node, []model.UserSpec{first}, cert); err != nil {
		t.Fatalf("启动独立模式 Hysteria v1 失败: %v", err)
	}
	t.Cleanup(s.Stop)

	echo := runtimeEcho(t)
	firstConn := runtimeDial(t, runtimeClient(t, node, first), echo)
	runtimeExchange(t, firstConn)
	_ = firstConn.Close()
	unit := int64(len(runtimePayload))
	runtimeWaitTraffic(t, s, first.ID, [2]int64{unit, unit})

	// Adding a user on Hysteria v1 must fall back to smooth rebuild instead of failing.
	if added, removed, err := s.UpdateUsers([]model.UserSpec{first, second}); err != nil || added != 1 || removed != 0 {
		t.Fatalf("Hysteria v1 添加用户回退重建失败: added=%d removed=%d err=%v", added, removed, err)
	}
	if !s.IsRunning() {
		t.Fatal("重建后实例未处于运行状态")
	}
	conn1 := runtimeDial(t, runtimeClient(t, node, first), echo)
	runtimeExchange(t, conn1)
	_ = conn1.Close()
	conn2 := runtimeDial(t, runtimeClient(t, node, second), echo)
	runtimeExchange(t, conn2)
	_ = conn2.Close()

	// Removing first user rebuilds and revokes first user's access while preserving traffic totals.
	if added, removed, err := s.UpdateUsers([]model.UserSpec{second}); err != nil || added != 0 || removed != 1 {
		t.Fatalf("Hysteria v1 删除用户回退重建失败: added=%d removed=%d err=%v", added, removed, err)
	}
	runtimeReject(t, runtimeClient(t, node, first), echo)
	conn2Next := runtimeDial(t, runtimeClient(t, node, second), echo)
	runtimeExchange(t, conn2Next)
	_ = conn2Next.Close()

	runtimeWaitTraffic(t, s, first.ID, [2]int64{2 * unit, 2 * unit})
	runtimeWaitTraffic(t, s, second.ID, [2]int64{2 * unit, 2 * unit})

	if _, removed, err := s.UpdateUsers(nil); err != nil || removed != 1 {
		t.Fatalf("Hysteria v1 清空用户回退重建失败: removed=%d err=%v", removed, err)
	}
	runtimeReject(t, runtimeClient(t, node, second), echo)
}
