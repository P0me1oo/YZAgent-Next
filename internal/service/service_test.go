package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/tracker"
	"golang.org/x/time/rate"
)

type fakeKernel struct {
	running   bool
	protocols []string

	startErr  error
	reloadErr error
	updateErr error

	startCalls  int
	reloadCalls int
	updateCalls int
	startUsers  []model.UserSpec
	onReload    func(kernel.TLSCert)

	onUpdateUsers func([]model.UserSpec)

	speedLimitFunc  func(string) *rate.Limiter
	deviceLimitFunc func(string) (int, bool)
	connLimiter     model.ConnLimiter
}

type certRenewalPollSource struct {
	controlplane.LocalControlPlane
	pollErr error
}

func (p *certRenewalPollSource) SupportsPolling() bool { return true }
func (p *certRenewalPollSource) Poll(context.Context) (controlplane.Snapshot, error) {
	return controlplane.Snapshot{}, p.pollErr
}

func (f *fakeKernel) Name() string { return "fake" }
func (f *fakeKernel) Protocols() []string {
	if f.protocols != nil {
		return f.protocols
	}
	return []string{"vless"}
}

func (f *fakeKernel) Start(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) error {
	_, _, _ = nodeConfig, users, tls
	f.startCalls++
	if f.startErr != nil {
		return f.startErr
	}
	f.startUsers = append([]model.UserSpec(nil), users...)
	f.running = true
	return nil
}
func (f *fakeKernel) Stop()           { f.running = false }
func (f *fakeKernel) StopNow()        { f.running = false }
func (f *fakeKernel) IsRunning() bool { return f.running }
func (f *fakeKernel) Reload(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) error {
	_, _, _ = nodeConfig, users, tls
	f.reloadCalls++
	if f.onReload != nil {
		f.onReload(tls)
	}
	return f.reloadErr
}

func (f *fakeKernel) UpdateUsers(users []model.UserSpec) (int, int, error) {
	f.updateCalls++
	if f.onUpdateUsers != nil {
		f.onUpdateUsers(users)
	}
	if f.updateErr != nil {
		return 0, 0, f.updateErr
	}
	return len(users), 0, nil
}
func (f *fakeKernel) GetUserTraffic(ctx context.Context) (map[int][2]int64, map[int]map[string]bool, int, error) {
	_ = ctx
	return nil, nil, 0, nil
}

func (f *fakeKernel) SetSpeedLimitFunc(fn func(uuid string) *rate.Limiter) { f.speedLimitFunc = fn }
func (f *fakeKernel) SetDeviceLimitFunc(fn func(uuid string) (int, bool))  { f.deviceLimitFunc = fn }
func (f *fakeKernel) SetConnLimiter(l model.ConnLimiter)                   { f.connLimiter = l }
func (f *fakeKernel) NeedsStableSpeedLimiter() bool                        { return false }
func (f *fakeKernel) RefreshSpeedLimits()                                  {}
func (f *fakeKernel) SetDeviceGate(*devicegate.Manager)                    {}
func (f *fakeKernel) SetBlockLog(*accesslog.Recorder)                      {}
func (f *fakeKernel) GetIPConnectionSnapshot(context.Context) (map[int]map[string]int, error) {
	return nil, nil
}
func (f *fakeKernel) ReadUserUsage(ctx context.Context, ids []int) kernel.UsageSample {
	traffic, _, count, _ := f.GetUserTraffic(ctx)
	sample := kernel.NewUsageSample(ids)
	sample.Traffic.Users = traffic
	sample.Connections = count
	return sample
}
func (f *fakeKernel) RetireTraffic(model.TrafficCounters) model.TrafficCounters {
	return model.TrafficCounters{}
}

var _ kernel.ProxyKernel = (*fakeKernel)(nil)

