package service

import (
	"context"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/singbox"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/xray"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestSnapshotCredentialRotationReplacesActualCoreAuthentication(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { target.Close() })
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	_, targetPort, _ := net.SplitHostPort(target.Addr().String())
	for _, kind := range []string{"xray", "singbox"} {
		t.Run(kind, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := listener.Addr().(*net.TCPAddr).Port
			listener.Close()
			cfg := config.KernelConfig{Type: kind, LogLevel: "fatal", ConfigDir: t.TempDir()}
			if kind == "singbox" {
				cfg.CustomRoute = []map[string]any{{"action": "route", "outbound": "direct", "override_address": "127.0.0.1"}}
			} else {
				cfg.CustomOutbound = []map[string]any{{"protocol": "freedom", "tag": "direct", "settings": map[string]any{
					"redirect": "127.0.0.1:0", "finalRules": []map[string]any{{"action": "allow", "network": "tcp", "ip": []string{"127.0.0.1/32"}}},
				}}}
			}
			var core kernel.ProxyKernel
			if kind == "xray" {
				core = xray.New(cfg)
			} else {
				core = singbox.New(cfg)
			}
			t.Cleanup(core.Stop)
			s := newTestService(&fakeKernel{})
			s.runtime.kernel, s.cfg.Kernel = core, cfg
			t.Cleanup(s.runtime.cert.Stop)
			previous := model.UserSpec{ID: 1, UUID: randomRelayTestID()}
			replacement := model.UserSpec{ID: 1, UUID: randomRelayTestID()}
			s.prepareUserState([]model.UserSpec{previous})
			node := &model.NodeSpec{
				Protocol: "vless", Network: "tcp", ListenIP: "127.0.0.1", ServerPort: port,
			}
			if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) {
				t.Fatal(s.runtime.err)
			}
			check := func(user model.UserSpec) error {
				ctx, cancel := context.WithTimeout(t.Context(), 750*time.Millisecond)
				defer cancel()
				dial, closeClient, err := healthcheck.ForwardClient(singbox.ProtocolContext(ctx), map[string]any{
					"type": "vless", "server": "127.0.0.1", "server_port": port, "uuid": user.UUID,
				})
				if err != nil {
					return err
				}
				defer closeClient()
				conn, err := dial(ctx, "tcp", net.JoinHostPort("198.51.100.10", targetPort))
				if err != nil {
					return err
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(750 * time.Millisecond))
				if _, err := conn.Write([]byte("test")); err != nil {
					return err
				}
				_, err = io.ReadFull(conn, make([]byte, 4))
				return err
			}
			if err := check(previous); err != nil {
				t.Fatal("initial credential failed", err)
			}
			next := *node
			next.HealthCheck = &model.HealthCheckConfig{Enabled: true, Generation: "new-health", Interval: 60}
			users := []model.UserSpec{replacement}
			result := pullResult{
				config: &next, configHash: computeConfigHash(&next), users: users,
				userHash: computeUserHash(users), generation: s.sync.controlGeneration,
			}
			s.applyPullResult(t.Context(), result)
			s.applyPullResult(t.Context(), result)
			if err := check(replacement); err != nil {
				t.Fatal("replacement credential did not authenticate on "+kind+":"+strconv.Itoa(port), err)
			}
			if err := check(previous); err == nil {
				t.Fatal("old credential still authenticated")
			}
		})
	}
}
