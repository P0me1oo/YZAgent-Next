package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/gofrs/uuid/v5"
)

func TestUserSnapshotRemovalRestartsCorrectedRuntime(t *testing.T) {
	ctx := context.Background()
	k := &fakeKernel{startErr: errors.New("测试用户应用失败")}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 12345}
	s.updateUserState([]model.UserSpec{{ID: 1}, {ID: 2}})
	if s.startKernel(ctx, s.runtime.lastConfig, s.runtime.lastUsers) || k.startCalls != 1 {
		t.Fatal("故障注入未生效")
	}
	k.startErr = nil
	if s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}, {ID: 2}}, "") || k.startCalls != 1 {
		t.Fatal("删除不存在的用户不应重试相同失败快照")
	}
	if !s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}}, "") {
		t.Fatal("删除导致故障的用户后未恢复运行")
	}
	if !k.running || k.startCalls != 2 || s.runtime.err != nil || len(k.startUsers) != 1 || k.startUsers[0].ID != 1 {
		t.Fatalf("恢复时未应用剩余用户: running=%v starts=%d error=%v", k.running, k.startCalls, s.runtime.err)
	}
	s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}}, "")
	if k.startCalls != 2 {
		t.Fatal("重复删除触发了额外启动")
	}
}

func TestUserChangesCannotBypassRemoteCertificateFailure(t *testing.T) {
	for _, action := range []string{"add", "remove", "remove_last", "uuid"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			k := &fakeKernel{running: true}
			s := newTestService(k)
			s.cfg.Cert.CertDir = t.TempDir()
			s.updateUserState([]model.UserSpec{{ID: 1}, {ID: 2}})
			pending := &model.NodeSpec{
				Protocol: "vless", ServerPort: 12345, TLS: 1,
				CertConfig: &config.CertConfig{
					CertMode: "file",
					CertFile: filepath.Join(t.TempDir(), "missing.crt"),
					KeyFile:  filepath.Join(t.TempDir(), "missing.key"),
				},
			}
			if s.applyConfigUpdate(ctx, pending, computeConfigHash(pending)) {
				t.Fatal("故障注入未生效")
			}
			previousFailure := s.runtime.failedHash
			switch action {
			case "add":
				s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}, {ID: 2}, {ID: 3}}, "")
			case "remove":
				s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}}, "")
			case "remove_last":
				s.applyUserUpdate(ctx, []model.UserSpec{}, "")
			case "uuid":
				id, err := uuid.NewV4()
				if err != nil {
					t.Fatal(err)
				}
				s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}, {ID: 2, UUID: id.String()}}, "")
			}
			if k.running || k.startCalls != 0 || s.runtime.err == nil || !strings.Contains(s.runtime.err.Error(), "certificate configuration") {
				t.Fatalf("用户变化绕过了无效证书: running=%v starts=%d error=%v", k.running, k.startCalls, s.runtime.err)
			}
			if previousFailure == s.runtime.failedHash || !s.runtimeAttemptBlocked(s.runtime.lastConfig, s.runtime.lastUsers) {
				t.Fatal("未记录最新失败快照，可能重复重试")
			}
			if action == "remove_last" && s.runtime.lastUsers == nil {
				t.Fatal("删除最后一个用户丢失了明确的空集合")
			}
			corrected := *pending
			corrected.TLS = 0
			corrected.CertConfig = &config.CertConfig{CertMode: "none"}
			if !s.applyConfigUpdate(ctx, &corrected, computeConfigHash(&corrected)) || s.runtime.err != nil {
				t.Fatalf("证书配置修正后未恢复: %v", s.runtime.err)
			}
			if k.running != (len(s.runtime.lastUsers) > 0) {
				t.Fatal("修正后的运行状态与用户快照不符")
			}
		})
	}
}

