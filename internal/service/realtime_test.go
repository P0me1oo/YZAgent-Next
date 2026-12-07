package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/gofrs/uuid/v5"
)

type delayedRealtimeSource struct {
	controlplane.LocalControlPlane
	once     sync.Once
	started  chan struct{}
	release  chan struct{}
	snapshot controlplane.Snapshot
}

func (s *delayedRealtimeSource) SupportsPolling() bool { return true }
func (s *delayedRealtimeSource) Poll(ctx context.Context) (controlplane.Snapshot, error) {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
		return s.snapshot, nil
	case <-ctx.Done():
		return controlplane.Snapshot{}, ctx.Err()
	}
}

func TestRelayLandingReconnectAppliesLatestFirewallPolicy(t *testing.T) {
	ctx := t.Context()
	k := &fakeKernel{running: true, protocols: []string{"shadowsocks"}}
	s := newTestService(k)
	fw := &lifecycleFirewall{kernel: k}
	s.SetFirewallController(fw)
	s.sync.pullResults = make(chan pullResult, 1)

	old := landingConfig()
	old.Relay.Firewall = &model.RelayFirewallConfig{
		Version: 1, Status: "ready", ValidUntil: time.Now().Add(time.Minute).Unix(),
		Sources: []string{"8.8.8.8", "2606:4700:4700::1111"},
	}
	s.runtime.lastConfig, s.runtime.lastConfigHash = old, computeConfigHash(old)
	s.runtime.applied.Config = old
	s.runtime.applied.TLSHash = s.currentTLSHash()
	s.sync.controlVersion.Accept(panel.StateVersion{Epoch: "test-control", Sequence: 1})

	latest := landingConfig()
	policy := *old.Relay.Firewall
	policy.Sources = []string{"8.8.4.4", "2606:4700:4700::1111"}
	latest.Relay.Firewall = &policy
	release := make(chan struct{})
	close(release)
	s.cp = &delayedRealtimeSource{
		started: make(chan struct{}), release: release,
		snapshot: controlplane.Snapshot{
			Config: latest, ControlVersion: panel.StateVersion{Epoch: "test-control", Sequence: 2},
		},
	}

	s.handleWSStatus(ctx, controlplane.StatusChange{Connected: true})
	select {
	case result := <-s.sync.pullResults:
		s.applyPullResult(ctx, result)
	case <-time.After(time.Second):
		t.Fatal("重连后未拉取最新配置")
	}
	if s.runtime.applied.Config != latest || len(fw.ports) != 1 {
		t.Fatal("重连后未应用最新来源规则")
	}
	if !k.running || k.startCalls != 0 || k.reloadCalls != 0 || fw.releases != 0 {
		t.Fatal("更新来源规则时重建了监听或撤回了防火墙")
	}
}

func TestLateHTTPResultCannotReplaceNewWebSocketSnapshot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kernel := &fakeKernel{running: true}
	s := newTestService(kernel)
	oldConfig := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	newConfig := &model.NodeSpec{Protocol: "vless", ServerPort: 10002}
	oldUsers := []model.UserSpec{{ID: 1, UUID: uuid.Must(uuid.NewV4()).String()}}
	newUsers := []model.UserSpec{{ID: 2, UUID: uuid.Must(uuid.NewV4()).String()}}
	s.runtime.lastConfig, s.runtime.lastConfigHash = oldConfig, computeConfigHash(oldConfig)
	s.updateUserState(oldUsers)
	s.sync.controlVersion.Accept(panel.StateVersion{Epoch: "test-control", Sequence: 1})
	s.sync.pullResults = make(chan pullResult, 1)
	renewed := true
	s.runtime.certRenewed = func() bool {
		value := renewed
		renewed = false
		return value
	}
	delayed := &delayedRealtimeSource{
		started: make(chan struct{}), release: make(chan struct{}),
		snapshot: controlplane.Snapshot{Config: oldConfig, Users: oldUsers, ControlVersion: panel.StateVersion{Epoch: "test-control", Sequence: 2}},
	}
	s.cp = delayed
	s.pullViaAPIAsync(ctx)
	<-delayed.started
	s.handleWSEvent(ctx, controlplane.Event{
		Type: controlplane.EventSyncSnapshot, Version: panel.StateVersion{Epoch: "test-control", Sequence: 3},
		Config: newConfig, Users: newUsers,
	})
	close(delayed.release)
	select {
	case result := <-s.sync.pullResults:
		s.applyPullResult(ctx, result)
	case <-time.After(time.Second):
		t.Fatal("模拟的慢 HTTP 请求没有结束")
	}
	if s.runtime.lastConfig.ServerPort != 10002 || s.runtime.lastUserHash != computeUserHash(newUsers) {
		t.Fatal("迟到的 HTTP 结果覆盖了最新推送")
	}
	if !renewed {
		t.Fatal("迟到控制快照消费了本地续期通知")
	}
	s.applyCertificateRenewal(ctx)
	if renewed || s.runtime.lastConfig.ServerPort != 10002 {
		t.Fatal("本地续期未沿用最新控制配置")
	}
}

