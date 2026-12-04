package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestDiscardedSnapshotReconcilesThroughCurrentProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/realtime/sync" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":{"control":{"epoch":"test","sequence":3,"node_id":1,"config":{"protocol":"vless","server_port":10003},"users":[{"id":3,"uuid":"user-3"}]}}}`)
	}))
	defer server.Close()
	cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil, nil)
	s := newTestService(&fakeKernel{running: true})
	s.source = cp
	s.pullResults = make(chan pullResult, 1)
	s.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.lastConfigHash = computeConfigHash(s.lastConfig)
	event := controlplane.Event{Type: controlplane.EventSyncSnapshot, Version: panel.StateVersion{Epoch: "test", Sequence: 2}, Config: &model.NodeSpec{Protocol: "vless", ServerPort: 10002}, Users: []model.UserSpec{{ID: 2, UUID: "user-2"}}}
	generation := s.controlGeneration
	s.handleWSEvent(t.Context(), event)
	s.applyPullResult(t.Context(), pullResult{fromPoll: true, generation: generation})
	select {
	case result := <-s.pullResults:
		s.applyPullResult(t.Context(), result)
	case <-time.After(time.Second):
		t.Fatal("丢弃旧请求后未重新对账")
	}
	if s.lastConfig.ServerPort != 10003 || len(s.lastUsers) != 1 || s.lastUsers[0].ID != 3 {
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

	cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil, nil)
	s := newTestService(&fakeKernel{running: true})
	s.source = cp
	s.pullResults = make(chan pullResult, 1)
	s.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	s.lastConfigHash = computeConfigHash(s.lastConfig)
	s.machineMailbox = controlplane.NewNodeMailbox()
	s.machineMailbox.MarkReady()
	s.machineMailbox.Apply(controlplane.TranslateWSEvent(panel.WSEvent{
		Type:   panel.WSEventSyncSnapshotResync,
		NodeID: 1,
	}))

	s.drainMachineMailbox(t.Context())
	select {
	case result := <-s.pullResults:
		s.applyPullResult(t.Context(), result)
	case <-time.After(time.Second):
		t.Fatal("分片过期未触发单节点重新对账")
	}
	if polls.Load() != 1 || s.lastConfig.ServerPort != 10005 || len(s.lastUsers) != 1 || s.lastUsers[0].ID != 5 {
		t.Fatalf("单节点重同步结果异常: polls=%d port=%d users=%+v", polls.Load(), s.lastConfig.ServerPort, s.lastUsers)
	}
}

func TestLegacyDomainChangeReconfiguresCertificateBeforeCoreReload(t *testing.T) {
	s := newTestService(&fakeKernel{})
	s.cfg.Cert = config.CertConfig{CertMode: "self", Domain: "a.example.test", CertDir: t.TempDir()}
	s.lastUsers = []model.UserSpec{{ID: 1}}
	for _, domain := range []string{"a.example.test", "b.example.test"} {
		node := &model.NodeSpec{Protocol: "vless", ServerPort: 10001, Domain: domain}
		if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) {
			t.Fatal(s.runtimeError)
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
			t.Fatal("旧字段改域名仍使用旧证书", err)
		}
	}
}

type waitingPush struct{}

func (*waitingPush) Run(ctx context.Context)           { <-ctx.Done() }
func (*waitingPush) IsConnected() bool                 { return true }
func (*waitingPush) SendDeviceReport(map[int][]string) {}

type waitingConfigPlane struct {
	controlplane.ControlPlane
	polls atomic.Int32
}

func (*waitingConfigPlane) Initial(context.Context, chan<- controlplane.Event, chan<- controlplane.StatusChange) (controlplane.Bootstrap, error) {
	return controlplane.Bootstrap{Push: &waitingPush{}}, nil
}
func (p *waitingConfigPlane) Poll(context.Context) (controlplane.Snapshot, error) {
	p.polls.Add(1)
	return controlplane.Snapshot{}, errors.New("初始化对账暂不可用")
}
func (*waitingConfigPlane) SupportsPolling() bool       { return true }
func (*waitingConfigPlane) SupportsDiscovery() bool     { return false }
func (*waitingConfigPlane) SupportsReporting() bool     { return false }
func (*waitingConfigPlane) SupportsDeviceReports() bool { return false }

func TestIncompleteSnapshotStaysStartingAndFullSnapshotRecovers(t *testing.T) {
	s := newTestService(&fakeKernel{})
	s.cfg.Node = config.NodeConfig{TrackInterval: 60}
	s.cfg.WS.DiscoveryInterval = 60
	plane := &waitingConfigPlane{}
	s.source, s.sink = plane, plane
	s.wsEvents, s.wsStatusCh, s.pullResults = make(chan controlplane.Event, 8), make(chan controlplane.StatusChange, 2), make(chan pullResult, 1)
	statuses := make(chan RuntimeStatus, 8)
	s.SetStatusHandler(func(status RuntimeStatus) { statuses <- status })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	if <-statuses != RuntimeStarting {
		t.Fatal("初始状态错误")
	}
	users := []model.UserSpec{{ID: 1, UUID: "test-user"}}
	s.wsEvents <- controlplane.Event{Type: controlplane.EventSyncSnapshot, Users: users}
	select {
	case status := <-statuses:
		t.Fatalf("配置未到就提前报告 %s", status)
	default:
	}
	s.wsEvents <- controlplane.Event{Type: controlplane.EventSyncSnapshot, Users: users, Config: &model.NodeSpec{Protocol: "vless", ServerPort: 10001}}
	select {
	case status := <-statuses:
		if status != RuntimeRunning {
			t.Fatalf("有效配置后状态=%s", status)
		}
	case <-time.After(time.Second):
		t.Fatal("未从暂存用户恢复")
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
