package service

import (
	"context"
	"encoding/json"
	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOperationsRelayFirewallDistinguishesExecution(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		configure  func(*Service)
	}{
		{name: "applied", want: "applied"},
		{name: "missing manager", want: "pending", configure: func(s *Service) { s.firewall.controller = nil }},
		{name: "write failed", want: "pending", configure: func(s *Service) { message := "write failed"; s.firewall.notice.Store(&message) }},
		{name: "expired", want: "pending", configure: func(s *Service) { s.runtime.lastConfig.Relay.Firewall.ValidUntil = time.Now().Unix() - 1 }},
		{name: "pending", want: "pending", configure: func(s *Service) { s.runtime.lastConfig.Relay.Firewall.Status = "pending" }},
		{name: "global disabled", want: "disabled", configure: func(s *Service) { s.cfg.Firewall.Enabled = new(false) }},
		{name: "node disabled", want: "disabled", configure: func(s *Service) { s.runtime.lastConfig.AutoFirewall = new(false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core := &fakeKernel{running: true}
			s := newTestService(core)
			s.cfg.Firewall.Enabled = new(true)
			s.runtime.lastConfig = landingConfig()
			s.runtime.lastConfig.Relay.Firewall = &model.RelayFirewallConfig{Version: 1, Status: "ready", ValidUntil: time.Now().Unix() + 120, Sources: []string{"8.8.8.8"}}
			s.firewall.controller = &lifecycleFirewall{kernel: core}
			if tc.configure != nil {
				tc.configure(s)
			}
			s.updateOperations(t.Context())
			result := s.telemetry.operations.snapshot.Load()
			if result.RelayFirewall != tc.want || result.Runtime != "running" {
				t.Fatalf("execution status: %+v", result)
			}
		})
	}
}

func TestOperationsFieldsDoNotRebuildRuntime(t *testing.T) {
	a := &model.NodeSpec{Protocol: "vless", ServerPort: 443}
	b := *a
	b.HealthCheck = &model.HealthCheckConfig{Enabled: true, URL: "https://example.com/", Interval: 60}
	b.CertificateRenew = "request"
	if computeKernelConfigHash(a) != computeKernelConfigHash(&b) {
		t.Fatal("operation changed runtime hash")
	}
	if computeConfigHash(a) == computeConfigHash(&b) {
		t.Fatal("control update omitted operations")
	}
}

func TestOperationsListenerInspectionDoesNotOpenConnection(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err == nil {
			conn.Close()
			accepted <- struct{}{}
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
	})
	s := newTestService(&fakeKernel{running: true})
	s.runtime.lastUsers = []model.UserSpec{{ID: 1}}
	s.runtime.lastConfig = &model.NodeSpec{
		Protocol: "vless", ListenIP: "127.0.0.1",
		ServerPort:  listener.Addr().(*net.TCPAddr).Port,
		HealthCheck: &model.HealthCheckConfig{Enabled: true, Interval: 60},
	}
	s.updateOperations(t.Context())
	deadline := time.After(time.Second)
	for s.telemetry.operations.probe.Load() == nil {
		select {
		case <-deadline:
			t.Fatal("监听检查没有结束")
		case <-time.After(time.Millisecond):
		}
	}
	result := s.telemetry.operations.probe.Load()
	if len(result.Steps) != 1 || result.Steps[0].Name != "listener" || result.Steps[0].Status != "ok" {
		t.Fatalf("监听检查未确认当前进程的监听：%+v", result)
	}
	select {
	case <-accepted:
		t.Fatal("监听检查建立了空连接，会触发入站握手错误")
	case <-time.After(25 * time.Millisecond):
	}
}