func TestVersionedSnapshotCanClearAllUsers(t *testing.T) {
	kernel := &fakeKernel{running: true}
	s := newTestService(kernel)
	cfg := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.runtime.lastConfig, s.runtime.lastConfigHash = cfg, computeConfigHash(cfg)
	s.updateUserState([]model.UserSpec{{ID: 1, UUID: uuid.Must(uuid.NewV4()).String()}})
	s.handleWSEvent(context.Background(), controlplane.Event{
		Type: controlplane.EventSyncSnapshot, Version: panel.StateVersion{Epoch: "test-control", Sequence: 1},
		Config: cfg, Users: []model.UserSpec{},
	})
	if len(s.runtime.lastUsers) != 0 || kernel.updateCalls != 1 {
		t.Fatal("空用户快照没有应用")
	}
}

func TestFullUserSnapshotHashIncludesConnectionLimits(t *testing.T) {
	users := []model.UserSpec{{ID: 1, UUID: uuid.Must(uuid.NewV4()).String(), ConnLimit: 10, ConnRateLimit: 20}}
	before := computeUserHash(users)
	users[0].ConnLimit++
	if before == computeUserHash(users) {
		t.Fatal("并发连接上限没有参与用户快照比较")
	}
	before = computeUserHash(users)
	users[0].ConnRateLimit++
	if before == computeUserHash(users) {
		t.Fatal("新建连接上限没有参与用户快照比较")
	}
}

func TestRelayPermissionOnlySnapshotIsAppliedAndOldSnapshotCannotRestoreAccess(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	cfg := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	user := model.UserSpec{ID: 1, UUID: uuid.Must(uuid.NewV4()).String(), RelayRoutes: []int{11, 12}}
	s.runtime.lastConfig, s.runtime.lastConfigHash = cfg, computeConfigHash(cfg)
	s.updateUserState([]model.UserSpec{user})
	oldHash := computeUserHash([]model.UserSpec{user})
	user.RelayRoutes = []int{11}
	if oldHash == computeUserHash([]model.UserSpec{user}) {
		t.Fatal("权限变化没有改变用户摘要")
	}
	apply := func(sequence uint64, current model.UserSpec) {
		s.handleWSEvent(context.Background(), controlplane.Event{
			Type: controlplane.EventSyncSnapshot, Version: panel.StateVersion{Epoch: "relay-permission", Sequence: sequence},
			Config: cfg, Users: []model.UserSpec{current},
		})
	}
	apply(2, user)
	if k.updateCalls != 1 {
		t.Fatal("只变化线路权限时没有调用内核更新")
	}
	apply(2, user)
	user.RelayRoutes = []int{11, 12}
	apply(1, user)
	if k.updateCalls != 1 || s.runtime.lastUsers[0].AllowsRelayRoute(12) {
		t.Fatal("重复或旧快照恢复了已撤销权限")
	}
}