func newTestService(k *fakeKernel) *Service {
	sharedLimiter := limiter.New()
	s := &Service{
		cfg: &config.Config{Kernel: config.KernelConfig{Type: "xray"}},
		runtime: kernelRuntime{
			kernel: k,
			cert:   cert.NewManager(config.CertConfig{}),
		},
		report: trafficReporter{
			tracker: tracker.New(),
		},
		policy: policyEnforcer{
			limiter:      sharedLimiter,
			speedTracker: limiter.NewSpeedTracker(sharedLimiter),
		},
	}
	k.SetSpeedLimitFunc(s.policy.speedTracker.GetLimiter)
	k.SetDeviceLimitFunc(s.policy.limiter.GetDeviceLimitByUUID)
	return s
}

func TestPollingDoesNotConsumeLocalCertificateRenewal(t *testing.T) {
	for _, test := range []struct {
		name      string
		pollErr   error
		wantEvent bool
	}{
		{name: "poll failure", pollErr: errors.New("panel unavailable")},
		{name: "poll success", wantEvent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestService(&fakeKernel{})
			s.cp = &certRenewalPollSource{pollErr: test.pollErr}
			s.sync.pullResults = make(chan pullResult, 1)
			calls := 0
			s.runtime.certRenewed = func() bool {
				calls++
				return true
			}

			s.pullViaAPIAsync(context.Background())
			deadline := time.Now().Add(time.Second)
			for s.sync.pullActive.Load() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if s.sync.pullActive.Load() {
				t.Fatal("REST 轮询未结束")
			}
			if calls != 0 {
				t.Fatalf("HTTP 轮询不应消费本地证书事件，实际 %d 次", calls)
			}
			select {
			case <-s.sync.pullResults:
				if !test.wantEvent {
					t.Fatal("失败轮询不应产生控制快照")
				}
			default:
				if test.wantEvent {
					t.Fatal("成功轮询未返回证书续期结果")
				}
			}
		})
	}
}

func TestApplyConfigUpdateStopsWithoutRestoringOldKernel(t *testing.T) {
	k := &fakeKernel{
		running:   true,
		reloadErr: errors.New("reload failed"),
	}
	s := newTestService(k)
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "uuid-1"}}
	oldConfig := &model.NodeSpec{Protocol: "vless", ServerPort: 1001}
	newConfig := &model.NodeSpec{Protocol: "vless", ServerPort: 1002}
	s.runtime.lastConfig = oldConfig
	s.runtime.lastConfigHash = computeConfigHash(oldConfig)

	if s.applyConfigUpdate(context.Background(), newConfig, computeConfigHash(newConfig)) {
		t.Fatal("expected config apply to fail")
	}
	if s.runtime.lastConfig != newConfig {
		t.Fatalf("lastConfig = %#v, want failed config", s.runtime.lastConfig)
	}
	if s.runtime.lastConfigHash != computeConfigHash(newConfig) {
		t.Fatalf("lastConfigHash = %q, want failed config hash", s.runtime.lastConfigHash)
	}
	if k.running {
		t.Fatal("kernel remained running after failed reload")
	}
	if s.runtime.err == nil {
		t.Fatal("runtime failure was not recorded")
	}

	k.reloadErr = nil
	if s.applyConfigUpdate(context.Background(), newConfig, computeConfigHash(newConfig)) {
		t.Fatal("same failed config must remain blocked")
	}
	if k.startCalls != 0 {
		t.Fatalf("same failed config triggered Start %d times", k.startCalls)
	}

	changed := &model.NodeSpec{Protocol: "vless", ServerPort: 1003}
	if !s.applyConfigUpdate(context.Background(), changed, computeConfigHash(changed)) {
		t.Fatal("changed config should be allowed to start")
	}
	if k.startCalls != 1 || !k.running {
		t.Fatalf("changed config did not start kernel: calls=%d running=%v", k.startCalls, k.running)
	}
}

