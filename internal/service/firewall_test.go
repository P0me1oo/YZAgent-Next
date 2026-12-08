package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

type lifecycleFirewall struct {
	kernel           *fakeKernel
	ports            []int
	releases         int
	err              error
	releaseErr       error
	runningAtApply   []bool
	runningAtPrepare []bool
}

func TestRelayFirewallFailureKeepsRuntimeAndIgnoresLegacyPolicy(t *testing.T) {
	k := &fakeKernel{protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k, err: errors.New("模拟端口放行失败")}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = landingConfig()
	s.runtime.lastConfig.Relay.EntryNodeID = 1
	if !s.applyChanges(context.Background(), true, false) || !k.running || fw.releases != 0 || s.firewall.notice.Load() == nil {
		t.Fatal("放行失败不应停止中转或删除已有规则")
	}
	config := landingConfig()
	config.Relay.EntryNodeID = 1
	config.Relay.Firewall = &model.RelayFirewallConfig{Status: "ready", Sources: []string{"192.0.2.1"}}
	fw.err = nil
	if !s.applyConfigUpdate(context.Background(), config, computeConfigHash(config)) || k.reloadCalls != 0 || s.firewall.notice.Load() != nil {
		t.Fatal("旧版来源策略不应重建监听，放行成功后应清除重试状态")
	}
	fw.err = errors.New("模拟系统规则写入失败")
	config.Relay.Firewall.Sources = []string{"192.0.2.2"}
	if !s.applyFirewall(context.Background(), config, nil) || !k.running || fw.releases != 0 {
		t.Fatal("落地新规则写入失败不能回收旧规则")
	}
}

func TestRelayFirewallReportsLaterConflictAndRecoveryWithoutConfigChange(t *testing.T) {
	k := &fakeKernel{protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = landingConfig()
	s.runtime.lastConfig.Relay.EntryNodeID = 1
	if !s.applyChanges(context.Background(), true, false) || s.firewall.notice.Load() != nil {
		t.Fatal("初始来源规则未成功应用")
	}
	fw.err = errors.New("模拟端口规则写入失败")
	s.trackAndEnforce(context.Background())
	if s.firewall.notice.Load() == nil || !k.running || fw.releases != 0 {
		t.Fatal("运行后新增冲突必须回报告警并保留监听")
	}
	checks := len(fw.ports)
	s.trackAndEnforce(context.Background())
	if len(fw.ports) != checks {
		t.Fatal("每次流量采样不应重复检查防火墙")
	}
	fw.err = nil
	s.firewall.lastRetry = time.Now().Add(-31 * time.Second)
	s.trackAndEnforce(context.Background())
	if s.firewall.notice.Load() != nil || k.reloadCalls != 0 {
		t.Fatal("冲突消除后应清除提示且不重载监听")
	}
}

func (f *lifecycleFirewall) LastError() error {
	return f.err
}

func (f *lifecycleFirewall) Apply(_ context.Context, _ string, node *model.NodeSpec, _ string) error {
	if !f.kernel.IsRunning() {
		return errors.New("不能在内核启动前开放端口")
	}
	if node.SourcePolicy.Enabled() && !node.SourcePolicyReady {
		return errors.New("来源集合未准备完成")
	}
	f.ports = append(f.ports, node.ServerPort)
	f.runningAtApply = append(f.runningAtApply, f.kernel.IsRunning())
	return f.err
}

func (f *lifecycleFirewall) Prepare(_ context.Context, _ string, node *model.NodeSpec, _ string) error {
	f.runningAtPrepare = append(f.runningAtPrepare, f.kernel.IsRunning())
	if f.kernel.IsRunning() || !node.SourcePolicyReady {
		return errors.New("来源过滤必须在监听前完成准备")
	}
	return f.err
}

func (f *lifecycleFirewall) Release(ctx context.Context, _ string) error {
	if f.releaseErr != nil {
		return f.releaseErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.kernel.IsRunning() {
		return errors.New("不能在内核停止前回收规则")
	}
	f.releases++
	return nil
}

func TestFirewallTracksStartupReloadFailureAndRecovery(t *testing.T) {
	ctx := context.Background()
	k := &fakeKernel{}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 18443}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "firewall-test-user"}}
	if !s.applyChanges(ctx, true, false) || len(fw.ports) != 1 {
		t.Fatal("成功启动后未申请端口")
	}
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 19443}
	if !s.applyChanges(ctx, true, false) || fw.ports[len(fw.ports)-1] != 19443 {
		t.Fatal("重载后未同步新端口")
	}
	k.reloadErr = errors.New("监听失败")
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 20443}
	if s.applyChanges(ctx, true, false) || k.running || fw.releases != 1 {
		t.Fatal("重载失败后未停止监听并回收规则")
	}
	k.reloadErr = nil
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 21443}
	if !s.applyChanges(ctx, true, false) || !k.running {
		t.Fatal("修正配置后无法恢复")
	}
	s.stopKernel()
	s.stopKernel()
	if fw.releases != 3 {
		t.Fatal("停止流程遗漏防火墙清理")
	}
}