func TestDiscardedSnapshotReconcilesThroughCurrentProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/realtime/sync" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":{"control":{"epoch":"test","sequence":3,"node_id":1,"config":{"protocol":"vless","server_port":10003},"users":[{"id":3,"uuid":"user-3"}]}}}`)
	}))
	defer server.Close()
	cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil)
	s := newTestService(&fakeKernel{running: true})
	s.cp = cp
	s.sync.pullResults = make(chan pullResult, 1)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.runtime.lastConfigHash = computeConfigHash(s.runtime.lastConfig)
	event := controlplane.Event{Type: controlplane.EventSyncSnapshot, Version: panel.StateVersion{Epoch: "test", Sequence: 2}, Config: &model.NodeSpec{Protocol: "vless", ServerPort: 10002}, Users: []model.UserSpec{{ID: 2, UUID: "user-2"}}}
	generation := s.sync.controlGeneration
	s.handleWSEvent(t.Context(), event)
	s.applyPullResult(t.Context(), pullResult{fromPoll: true, generation: generation})
	select {
	case result := <-s.sync.pullResults:
		s.applyPullResult(t.Context(), result)
	case <-time.After(time.Second):
		t.Fatal("丢弃旧请求后未重新对账")
	}
	if s.runtime.lastConfig.ServerPort != 10003 || len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].ID != 3 {
		t.Fatal("未应用最新完整快照")
	}
}

func TestExpiredSnapshotMailboxTriggersSingleNodeResync(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		fmt.Fprint(w, `{"data":{"control":{"epoch":"test","sequence":5,"node_id":1,"config":{"protocol":"vless","server_port":10005},"users":[{"id":5,"uuid":"user-5"}]}}}`)
	}))
	defer server.Close()

	cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil)
	s := newTestService(&fakeKernel{running: true})
	s.cp = cp
	s.sync.pullResults = make(chan pullResult, 1)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.runtime.lastConfigHash = computeConfigHash(s.runtime.lastConfig)
	s.sync.mailbox = controlplane.NewNodeMailbox()
	s.sync.mailbox.MarkReady()
	s.sync.mailbox.Apply(controlplane.TranslateWSEvent(panel.WSEvent{
		Type:   panel.WSEventSyncSnapshotResync,
		NodeID: 1,
	}))

	s.drainMachineMailbox(t.Context())
	select {
	case result := <-s.sync.pullResults:
		s.applyPullResult(t.Context(), result)
	case <-time.After(time.Second):
		t.Fatal("分片过期未触发单节点重新对账")
	}
	if polls.Load() != 1 || s.runtime.lastConfig.ServerPort != 10005 || len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].ID != 5 {
		t.Fatalf("单节点重同步结果异常: polls=%d port=%d users=%+v", polls.Load(), s.runtime.lastConfig.ServerPort, s.runtime.lastUsers)
	}
}

func TestWSConnectedSkipsSecondHTTPSyncWhenInitialOrWSSnapshotAlreadyFresh(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		fmt.Fprint(w, `{"data":{"control":{"epoch":"test","sequence":1,"node_id":1,"config":{"protocol":"vless","server_port":10001},"users":[]}}}`)
	}))
	defer server.Close()

	cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil)
	s := newTestService(&fakeKernel{running: true})
	s.cp = cp
	s.sync.pullResults = make(chan pullResult, 1)
	s.sync.initialSyncFresh = true
	s.sync.initialSyncedAt = time.Now()
	s.handleWSStatus(t.Context(), controlplane.StatusChange{Connected: true})
	if !s.sync.wsSynchronized || polls.Load() != 0 {
		t.Fatalf("初始同步刚完成时 WS Connected 不应重复触发 HTTP sync: sync=%v polls=%d", s.sync.wsSynchronized, polls.Load())
	}
}

func TestCertDomainChangeReconfiguresCertificateBeforeCoreReload(t *testing.T) {
	s := newTestService(&fakeKernel{})
	s.cfg.Cert = config.CertConfig{CertMode: "self", Domain: "a.example.test", CertDir: t.TempDir()}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1}}
	for _, domain := range []string{"a.example.test", "b.example.test"} {
		node := &model.NodeSpec{
			Protocol:   "vless",
			ServerPort: 10001,
			CertConfig: &config.CertConfig{CertMode: "self", Domain: domain},
		}
		if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) {
			t.Fatal(s.runtime.err)
		}
		material := s.tlsCert()
		pair, err := tls.X509KeyPair(material.CertPEM, material.KeyPEM)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := leaf.VerifyHostname(domain); err != nil {
			t.Fatal("改域名后仍使用旧证书", err)
		}
	}
}

func TestAPIBackoffGrowsAndResetsIndependently(t *testing.T) {
	var pull, push apiBackoff
	for _, base := range []int{1, 2, 4, 8, 8} {
		pull.onFailure()
		count := 0
		for pull.shouldSkip() {
			count++
		}
		if count < base || count > base+base/4 {
			t.Fatalf("退避=%d，预期 %d 至 %d", count, base, base+base/4)
		}
		if push.shouldSkip() {
			t.Fatal("拉取退避影响上报")
		}
	}
	pull.onSuccess()
	pull.onFailure()
	if !pull.shouldSkip() || pull.shouldSkip() {
		t.Fatal("成功后未复位")
	}
}