func TestApplyConfigUpdateStopsWhenRemoteCertificateConfigFails(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "uuid-1"}}
	configWithBadCert := &model.NodeSpec{
		Protocol:   "vless",
		ServerPort: 1004,
		CertConfig: &config.CertConfig{CertMode: "unsupported-test-mode"},
	}

	if s.applyConfigUpdate(context.Background(), configWithBadCert, computeConfigHash(configWithBadCert)) {
		t.Fatal("invalid remote certificate configuration must fail")
	}
	if k.running {
		t.Fatal("kernel remained running after remote certificate failure")
	}
	if k.reloadCalls != 0 || k.startCalls != 0 {
		t.Fatalf("kernel was applied after certificate failure: reload=%d start=%d", k.reloadCalls, k.startCalls)
	}
	if s.runtime.err == nil || !strings.Contains(s.runtime.err.Error(), "runtime certificate configuration") {
		t.Fatalf("runtime certificate failure was not recorded: %v", s.runtime.err)
	}
}

func TestWSConfigValidationFailureStopsKernelAndKeepsPendingConfig(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 1001}
	s.runtime.lastConfigHash = computeConfigHash(s.runtime.lastConfig)
	s.updateUserState([]model.UserSpec{{ID: 1, UUID: "uuid-1"}})

	bad := &model.NodeSpec{Protocol: "unsupported", ServerPort: 1002}
	s.handleWSEvent(context.Background(), controlplane.Event{Type: controlplane.EventSyncSnapshot, Users: s.runtime.lastUsers, Config: bad})

	if s.runtime.lastConfig != bad || s.runtime.lastConfigHash != computeConfigHash(bad) {
		t.Fatalf("failed config was not retained: config=%#v hash=%q", s.runtime.lastConfig, s.runtime.lastConfigHash)
	}
	if k.running || s.runtime.err == nil {
		t.Fatalf("validation failure did not stop runtime: running=%v error=%v", k.running, s.runtime.err)
	}
}

func TestTrackAndEnforceDoesNotStartUnexpectedlyStoppedKernel(t *testing.T) {
	k := &fakeKernel{}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless", ServerPort: 1001}
	s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "uuid-1"}}

	s.trackAndEnforce(context.Background())

	if k.running || k.startCalls != 0 {
		t.Fatalf("traffic sampling restarted kernel: running=%v startCalls=%d", k.running, k.startCalls)
	}
}

func TestApplyUserUpdatePreparesLimiterBeforeKernelUpdate(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}
	oldUsers := []model.UserSpec{{ID: 1, UUID: "uuid-old", SpeedLimit: 4}}
	s.updateUserState(oldUsers)

	newUsers := []model.UserSpec{{ID: 2, UUID: "uuid-new", SpeedLimit: 8}}
	k.onUpdateUsers = func(users []model.UserSpec) {
		if len(users) != 1 || users[0].UUID != "uuid-new" {
			t.Fatalf("unexpected users passed to UpdateUsers: %#v", users)
		}
		if got := k.speedLimitFunc("uuid-new"); got == nil {
			t.Fatal("expected new user's limiter to be visible before kernel UpdateUsers")
		}
	}

	s.applyUserUpdate(context.Background(), newUsers, computeUserHash(newUsers))

	if got := k.updateCalls; got != 1 {
		t.Fatalf("UpdateUsers call count = %d, want 1", got)
	}
	if len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].UUID != "uuid-new" {
		t.Fatalf("lastUsers = %#v, want new users", s.runtime.lastUsers)
	}
	if s.policy.speedTracker.GetLimiter("uuid-new") == nil {
		t.Fatal("expected limiter for new user after successful update")
	}
}

func TestApplyUserUpdateStartsStoppedKernelForFirstUsers(t *testing.T) {
	k := &fakeKernel{}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}

	users := []model.UserSpec{{ID: 1, UUID: "uuid-new", SpeedLimit: 8}}
	s.applyUserUpdate(context.Background(), users, computeUserHash(users))

	if got := k.startCalls; got != 1 {
		t.Fatalf("Start call count = %d, want 1", got)
	}
	if got := k.updateCalls; got != 0 {
		t.Fatalf("UpdateUsers call count = %d, want 0 after starting with complete user set", got)
	}
	if len(k.startUsers) != 1 || k.startUsers[0].UUID != "uuid-new" {
		t.Fatalf("started users = %#v, want new user", k.startUsers)
	}
	if !k.running {
		t.Fatal("kernel is not running after first user update")
	}
	if len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].UUID != "uuid-new" {
		t.Fatalf("lastUsers = %#v, want new users", s.runtime.lastUsers)
	}
}

