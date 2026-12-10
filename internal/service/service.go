package service

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/balancerkernel"
	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/directwg"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/singbox"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/xray"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
	"github.com/P0me1oo/YZ-Agent/internal/tracker"
)

// Service 协调单个逻辑节点的内核生命周期、控制同步、流量结算、限速策略、防火墙与遥测上报。
type Service struct {
	cfg     *config.Config
	cp      controlplane.ControlPlane
	nodeLog *nlog.NodeLog
	status  func(RuntimeStatus)

	runtime   kernelRuntime
	sync      syncController
	report    trafficReporter
	policy    policyEnforcer
	firewall  firewallGuard
	telemetry nodeTelemetry
}

type RuntimeStatus string

const (
	RuntimeStarting RuntimeStatus = "starting"
	RuntimeRunning  RuntimeStatus = "running"
	RuntimeFailed   RuntimeStatus = "failed"
	RuntimeStopped  RuntimeStatus = "stopped"
)

func NewStandalone(cfg *config.Config) *Service {
	return newService(cfg, controlplane.NewLocalControlPlane(cfg))
}

// NewWithControlPlane creates a Service with an externally-provided ControlPlane.
func NewWithControlPlane(cfg *config.Config, cp controlplane.ControlPlane) *Service {
	return newService(cfg, cp)
}

// ProxyMeterWarning is exchanged on the independent management connection,
// including when a node report cannot be delivered.
func (s *Service) ProxyMeterWarning() string {
	return s.report.warning()
}

func (s *Service) SetStatusHandler(handler func(RuntimeStatus)) {
	s.status = handler
}

// SetConfigKernelCheck allows the machine to replace this service if the required core changes.
func (s *Service) SetConfigKernelCheck(check func(*model.NodeSpec) bool) {
	s.runtime.configKernelCheck = check
}

func (s *Service) notifyStatus(status RuntimeStatus) {
	s.runtimeLog(status)
	if s.status != nil {
		s.status(status)
	}
}

func (s *Service) logger() *nlog.NodeLog {
	if s.nodeLog != nil {
		return s.nodeLog
	}
	return nlog.Core()
}

// 即使共享进程无法归属原始 Xray 日志，生命周期仍能按所属节点记录。
func (s *Service) runtimeLog(status RuntimeStatus) {
	if s.nodeLog != nil {
		s.nodeLog.Info("节点运行状态变化", "status", string(status))
	}
}

func newService(cfg *config.Config, cp controlplane.ControlPlane) *Service {
	config.BindPrivacy(cfg)
	cfg.Kernel.LogScope = cfg.LogScope()
	cfg.Kernel.LogNodeID = cfg.Panel.NodeID
	certMgr := cert.NewManager(cfg.Cert)

	blockRecorder := &accesslog.Recorder{NodeID: cfg.Panel.NodeID}
	var k kernel.Runtime
	if cfg.Panel.NodeType == "balancer" {
		k = balancerkernel.New()
	} else {
		var pk kernel.ProxyKernel
		switch cfg.Kernel.Type {
		case "singbox":
			pk = singbox.New(cfg.Kernel)
		case "xray":
			pk = xray.New(cfg.Kernel)
		default:
			nlog.Scoped(cfg.LogScope(), cfg.Panel.NodeID, "agent").Warn("unsupported kernel type, defaulting to Xray", "type", cfg.Kernel.Type)
			pk = xray.New(cfg.Kernel)
		}
		pk = directwg.Wrap(pk)
		pk.SetBlockLog(blockRecorder)
		k = pk
	}
	l := limiter.New()
	st := limiter.NewSpeedTracker(l)

	return &Service{
		cfg:     cfg,
		cp:      cp,
		nodeLog: nlog.Scoped(cfg.LogScope(), cfg.Panel.NodeID, fmt.Sprintf("node:%d", cfg.Panel.NodeID)),
		runtime: kernelRuntime{
			kernel:       k,
			cert:         certMgr,
			localCert:    cfg.Cert,
			timeConsumer: fmt.Sprintf("%s/node/%d", cfg.InstanceID, cfg.Panel.NodeID),
		},
		sync: syncController{
			wsStatusCh:  make(chan controlplane.StatusChange, 4),
			pullResults: make(chan pullResult, 1),
		},
		report: trafficReporter{
			tracker:      tracker.New(),
			reportBoot:   newReportBootID(),
			pendingStore: newPendingReportStore(cfg),
			persistWake:  make(chan struct{}, 1),
		},
		policy: policyEnforcer{
			limiter:      l,
			speedTracker: st,
		},
		telemetry: nodeTelemetry{
			scheduler: scheduling.New(),
			wake:      make(chan struct{}, 1),
			blockLog:  blockRecorder,
		},
	}
}