func TestInvalidConfigSnapshotsReachRuntimeAndRecover(t *testing.T) {
	for _, source := range []string{"node", "machine"} {
		for _, mode := range []string{"initial", "poll", "ws"} {
			t.Run(source+"/"+mode, func(t *testing.T) {
				var corrected atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api/v2/server/handshake":
						_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true},"websocket":{"enabled":false},"settings":{"push_interval":5,"pull_interval":1}}`))
					case "/api/v2/server/config", "/api/v2/server/realtime/sync":
						body := `{"protocol":"vless","server_port":12345,"custom_outbounds":[{"tag":"invalid","protocol":"direct","proxy_tag":"missing"}]}`
						if corrected.Load() {
							body = `{"protocol":"vless","server_port":12345}`
						}
						if r.URL.Path == "/api/v2/server/realtime/sync" {
							seq := "1"
							if corrected.Load() {
								seq = "2"
							}
							body = `{"data":{"control":{"epoch":"test","sequence":` + seq + `,"node_id":1,"config":` + body + `,"users":[{"id":1},{"id":2}]}}}`
						}
						_, _ = w.Write([]byte(body))
					default:
						w.WriteHeader(http.StatusNotFound)
					}
				}))
				defer server.Close()
				k := &fakeKernel{running: mode != "initial"}
				s := newTestService(k)
				pcfg := config.PanelConfig{URL: server.URL, MachineID: 1, NodeID: 1}
				client := panel.NewClient(pcfg)
				if _, err := client.HandshakeContext(t.Context()); err != nil {
					t.Fatal(err)
				}
				s.cp = controlplane.NewMachinePanelControlPlane(client, nil)
				s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 12345}
				s.runtime.lastConfigHash = computeConfigHash(s.runtime.lastConfig)
				s.updateUserState([]model.UserSpec{{ID: 1}})
				ctx := context.Background()
				applySnapshot := func() {
					snapshot, err := s.cp.Poll(ctx)
					if err != nil {
						t.Fatalf("配置快照未送达服务: %v", err)
					}
					if mode == "ws" {
						event := controlplane.Event{Type: controlplane.EventSyncSnapshot, Version: snapshot.ControlVersion, Config: snapshot.Config, Users: snapshot.Users}
						if source == "machine" {
							if s.sync.mailbox == nil {
								s.sync.mailbox = controlplane.NewNodeMailbox()
								s.sync.mailbox.MarkReady()
							}
							s.sync.mailbox.Apply(event)
							s.drainMachineMailbox(ctx)
						} else {
							s.handleWSEvent(ctx, event)
						}
					} else {
						s.applyPullResult(ctx, pullResult{controlVersion: snapshot.ControlVersion, generation: s.sync.controlGeneration, config: snapshot.Config, configHash: computeConfigHash(snapshot.Config), users: snapshot.Users, userHash: computeUserHash(snapshot.Users)})
					}
				}
				if mode == "initial" {
					if err := s.initialSetup(ctx); err != nil {
						t.Fatalf("初始配置错误结束了控制通道: %v", err)
					}
				} else {
					applySnapshot()
				}
				if k.running || s.runtime.err == nil || !strings.Contains(s.runtime.err.Error(), "unknown outbound") || len(s.runtime.lastConfig.CustomOutbounds) != 1 {
					t.Fatalf("未停止内核并保留失败配置: running=%v error=%v", k.running, s.runtime.err)
				}
				applySnapshot()
				s.trackAndEnforce(ctx)
				if k.startCalls != 0 || k.reloadCalls != 0 {
					t.Fatal("重复失败配置或后台采样触发了内核应用")
				}
				s.applyUserUpdate(ctx, []model.UserSpec{{ID: 1}, {ID: 2}, {ID: 3}}, "")
				if k.running || s.runtime.err == nil || k.startCalls != 0 {
					t.Fatal("用户更新绕过了无效出站配置")
				}
				corrected.Store(true)
				applySnapshot()
				if !k.running || s.runtime.err != nil || k.startCalls != 1 {
					t.Fatalf("修正配置后未恢复: running=%v error=%v starts=%d", k.running, s.runtime.err, k.startCalls)
				}
			})
		}
	}
}

func TestLocalCertificateFailureKeepsInitialControlChannel(t *testing.T) {
	s := newTestService(&fakeKernel{})
	s.cfg.Standalone = &config.StandaloneConfig{}
	s.cfg.Standalone.Node.Protocol = "vless"
	s.cfg.Cert = config.CertConfig{CertMode: "file", CertFile: filepath.Join(t.TempDir(), "missing.crt")}
	s.cp = controlplane.NewLocalControlPlane(s.cfg)
	if err := s.initialSetup(context.Background()); err != nil {
		t.Fatalf("证书错误结束了控制通道: %v", err)
	}
	if s.runtime.err == nil || s.runtime.kernel.IsRunning() {
		t.Fatal("本地证书错误未进入失败状态")
	}
}

func TestPollNetworkFailurePreservesRunningRuntime(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	s.cp = &certRenewalPollSource{pollErr: errors.New("测试网络错误")}
	s.sync.pullResults = make(chan pullResult, 1)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}
	previous := s.runtime.lastConfig
	s.pullViaAPIAsync(context.Background())
	deadline := time.Now().Add(time.Second)
	for s.sync.pullActive.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.sync.pullActive.Load() {
		t.Fatal("轮询未结束")
	}
	if !k.running || s.runtime.err != nil || s.runtime.lastConfig != previous || len(s.sync.pullResults) != 0 {
		t.Fatal("未获取到新配置的网络错误不应停用已运行配置")
	}
}