func TestFirewallFailureCannotReportRunning(t *testing.T) {
	k := &fakeKernel{}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k, err: errors.New("规则无法写入")}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 18443}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "firewall-test-user"}}
	var status RuntimeStatus
	s.SetStatusHandler(func(value RuntimeStatus) { status = value })
	if s.applyChanges(context.Background(), true, false) {
		t.Fatal("规则失败不能视为启动成功")
	}
	if k.running || status != RuntimeFailed || s.runtime.applied.Config != nil || fw.releases != 1 {
		t.Fatal("防火墙失败后仍保留运行状态或没有回收部分规则")
	}
}

func TestSourceFirewallMustSucceedBeforeFirstListenAndRecovers(t *testing.T) {
	for _, missing := range []bool{false, true} {
		k := &fakeKernel{}
		s := newTestService(k)
		fw := &lifecycleFirewall{kernel: k, err: errors.New("无防火墙权限")}
		if !missing {
			s.SetFirewallController(fw)
		}
		s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 18443,
			SourcePolicy: &sourcepolicy.Policy{Mode: "whitelist", AllowIPs: []string{"198.51.100.7"}}}
		s.runtime.lastUsers = []model.UserSpec{{ID: 1}}
		if s.startKernel(context.Background(), s.runtime.lastConfig, s.runtime.lastUsers) || k.startCalls != 0 || k.running || s.runtime.err == nil {
			t.Fatal("防火墙失败时出现了监听或未报告失败")
		}
		fw.err = nil
		s.SetFirewallController(fw)
		s.retrySourceFirewall(context.Background())
		if k.startCalls != 0 {
			t.Fatal("没有遵守失败重试间隔")
		}
		s.firewall.lastRetry = time.Now().Add(-31 * time.Second)
		s.retrySourceFirewall(context.Background())
		if k.startCalls != 1 || !k.running || s.runtime.err != nil {
			t.Fatal("防火墙恢复后未重新核验并启动")
		}
		for _, running := range fw.runningAtApply {
			if !running {
				t.Fatal("端口接管发生在监听成功之前")
			}
		}
		if len(fw.runningAtPrepare) == 0 {
			t.Fatal("启动前没有准备来源过滤")
		}
		for _, running := range fw.runningAtPrepare {
			if running {
				t.Fatal("来源过滤准备晚于首次监听")
			}
		}
	}
}