func (s *Service) Run(ctx context.Context) (runErr error) {
	// 后台任务启动前固定日志对象，等待首个配置时也保留节点归属。
	if s.nodeLog == nil {
		s.nodeLog = nlog.Scoped(s.cfg.LogScope(), s.cfg.Panel.NodeID, "agent")
	}
	if s.telemetry.scheduler != nil {
		probeCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.telemetry.scheduler.Run(probeCtx) }()
		defer func() { cancel(); <-done }()
	}
	if s.cfg.PrivacyError != nil {
		return s.cfg.PrivacyError
	}
	s.notifyStatus(RuntimeStarting)
	defer timesync.Default().SetUsage(s.runtime.timeConsumer, false)
	defer func() {
		if runErr != nil {
			s.notifyStatus(RuntimeFailed)
			return
		}
		s.notifyStatus(RuntimeStopped)
	}()

	// 证书与节点配置一起应用，失败时保留控制通道接收修正。
	defer s.runtime.cert.Stop()
	defer func() {
		s.stopKernelFor(context.Cause(ctx))
		s.stopDeviceGate()
	}()

	// 先恢复上次未确认的流量，再开始新的采集和上报。
	if err := s.restorePendingReports(); err != nil {
		return fmt.Errorf("恢复待报流量: %w", err)
	}

	if err := s.initialSetup(ctx); err != nil {
		return fmt.Errorf("initial setup: %w", err)
	}
	defer s.startBlockLog(ctx)()

	// 状态实时采样与流量批次周期分离，累计流量仍沿用原有落盘和确认。
	trackInterval := time.Duration(s.cfg.Node.TrackInterval) * time.Second
	realtimeActive := s.realtimeEnabled()
	if realtimeActive {
		trackInterval = time.Second
	}
	s.policy.userSpeed.maxGap = trackInterval + min(trackInterval, 5*time.Second)
	trackTicker := time.NewTicker(trackInterval)
	maintenanceTicker := time.NewTicker(time.Second)
	defer maintenanceTicker.Stop()

	pushInterval := time.Duration(math.Max(float64(s.report.pushInterval), 5)) * time.Second
	pullInterval := time.Duration(s.sync.pullInterval) * time.Second
	if realtimeActive {
		pullInterval = 10 * time.Second
	}
	reportTicker := time.NewTicker(pushInterval)
	pullTicker := time.NewTicker(pullInterval)

	defer trackTicker.Stop()
	defer reportTicker.Stop()
	defer pullTicker.Stop()

	if s.runtime.lastConfig != nil && s.runtime.err == nil {
		s.notifyStatus(RuntimeRunning)
	}

	persistCtx, stopPersister := context.WithCancel(context.Background())
	persistDone := make(chan struct{})
	go func() {
		defer close(persistDone)
		s.runPendingPersister(persistCtx)
	}()
	stopBackgroundPersister := sync.OnceFunc(func() {
		stopPersister()
		<-persistDone
	})
	defer stopBackgroundPersister()

	for {
		select {
		case <-ctx.Done():
			stopBackgroundPersister()
			s.stopKernelFor(context.Cause(ctx))
			s.pushReportSync()
			return nil

		case at := <-maintenanceTicker.C:
			s.policy.speedTracker.SampleThrottled(at)
			s.applyCertificateRenewal(ctx)
			if !realtimeActive && s.realtimeEnabled() {
				realtimeActive = true
				s.policy.userSpeed = userSpeedSampler{maxGap: 2 * time.Second}
				trackTicker.Reset(time.Second)
				pullTicker.Reset(10 * time.Second)
			}

		case <-trackTicker.C:
			s.updateOperations(ctx)
			s.refreshSourcePolicyAsync(ctx)
			if s.trackAndEnforce(ctx) && s.shouldPublishRuntimeTick() {
				s.publishRuntimeState(ctx)
			}

		case <-s.telemetry.wake:
			if s.trackAndEnforce(ctx) {
				s.publishRuntimeState(ctx)
			}

		case <-reportTicker.C:
			s.pushReportAsync()

		case <-pullTicker.C:
			if s.wsConnected() && !s.sync.wsResyncPending.Load() && (!s.realtimeEnabled() || s.sync.wsSynchronized) {
				continue
			}
			s.logger().Debug("polling from API (ws not connected)")
			s.pullViaAPIAsync(ctx)

		case result := <-s.sync.pullResults:
			s.sync.pullActive.Store(false)
			s.applyPullResult(ctx, result)

		case result := <-s.firewall.sourcePolicy.results:
			s.applySourcePolicyRefresh(ctx, result)

		case status := <-s.sync.wsStatusCh:
			s.handleWSStatus(ctx, status)

		case <-s.sync.mailboxCh:
			s.drainMachineMailbox(ctx)
		}
	}
}