func TestApplyUserUpdateKeepsFailedSnapshotWithoutRetry(t *testing.T) {
	k := &fakeKernel{startErr: errors.New("start failed")}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}
	oldUsers := []model.UserSpec{{ID: 1, UUID: "uuid-old", SpeedLimit: 4}}
	s.updateUserState(oldUsers)
	newUsers := []model.UserSpec{{ID: 2, UUID: "uuid-new", SpeedLimit: 8}}
	if s.applyUserUpdate(context.Background(), newUsers, computeUserHash(newUsers)) {
		t.Fatal("expected initial start to fail")
	}

	if got := k.startCalls; got != 1 {
		t.Fatalf("Start call count = %d, want 1", got)
	}
	if len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].UUID != "uuid-new" {
		t.Fatalf("lastUsers = %#v, want failed users to remain pending", s.runtime.lastUsers)
	}
	if s.runtime.lastUserHash != computeUserHash(newUsers) {
		t.Fatalf("lastUserHash = %q, want failed user hash", s.runtime.lastUserHash)
	}
	if s.policy.speedTracker.GetLimiter("uuid-new") == nil {
		t.Fatal("expected failed user's limiter to remain pending")
	}
	if s.applyUserUpdate(context.Background(), newUsers, computeUserHash(newUsers)) {
		t.Fatal("same failed user snapshot must remain blocked")
	}
	if k.startCalls != 1 {
		t.Fatalf("same failed user snapshot retried Start: calls=%d", k.startCalls)
	}

	k.startErr = nil
	changedUsers := []model.UserSpec{{ID: 3, UUID: "uuid-corrected", SpeedLimit: 8}}
	if !s.applyUserUpdate(context.Background(), changedUsers, computeUserHash(changedUsers)) {
		t.Fatal("changed user snapshot should be allowed to start")
	}
	if k.startCalls != 2 || !k.running {
		t.Fatalf("changed user snapshot did not start kernel: calls=%d running=%v", k.startCalls, k.running)
	}
}

func TestApplyUserUpdateStopsWhenKernelUpdateFails(t *testing.T) {
	k := &fakeKernel{
		running:   true,
		updateErr: errors.New("update failed"),
	}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}
	oldUsers := []model.UserSpec{{ID: 1, UUID: "uuid-old", SpeedLimit: 4}}
	s.updateUserState(oldUsers)
	newUsers := []model.UserSpec{{ID: 2, UUID: "uuid-new", SpeedLimit: 8}}
	if s.applyUserUpdate(context.Background(), newUsers, computeUserHash(newUsers)) {
		t.Fatal("expected user update to fail")
	}

	if got := k.startCalls; got != 0 {
		t.Fatalf("failed user update triggered restart: calls=%d", got)
	}
	if k.running {
		t.Fatal("kernel remained running after failed user update")
	}
	if len(s.runtime.lastUsers) != 1 || s.runtime.lastUsers[0].UUID != "uuid-new" {
		t.Fatalf("lastUsers = %#v, want failed users to remain pending", s.runtime.lastUsers)
	}
	if s.policy.speedTracker.GetLimiter("uuid-new") == nil {
		t.Fatal("expected failed user's limiter to remain pending")
	}
	if s.runtime.err == nil {
		t.Fatal("runtime failure was not recorded")
	}
}

func TestValidateNodeRuntimeRejectsUnsupportedDNSProvider(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"http"}, &model.NodeSpec{
		Protocol: "http",
		CertConfig: &config.CertConfig{
			CertMode:    "dns",
			DNSProvider: "3123123",
			Domain:      "example.com",
		},
	}, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() == "" {
		t.Fatal("expected non-empty error")
	}
	if got := err.Error(); !strings.HasPrefix(got, `unsupported cert_config.dns_provider "3123123" (supported: `) {
		t.Fatalf("unexpected error: %v", got)
	}
}