func TestSourceFirewallRuntimeFailureStopsLandingAndDoesNotBypassOtherErrors(t *testing.T) {
	k := &fakeKernel{protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = landingConfig()
	s.runtime.lastConfig.Relay.EntryNodeID = 1
	s.runtime.lastConfig.SourcePolicy = &sourcepolicy.Policy{Mode: "blacklist", BlockIPs: []string{"198.51.100.7"}}
	if !s.startKernel(context.Background(), s.runtime.lastConfig, nil) {
		t.Fatal("初始启动失败")
	}
	fw.err = errors.New("规则损坏且无权限恢复")
	s.firewall.lastRetry = time.Now().Add(-6 * time.Second)
	s.trackAndEnforce(context.Background())
	if k.running || s.runtime.err == nil || s.firewall.failureHash == "" {
		t.Fatal("来源限制失败时错误地沿用了落地保留监听逻辑")
	}
	fw.err = nil
	s.firewall.lastRetry = time.Now().Add(-31 * time.Second)
	s.retrySourceFirewall(context.Background())
	if !k.running || k.startCalls != 2 {
		t.Fatal("落地防火墙恢复后未恢复节点")
	}
	fw.err = errors.New("再次失败")
	s.applyFirewall(context.Background(), s.runtime.lastConfig, nil)
	fw.err = nil
	k.startErr = errors.New("独立的内核配置错误")
	s.firewall.lastRetry = time.Now().Add(-31 * time.Second)
	s.retrySourceFirewall(context.Background())
	starts := k.startCalls
	s.firewall.lastRetry = time.Now().Add(-31 * time.Second)
	s.retrySourceFirewall(context.Background())
	if k.startCalls != starts || k.running {
		t.Fatal("防火墙重试绕过了其他内核错误")
	}
}

func TestPoolLandingFirewallFailureDoesNotRestartOrRelease(t *testing.T) {
	k := &fakeKernel{protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	s.runtime.lastConfig = landingConfig()
	s.runtime.lastConfig.Relay.EntryNodeID = 0
	s.runtime.lastConfig.Relay.Firewall = &model.RelayFirewallConfig{Version: 1, Status: "ready", Sources: []string{"192.0.2.1"}, ValidUntil: time.Now().Add(time.Minute).Unix()}
	if !s.applyChanges(context.Background(), true, false) || !k.running {
		t.Fatal("start failed")
	}
	config := *s.runtime.lastConfig
	relay := *config.Relay
	relay.Firewall = &model.RelayFirewallConfig{Version: 1, Status: "pending"}
	config.Relay = &relay
	fw.err = errors.New("cannot verify full pool")
	if !s.applyConfigUpdate(context.Background(), &config, computeConfigHash(&config)) {
		t.Fatal("update rejected")
	}
	if !k.running || fw.releases != 0 || k.reloadCalls != 0 || s.firewall.notice.Load() == nil {
		t.Fatal("failed policy changed runtime")
	}
	fw.err = nil
	if !s.applyFirewall(context.Background(), &config, nil) || s.firewall.notice.Load() != nil {
		t.Fatal("recovery not reported")
	}
}

func TestSourceFirewallSkipsFiveSecondReapplyWhenConfigUnchanged(t *testing.T) {
	k := &fakeKernel{}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	cfg := &model.NodeSpec{
		Protocol:   "vless",
		ServerPort: 18443,
		SourcePolicy: &sourcepolicy.Policy{
			Mode:     "whitelist",
			AllowIPs: []string{"198.51.100.7"},
		},
	}
	s.runtime.lastConfig = cfg
	s.runtime.lastConfigHash = computeConfigHash(cfg)
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "u-1"}}
	if !s.startKernel(context.Background(), s.runtime.lastConfig, s.runtime.lastUsers) {
		t.Fatal("初始启动失败")
	}
	initialApplies := len(fw.ports)
	for _, elapsed := range []time.Duration{6 * time.Second, 15 * time.Second, 35 * time.Second} {
		s.firewall.lastRetry = time.Now().Add(-elapsed)
		s.trackAndEnforce(context.Background())
		if len(fw.ports) != initialApplies {
			t.Fatalf("期望配置未变化且防火墙正常时不应在采样周期重复执行 applyFirewall（elapsed=%s, got=%d, want=%d）", elapsed, len(fw.ports), initialApplies)
		}
	}
}

func TestRelayFirewallPendingDeduplicatesWarningsAndAvoidsRepeatedPhrase(t *testing.T) {
	scope := t.Name()
	nlog.ConfigureLogPolicies([]string{scope})
	nlog.RegisterLogScope(scope, scope, "", nil)
	nlog.SetGlobalScope(scope)
	nlog.ApplyLogPolicy(scope, false)
	nlog.Init(io.Discard, slog.LevelInfo, false)
	t.Cleanup(func() {
		nlog.ConfigureLogPolicies(nil)
		nlog.SetGlobalScope("")
		nlog.Init(os.Stdout, slog.LevelInfo, false)
	})
	var warnings []string
	stop := nlog.Subscribe(scope, func(event nlog.Event) {
		if event.Level == "warn" {
			warnings = append(warnings, event.Message)
		}
	})
	t.Cleanup(stop)

	k := &fakeKernel{running: true, protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k, err: errors.New("面板尚未从前置的近期认证连接识别到公网 IP，保留原规则")}
	s.SetFirewallController(fw)
	cfg := landingConfig()
	cfg.Relay.Firewall = &model.RelayFirewallConfig{Version: 1, Status: "pending"}

	s.applyFirewall(context.Background(), cfg, nil)
	s.applyFirewall(context.Background(), cfg, nil)
	if len(warnings) != 1 {
		t.Fatalf("相同待定原因重复刷警告日志：count=%d logs=%v", len(warnings), warnings)
	}
	if strings.Count(warnings[0], "保留原") != 1 {
		t.Fatalf("警告文案重复拼接保留原规则：%s", warnings[0])
	}

	fw.err = errors.New("nft 执行失败")
	s.applyFirewall(context.Background(), cfg, nil)
	if len(warnings) != 2 || !strings.Contains(warnings[1], "保留原规则并重试") {
		t.Fatalf("不同失败原因应立即记录新警告：%v", warnings)
	}

	fw.err = nil
	s.applyFirewall(context.Background(), cfg, nil)
	fw.err = errors.New("nft 执行失败")
	s.applyFirewall(context.Background(), cfg, nil)
	if len(warnings) != 3 {
		t.Fatalf("恢复后再次失败应重新记录警告：%v", warnings)
	}
}