func (s *Service) initialSetup(ctx context.Context) error {
	// 连接建立时固定持有限速器的内核需要每个用户都有固定对象，限速调整才能作用到已有连接。
	if pk, ok := s.proxyKernel(); ok {
		if pk.NeedsStableSpeedLimiter() {
			pk.SetSpeedLimitFunc(s.policy.speedTracker.GetStableLimiter)
		} else {
			pk.SetSpeedLimitFunc(s.policy.speedTracker.GetLimiter)
		}
		pk.SetDeviceLimitFunc(s.policy.limiter.GetDeviceLimitByUUID)
		pk.SetConnLimiter(s.policy.limiter)
	}

	bootstrap, err := s.cp.Initial(ctx, s.sync.wsStatusCh)
	if err != nil {
		return err
	}
	s.initializeBlockLog()
	if err := ctx.Err(); err != nil {
		return err
	}
	if remote, ok := s.cp.(devicegate.Remote); ok {
		if pk, supported := s.proxyKernel(); supported {
			s.policy.deviceGate = devicegate.New(remote, func(err error) {
				s.logger().Warn("设备来源协调失败", "error", err)
			})
			pk.SetDeviceGate(s.policy.deviceGate)
			if machine, ok := s.cp.(*controlplane.MachinePanelControlPlane); ok {
				machine.SetDevicePermissionManager(s.policy.deviceGate)
			}
			if err := s.policy.deviceGate.Start(ctx); err != nil {
				s.logger().Warn("设备来源协调等待恢复", "error", err)
			}
		}
	}

	if s.cfg.Node.PushInterval == 0 && bootstrap.PushInterval > 0 {
		s.report.pushInterval = bootstrap.PushInterval
	} else {
		s.report.pushInterval = s.cfg.Node.PushInterval
	}
	if s.report.pushInterval == 0 {
		s.report.pushInterval = 60
	}

	if s.cfg.Node.PullInterval == 0 && bootstrap.PullInterval > 0 {
		s.sync.pullInterval = bootstrap.PullInterval
	} else {
		s.sync.pullInterval = s.cfg.Node.PullInterval
	}
	if s.sync.pullInterval == 0 {
		s.sync.pullInterval = 60
	}
	intervals := s.cfg.Node
	intervals.PushInterval, intervals.PullInterval = s.report.pushInterval, s.sync.pullInterval
	if err := config.ValidateIntervals(intervals, s.cfg.WS); err != nil {
		return fmt.Errorf("negotiated intervals: %w", err)
	}

	s.sync.mailbox = bootstrap.Mailbox
	if s.sync.mailbox != nil {
		s.sync.mailboxCh = s.sync.mailbox.NotifyCh()
	}
	if bootstrap.Config == nil {
		return fmt.Errorf("initial config is nil")
	}
	if s.runtime.configKernelCheck != nil && !s.runtime.configKernelCheck(bootstrap.Config) {
		return nil
	}
	s.runtime.lastConfig = bootstrap.Config
	s.applySchedulingTargets(bootstrap.Config)
	s.runtime.lastConfigHash = computeConfigHash(bootstrap.Config)
	s.updateUserState(bootstrap.Users)

	s.logger().Info("initial snapshot ready",
		"protocol", bootstrap.Config.Protocol,
		"port", bootstrap.Config.ServerPort,
		"users", len(bootstrap.Users),
	)

	// 应用失败由节点自身记录并停止内核；初始同步仍完成，继续等待面板修正。
	s.applyChanges(ctx, true, false)
	s.sync.controlVersion.Accept(bootstrap.ControlVersion)
	s.sync.initialSyncFresh = true
	s.sync.initialSyncedAt = time.Now()
	s.sync.wsSynchronized = s.wsConnected()
	s.markMailboxReadyAndDrain(ctx)
	return nil
}