func TestOperationsProbePreferencesBelongToCurrentConfiguration(t *testing.T) {
	s := newTestService(&fakeKernel{running: true})
	s.runtime.lastUsers = []model.UserSpec{{ID: 1}}
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", HealthCheck: &model.HealthCheckConfig{Enabled: true}}
	check := func() {
		t.Helper()
		s.runtime.lastConfig.HealthCheck.Request += "next"
		s.updateOperations(t.Context())
		deadline := time.After(time.Second)
		for s.telemetry.operations.probing.Load() {
			select {
			case <-deadline:
				t.Fatal("运行检查未退出")
			case <-time.After(time.Millisecond):
			}
		}
	}
	check()
	previous := s.telemetry.operations.probeAddresses
	check()
	if previous == nil || previous != s.telemetry.operations.probeAddresses {
		t.Fatal("同一配置的重复检查未复用出站地址记录")
	}
	s.runtime.lastConfig.ServerPort++
	check()
	if previous == s.telemetry.operations.probeAddresses {
		t.Fatal("新核心配置沿用了旧出站地址记录")
	}
	previous = s.telemetry.operations.probeAddresses
	s.runtime.lastConfig.HealthCheck.URL = "https://example.com/check"
	check()
	if previous == s.telemetry.operations.probeAddresses {
		t.Fatal("更换目标后仍使用旧地址记录")
	}
	s.runtime.lastConfig.HealthCheck.Enabled = false
	s.updateOperations(t.Context())
	if s.telemetry.operations.probeAddresses != nil {
		t.Fatal("关闭检查后未清除地址记录")
	}
	s.runtime.lastConfig.HealthCheck.Enabled = true
	check()
	s.runtime.kernel.(*fakeKernel).running = false
	s.updateOperations(t.Context())
	if s.telemetry.operations.probeAddresses != nil {
		t.Fatal("核心停止后未清除地址记录")
	}
}
func TestAutoSpeedPersistenceIsPrivateAndKeepsOriginalExpiry(t *testing.T) {
	cfg := &config.Config{}
	cfg.Kernel.ConfigDir = t.TempDir()
	cfg.Panel.URL = "https://panel.example.invalid"
	cfg.Panel.NodeID = 1
	s := NewWithControlPlane(cfg, nil)
	r := &autospeed.Rule{Enabled: true, Mode: "continuous", Direction: "download", Threshold: 10, Target: 2, Duration: 3, Hold: 10}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "example", AutoSpeedLimit: r}}
	s.policy.limiter.UpdateUsers(s.runtime.lastUsers)
	s.policy.speedTracker.UpdateBuckets()
	now := time.Now()
	s.policy.userSpeed.rates = map[int][2]int64{1: {0, 2000000}}
	for i := 0; i <= 3; i++ {
		s.policy.userSpeed.at = now.Add(time.Duration(i) * time.Second)
		s.updateAutoSpeed(now.Add(time.Duration(i) * time.Second))
	}
	path := s.autoSpeedPath()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	data, err := privacy.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[int]autospeed.Penalty
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved[1].Until != now.Add(13*time.Second).Unix() {
		t.Fatal(saved)
	}
	other := NewWithControlPlane(cfg, nil)
	other.runtime.lastUsers = s.runtime.lastUsers
	other.policy.limiter.UpdateUsers(other.runtime.lastUsers)
	other.policy.speedTracker.UpdateBuckets()
	other.updateAutoSpeed(now.Add(8 * time.Second))
	if other.policy.autoSpeed.active[1].Until != saved[1].Until {
		t.Fatal("restart extended penalty")
	}
	other.updateAutoSpeed(now.Add(14 * time.Second))
	if len(other.policy.autoSpeed.active) != 0 {
		t.Fatal("expired penalty retained")
	}
}
func TestRenewalReceiptPersistsRequestIdentity(t *testing.T) {
	s := &Service{report: trafficReporter{pendingStore: &pendingReportStore{path: filepath.Join(t.TempDir(), "pending.json")}}}
	if err := s.saveRenewal(&renewResult{ID: "request-1", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	data, err := privacy.ReadFile(s.renewalPath())
	if err != nil {
		t.Fatal(err)
	}
	var got renewResult
	if json.Unmarshal(data, &got) != nil || got.ID != "request-1" {
		t.Fatal(string(data))
	}
}

func TestStoppedOperationsCannotReuseHealthyProbe(t *testing.T) {
	s := newTestService(&fakeKernel{})
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", HealthCheck: &model.HealthCheckConfig{Enabled: true}}
	s.telemetry.operations.probe.Store(&healthcheck.Result{Status: "ok", ConfigHash: computeKernelConfigHash(s.runtime.lastConfig)})
	s.updateOperations(context.Background())
	snapshot := s.telemetry.operations.snapshot.Load()
	if snapshot.Runtime != "stopped" || snapshot.Health != nil || s.telemetry.operations.probe.Load() != nil {
		t.Fatal("停止的核心仍展示上次健康结果", snapshot)
	}
}

func TestAutoSpeedCorruptPersistenceIsPreserved(t *testing.T) {
	cfg := &config.Config{}
	cfg.Kernel.ConfigDir = t.TempDir()
	cfg.Panel.URL = "https://panel.example.invalid"
	cfg.Panel.NodeID = 1
	s := NewWithControlPlane(cfg, nil)
	path := s.autoSpeedPath()
	if err := os.WriteFile(path, []byte("invalid-json"), 0600); err != nil {
		t.Fatal(err)
	}
	s.updateAutoSpeed(time.Now())
	data, _ := os.ReadFile(path)
	if string(data) != "invalid-json" || s.policy.autoSpeed.error == "" {
		t.Fatal("corrupt file overwritten or hidden")
	}
}

func TestHealthMachineConcurrencyAndCancellation(t *testing.T) {
	for range cap(healthSlots) {
		healthSlots <- struct{}{}
	}
	s := newTestService(&fakeKernel{running: true})
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", HealthCheck: &model.HealthCheckConfig{Enabled: true, Generation: "one"}}
	s.updateOperations(t.Context())
	if s.telemetry.operations.probing.Load() || !s.telemetry.operations.lastProbe.IsZero() {
		t.Fatal("busy machine queued a check")
	}
	for range cap(healthSlots) {
		<-healthSlots
	}
	s.telemetry.operations.probeConfig = "before"
	s.telemetry.operations.probeRuntime = "running"
	ctx, cancel := context.WithCancel(t.Context())
	s.telemetry.operations.probeCancel = cancel
	s.runtime.lastConfig.HealthCheck.Enabled = false
	s.updateOperations(t.Context())
	if ctx.Err() != context.Canceled {
		t.Fatal("disabled check did not cancel old job")
	}
}

func TestHealthErrorsPreserveCauseWithoutCredentials(t *testing.T) {
	scrub := healthErrorScrubber(map[string]map[string]any{"": {"uuid": "diagnostic-private-credential"}}, nil, nil)
	got := scrub("dial tcp: connection refused; invalid uuid diagnostic-private-credential")
	if strings.Contains(got, "diagnostic-private-credential") || !strings.Contains(got, "connection refused") {
		t.Fatal(got)
	}
}

func TestImmediateHealthRequestPreservesRuntimeSessionAndPrioritizesTargetLanding(t *testing.T) {
	if got := parseHealthRequestLanding("req.208"); got != 208 {
		t.Fatalf("解析目标落地编号错误：%d", got)
	}
	if got := parseHealthRequestLanding("req"); got != 0 {
		t.Fatalf("无落地后缀的请求不应返回落地编号：%d", got)
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	children := make([]model.RelayChild, 8)
	for i := range children {
		children[i] = model.RelayChild{NodeID: 201 + i, Tag: "relay-" + string(rune('a'+i))}
	}
	s := newTestService(&fakeKernel{running: true})
	s.runtime.lastUsers = []model.UserSpec{{ID: 1}}
	s.runtime.lastConfig = &model.NodeSpec{
		Protocol:    "vless",
		ListenIP:    "127.0.0.1",
		ServerPort:  listener.Addr().(*net.TCPAddr).Port,
		Relay:       &model.RelayConfig{Mode: "entry", Children: children},
		HealthCheck: &model.HealthCheckConfig{Enabled: true, Generation: "gen-1", URL: "https://127.0.0.1/check", Interval: 300, Request: "req-1"},
	}

	s.updateOperations(t.Context())
	initialRun := s.telemetry.operations.run
	deadline := time.After(2 * time.Second)
	for s.telemetry.operations.probe.Load() == nil || s.telemetry.operations.probing.Load() {
		select {
		case <-deadline:
			t.Fatal("初次健康检查未完成")
		case <-time.After(time.Millisecond):
		}
	}
	s.updateOperations(t.Context())
	if s.telemetry.operations.snapshot.Load().Health == nil {
		t.Fatal("已完成健康结果不应从运行快照中丢失")
	}

	s.runtime.lastConfig.HealthCheck.Request = "req-2.208"
	s.updateOperations(t.Context())
	if s.telemetry.operations.run != initialRun {
		t.Fatalf("手动检查请求不应重置运行会话标识：%s -> %s", initialRun, s.telemetry.operations.run)
	}
	for s.telemetry.operations.probe.Load() == nil || s.telemetry.operations.probing.Load() {
		select {
		case <-deadline:
			t.Fatal("立即检查未完成")
		case <-time.After(time.Millisecond):
		}
	}
}