func TestValidateNodeRuntimeAllowsSelfManagedTLSBeforeFilesExist(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"anytls", "hysteria"}, &model.NodeSpec{
		Protocol: "anytls",
		CertConfig: &config.CertConfig{
			CertMode: "self",
			Domain:   "example.com",
		},
	}, kernel.TLSCert{})
	if err != nil {
		t.Fatalf("expected self-managed TLS config to pass validation, got %v", err)
	}
}

func TestValidateNodeRuntimeAllowsSingboxRealityWithRequiredFields(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"vless"}, &model.NodeSpec{
		Protocol: "vless",
		TLS:      2,
		TLSSettings: map[string]any{
			"private_key": "test-key",
			"server_name": "example.com",
		},
	}, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	if err != nil {
		t.Fatalf("expected sing-box reality validation to pass, got %v", err)
	}
}

func TestValidateNodeRuntimeRejectsRealityWithoutTLSSettings(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"vless"}, &model.NodeSpec{
		Protocol: "vless",
		TLS:      2,
	}, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := err.Error(); got != "reality tls requires tls_settings" {
		t.Fatalf("unexpected error: %v", got)
	}
}

func TestValidateNodeRuntimeRejectsRealityWithoutPrivateKey(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"vless"}, &model.NodeSpec{
		Protocol: "vless",
		TLS:      2,
		TLSSettings: map[string]any{
			"server_name": "example.com",
		},
	}, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := err.Error(); got != "reality tls requires tls_settings.private_key" {
		t.Fatalf("unexpected error: %v", got)
	}
}

func TestValidateNodeRuntimeRejectsRealityWithoutServerNameOrDest(t *testing.T) {
	cfg := &config.Config{Kernel: config.KernelConfig{Type: "singbox"}}
	err := validateNodeRuntime(cfg, []string{"vless"}, &model.NodeSpec{
		Protocol: "vless",
		TLS:      2,
		TLSSettings: map[string]any{
			"private_key": "test-key",
		},
	}, kernel.TLSCert{CertPEM: []byte("CERT"), KeyPEM: []byte("KEY")})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := err.Error(); got != "reality tls requires tls_settings.server_name or tls_settings.dest" {
		t.Fatalf("unexpected error: %v", got)
	}
}

type ipCountingKernel struct {
	*fakeKernel
	ips map[int]map[string]int
	err error
}

func (k *ipCountingKernel) GetIPConnectionSnapshot(context.Context) (map[int]map[string]int, error) {
	return k.ips, k.err
}

func TestIPConnectionSamplingClearsFailuresAndUnsupportedKernels(t *testing.T) {
	k := &ipCountingKernel{fakeKernel: &fakeKernel{}, ips: map[int]map[string]int{7: {"8.8.8.8": 3}}}
	s := &Service{runtime: kernelRuntime{kernel: k}, report: trafficReporter{tracker: tracker.New()}}
	s.trackConnectionCounts(context.Background())
	if s.report.tracker.CurrentIPConnectionCounts()[7]["8.8.8.8"] != 3 {
		t.Fatal("未保存 IP 样本")
	}
	k.err = errors.New("采样失败")
	s.trackConnectionCounts(context.Background())
	if s.report.tracker.CurrentIPConnectionCounts() != nil {
		t.Fatal("失败不能复用旧样本")
	}
	k.err = nil
	k.ips = map[int]map[string]int{}
	s.trackConnectionCounts(context.Background())
	if got := s.report.tracker.CurrentIPConnectionCounts(); got == nil || len(got) != 0 {
		t.Fatal("空快照未保留")
	}
	s.runtime.kernel = &fakeKernel{}
	s.trackConnectionCounts(context.Background())
	if s.report.tracker.CurrentIPConnectionCounts() != nil {
		t.Fatal("不支持采集时必须未知")
	}
}