func (s *Service) trackAndEnforce(ctx context.Context) bool {
	if s.report.meterSwitchPending && ctx.Err() == nil {
		s.applyChanges(ctx, true, false)
	}
	s.retrySourceFirewall(ctx)
	checkSource := s.runtime.lastConfig != nil && s.runtime.lastConfig.ManagesFirewall() && s.runtime.lastConfig.SourcePolicy.Enabled()
	needsSourceApply := checkSource && (!s.firewallAppliedForCurrent() || s.firewallHasBackgroundError())
	interval := 30 * time.Second
	if needsSourceApply {
		interval = 5 * time.Second
	}
	checkLanding := s.runtime.lastConfig != nil && s.runtime.lastConfig.ManagesFirewall() && s.runtime.lastConfig.IsRelayLanding() && !checkSource
	if (needsSourceApply || checkLanding || s.firewall.notice.Load() != nil) && s.runtime.kernel.IsRunning() && time.Since(s.firewall.lastRetry) >= interval {
		s.firewall.lastRetry = time.Now()
		s.applyFirewall(ctx, s.runtime.lastConfig, s.runtime.lastUsers)
	}
	// 删除最后一个用户时，普通节点正常停止；中转落地仍应持续运行。
	if s.runtime.applied.Config != nil && (len(s.runtime.lastUsers) > 0 || s.runtime.lastConfig.IsRelayLanding() || s.runtime.lastConfig.Protocol == "balancer" || independentProbe(s.runtime.lastConfig)) && !s.runtime.kernel.IsRunning() {
		s.failRuntime("内核意外停止", s.runtime.lastConfig, s.runtime.lastUsers, fmt.Errorf("内核已不在运行"))
	}
	connCount, userCount, err := s.collectTrafficSample(ctx)
	if err != nil {
		s.logger().Debug("get user traffic failed", "error", err)
		return false
	}

	if connCount > 0 || userCount > 0 {
		if s.nodeLog != nil {
			s.nodeLog.Debug(fmt.Sprintf("tracker: %d conns, %d users online", connCount, userCount))
		} else {
			nlog.TrackerStats(connCount, userCount)
		}
	}
	return true
}
