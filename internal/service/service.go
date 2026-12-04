package service

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/balancerkernel"
	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/cert/dnsproviders"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/directwg"
	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/singbox"
	"github.com/P0me1oo/YZ-Agent/internal/kernel/xray"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/monitor"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
	"github.com/P0me1oo/YZ-Agent/internal/tracker"
)

type Service struct {
	meterReadFailed   atomic.Bool
	meterWriteFailed  atomic.Bool
	meterReportFailed atomic.Bool
	relayReadFailed   atomic.Bool

	failures            nlog.Failures
	autoSpeed           autoSpeedState
	operations          operationsState
	blockLog            *accesslog.Recorder
	blockLogFailed      bool
	cfg                 *config.Config
	source              controlplane.Source
	sink                controlplane.Sink
	kernel              kernel.Kernel
	firewall                 firewall.Controller
	firewallNotice           atomic.Pointer[string]
	lastFirewallRetry        time.Time
	firewallFailureHash      string
	firewallApplied          bool
	appliedFirewallConfig    *model.NodeSpec
	appliedFirewallHash      string
	appliedFirewallPolicyRev string
	sourcePolicyState
	tracker           *tracker.Tracker
	limiter           *limiter.Limiter
	speedTracker      *limiter.SpeedTracker
	cert              *cert.Manager
	localCert         config.CertConfig
	configKernelCheck func(*model.NodeSpec) bool

	// 保存面板最新要求的状态；实际成功运行的状态单独记录在 appliedState。
	lastConfig *model.NodeSpec
	lastUsers  []model.UserSpec
	// 同一份失败配置只尝试一次，配置变化或重新创建 Service 后才允许再启动。
	failedRuntimeHash string
	runtimeErrorID    string
	runtimeError      error
	xrayCrashReported bool

	// nodeLog is the logger with node context for this service instance.
	nodeLog *nlog.NodeLog

	// appliedState tracks the configuration and users that are currently
	// successfully running in the kernel.
	appliedState struct {
		Config  *model.NodeSpec
		Users   []model.UserSpec
		TLSHash string
	}

	pushInterval int // seconds
	pullInterval int // seconds

	lastUserHash   string     // hash of user list for change detection
	lastConfigHash string     // hash of full config for change detection
	pullBackoff    apiBackoff // backoff for panel pull failures
	pushBackoff    apiBackoff // backoff for panel push failures

	// pushActive prevents overlapping push/pull goroutines.
	pushActive  atomic.Bool
	pullActive  atomic.Bool
	pullPending atomic.Bool
	// 关闭时先禁止新报告，再等待已登记的后台报告，避免批次相互覆盖。
	pushMu      sync.Mutex
	pushClosing bool
	pushWG      sync.WaitGroup
	// pullResults delivers async pullViaAPI results back to the main goroutine.
	pullResults chan pullResult

	wsClient          controlplane.PushClient        // Push client (nil if push is not enabled)
	wsEvents          chan controlplane.Event        // receives data events from push transport
	wsStatusCh        chan controlplane.StatusChange // receives push connectivity notifications
	wsCancel          context.CancelFunc             // cancels the WS client goroutine
	wsDisconnectAt    time.Time                      // when WS last disconnected (zero if connected)
	wsResyncPending   atomic.Bool
	wsSynchronized    bool
	controlVersion    panel.VersionGate
	deviceVersion     panel.VersionGate
	controlGeneration uint64
	pendingCertReload bool
	lastDeviceSync    time.Time
	deviceGate        *devicegate.Manager
	stateActive       atomic.Bool
	userSpeed         userSpeedSampler
	usageMode         bool
	usageBatch        *panel.UserUsageBatch
	discoveryActive   atomic.Bool
	discoveryResults  chan discoveryResult
	machineMailbox    *controlplane.NodeMailbox
	machineMailboxCh  <-chan struct{}

	// metricsMu: lastUsers, lastConfig, wsClient, wsDisconnectAt (buildMetrics vs main loop).
	metricsMu sync.RWMutex
	scheduler *scheduling.Monitor

	// reportMu 保护失败的报告批次。HTTP 请求可能已到达面板后才断开连接；
	// 保留完整批次和 report ID，可让面板丢弃重试而不丢失请求期间产生的新流量。
	reportMu          sync.Mutex
	retryReport       *reportBatch
	deferredLegacy    *pendingBatch
	persistedBatch    *reportBatch
	persistedRevision uint64
	pendingPersisted  bool
	// Ownership of the kernel's cumulative ingress counters, including the
	// final counters still readable after Stop. Written by the service loop.
	meterRole          string
	meterSwitchPending bool
	reportBoot         string
	reportSeq          atomic.Uint64
	// pendingStore 把待确认的报告写入磁盘，进程重启后继续上报；独立运行时为 nil。
	pendingStore *pendingReportStore
	persistWake  chan struct{}
	status       func(RuntimeStatus)
	timeConsumer string
	// certRenewed 由主循环读取，证书应用不依赖面板轮询是否成功。
	certRenewed func() bool
}

type RuntimeStatus string

const (
	RuntimeStarting RuntimeStatus = "starting"
	RuntimeRunning  RuntimeStatus = "running"
	RuntimeFailed   RuntimeStatus = "failed"
	RuntimeStopped  RuntimeStatus = "stopped"
)

// pullResult carries the outcome of an async pullViaAPI back to the main goroutine.
type pullResult struct {
	fromPoll       bool
	config         *model.NodeSpec
	users          []model.UserSpec
	configHash     string
	userHash       string
	generation     uint64
	controlVersion panel.StateVersion
	deviceVersion  panel.StateVersion
	deviceUsers    map[int][]string
}

type reportBatch struct {
	id      string
	payload controlplane.ReportPayload
	stored  *pendingBatch // immutable; initialized while reportMu is held
}

// apiBackoff implements simple exponential backoff for API failures.
type apiBackoff struct {
	mu            sync.Mutex
	skipRemaining int
	level         int
}

func (b *apiBackoff) shouldSkip() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.skipRemaining > 0 {
		b.skipRemaining--
		return true
	}
	return false
}

func (b *apiBackoff) onSuccess() {
	b.mu.Lock()
	b.skipRemaining = 0
	b.level = 0
	b.mu.Unlock()
}

func (b *apiBackoff) onFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.level = min(b.level+1, 4)
	b.skipRemaining = 1 << (b.level - 1)
	// 后两级增加不超过四分之一周期的偏移，避免多个节点同时重试。
	if b.skipRemaining >= 4 {
		var jitter [1]byte
		if _, err := cryptorand.Read(jitter[:]); err == nil {
			b.skipRemaining += int(jitter[0]) % (b.skipRemaining/4 + 1)
		}
	}
}

func NewStandalone(cfg *config.Config) *Service {
	return newService(cfg, controlplane.NewLocalControlPlane(cfg))
}

// NewWithControlPlane creates a Service with an externally-provided
// ControlPlane. Used by the machine orchestrator to inject a
// MachinePanelControlPlane with WS mux routing.
func NewWithControlPlane(cfg *config.Config, cp controlplane.ControlPlane) *Service {
	return newService(cfg, cp)
}

// SetStatusHandler registers a lifecycle observer before Run is called.
// ProxyMeterWarning is exchanged on the independent management connection, including when a node report cannot be delivered.
func (s *Service) ProxyMeterWarning() string {
	switch {
	case s.meterWriteFailed.Load():
		return "proxy_write_failed"
	case s.meterReadFailed.Load() || s.relayReadFailed.Load():
		return "proxy_read_failed"
	case s.meterReportFailed.Load():
		return "proxy_report_failed"
	default:
		return ""
	}
}

func (s *Service) SetStatusHandler(handler func(RuntimeStatus)) {
	s.status = handler
}

func (s *Service) notifyStatus(status RuntimeStatus) {
	s.runtimeLog(status)
	if s.status != nil {
		s.status(status)
	}
}

func newService(cfg *config.Config, cp controlplane.ControlPlane) *Service {
	config.BindPrivacy(cfg)
	cfg.Kernel.LogScope = cfg.LogScope()
	cfg.Kernel.LogNodeID = cfg.Panel.NodeID
	certMgr := cert.NewManager(cfg.Cert)

	var k kernel.Kernel
	switch cfg.Kernel.Type {
	case "singbox":
		k = singbox.New(cfg.Kernel)
	case "xray":
		k = xray.New(cfg.Kernel)
	default:
		nlog.Scoped(cfg.LogScope(), cfg.Panel.NodeID, "agent").Warn("unsupported kernel type, defaulting to Xray", "type", cfg.Kernel.Type)
		k = xray.New(cfg.Kernel)
	}

	k = directwg.Wrap(k)
	if cfg.Panel.NodeType == "balancer" {
		k = balancerkernel.New()
	}
	blockRecorder := &accesslog.Recorder{NodeID: cfg.Panel.NodeID}
	if consumer, ok := k.(interface{ SetBlockLog(*accesslog.Recorder) }); ok {
		consumer.SetBlockLog(blockRecorder)
	}
	l := limiter.New()
	st := limiter.NewSpeedTracker(l)

	return &Service{
		scheduler:    scheduling.New(),
		nodeLog:      nlog.Scoped(cfg.LogScope(), cfg.Panel.NodeID, fmt.Sprintf("node:%d", cfg.Panel.NodeID)),
		blockLog:     blockRecorder,
		cfg:          cfg,
		source:       cp,
		sink:         cp,
		kernel:       k,
		tracker:      tracker.New(),
		limiter:      l,
		speedTracker: st,
		cert:         certMgr,
		localCert:    cfg.Cert,
		wsEvents:     make(chan controlplane.Event, 16),
		wsStatusCh:   make(chan controlplane.StatusChange, 4),
		pullResults:  make(chan pullResult, 1),
		reportBoot:   newReportBootID(),
		timeConsumer: fmt.Sprintf("%s/node/%d", cfg.InstanceID, cfg.Panel.NodeID),
		pendingStore: newPendingReportStore(cfg),
		persistWake:  make(chan struct{}, 1),
	}
}

func newReportBootID() string {
	buf := make([]byte, 12)
	if _, err := cryptorand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	// 该回退值只用于进程内重试流标识，不是认证值，仅在系统随机源不可用时使用。
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func (s *Service) Run(ctx context.Context) (runErr error) {
	// 后台任务启动前固定日志对象，等待首个配置时也保留节点归属。
	if s.nodeLog == nil {
		s.nodeLog = nlog.Scoped(s.cfg.LogScope(), s.cfg.Panel.NodeID, "agent")
	}
	if s.scheduler != nil {
		probeCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.scheduler.Run(probeCtx) }()
		defer func() { cancel(); <-done }()
	}
	if s.cfg.PrivacyError != nil {
		return s.cfg.PrivacyError
	}
	s.notifyStatus(RuntimeStarting)
	defer timesync.Default().SetUsage(s.timeConsumer, false)
	defer func() {
		if runErr != nil {
			s.notifyStatus(RuntimeFailed)
			return
		}
		s.notifyStatus(RuntimeStopped)
	}()

	// 证书与节点配置一起应用，失败时保留控制通道接收修正。
	defer s.cert.Stop()
	defer func() {
		s.stopKernelFor(context.Cause(ctx))
		if s.deviceGate != nil {
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.deviceGate.Stop(closeCtx); err != nil {
				s.logger().Warn("设备来源退出确认失败", "error", err)
			}
		}
	}()

	// 先恢复上次未确认的流量，再开始新的采集和上报。
	s.restorePendingReports()

	// Handshake: get WS config + initial data in one call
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
	s.userSpeed.maxGap = trackInterval + min(trackInterval, 5*time.Second)
	trackTicker := time.NewTicker(trackInterval)
	speedTicker := time.NewTicker(time.Second)
	defer speedTicker.Stop()
	pushInterval := time.Duration(math.Max(float64(s.pushInterval), 5)) * time.Second
	pullInterval := time.Duration(s.pullInterval) * time.Second
	if s.realtimeEnabled() {
		pullInterval = 10 * time.Second
	}
	wsReconcileInterval := max(pullInterval, 5*time.Minute)
	lastWSReconcile := time.Now()
	reportTicker := time.NewTicker(pushInterval)
	pullTicker := time.NewTicker(pullInterval)

	// WS discovery: when in REST-only mode, periodically re-handshake to check
	// if WS has been enabled. When WS is disconnected for too long, re-check
	// if it's still available.
	wsDiscoveryTicker := time.NewTicker(time.Duration(s.cfg.WS.DiscoveryInterval) * time.Second)

	defer trackTicker.Stop()
	defer reportTicker.Stop()
	defer pullTicker.Stop()
	defer wsDiscoveryTicker.Stop()

	s.startWSClient(ctx)
	if s.lastConfig != nil && s.runtimeError == nil {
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

		case at := <-speedTicker.C:
			s.speedTracker.SampleThrottled(at)
			s.applyCertificateRenewal(ctx)
		case <-trackTicker.C:
			s.updateOperations(ctx)
			s.refreshSourcePolicyAsync(ctx)
			if s.trackAndEnforce(ctx) {
				s.publishRuntimeState(ctx)
			}
			if s.realtimeEnabled() {
				s.expireDeviceSnapshot(time.Now())
			}

		case <-reportTicker.C:
			s.pushReportAsync()

		case <-pullTicker.C:
			if s.wsClient != nil && s.wsClient.IsConnected() && !s.wsResyncPending.Load() && (!s.realtimeEnabled() || s.wsSynchronized) {
				if time.Since(lastWSReconcile) < wsReconcileInterval {
					continue
				}
				lastWSReconcile = time.Now()
				s.logger().Debug("periodic REST reconciliation (ws connected)")
			} else {
				s.logger().Debug("polling from API (ws not connected)")
			}
			s.pullViaAPIAsync(ctx)

		case result := <-s.pullResults:
			s.pullActive.Store(false)
			s.applyPullResult(ctx, result)

		case result := <-s.sourcePolicyResults:
			s.applySourcePolicyRefresh(ctx, result)

		case <-wsDiscoveryTicker.C:
			s.wsDiscovery(ctx)

		case result := <-s.discoveryResults:
			s.applyWSDiscovery(ctx, result)
			if s.realtimeEnabled() && !realtimeActive {
				realtimeActive = true
				s.userSpeed = userSpeedSampler{}
				trackTicker.Reset(time.Second)
				pullTicker.Reset(10 * time.Second)
			}

		case status := <-s.wsStatusCh:
			s.handleWSStatus(ctx, status)

		case <-s.machineMailboxCh:
			s.drainMachineMailbox(ctx)

		case event := <-s.wsEvents:
			s.handleWSEvent(ctx, event)
		}
	}
}

// SetConfigKernelCheck allows the machine to replace this service if the required core changes.
func (s *Service) SetConfigKernelCheck(check func(*model.NodeSpec) bool) { s.configKernelCheck = check }

func (s *Service) initialSetup(ctx context.Context) error {
	// Register speed limit lookup with kernel unconditionally (before push/poll branch).
	// 连接建立时固定持有限速器的内核需要每个用户都有固定对象，限速调整才能作用到已有连接。
	if stable, ok := s.kernel.(kernel.StableSpeedLimiterConsumer); ok && stable.NeedsStableSpeedLimiter() {
		s.kernel.SetSpeedLimitFunc(s.speedTracker.GetStableLimiter)
	} else {
		s.kernel.SetSpeedLimitFunc(s.speedTracker.GetLimiter)
	}
	s.kernel.SetDeviceLimitFunc(s.limiter.GetDeviceLimitByUUID)
	s.kernel.SetConnLimiter(s.limiter)

	bootstrap, err := s.source.Initial(ctx, s.wsEvents, s.wsStatusCh)
	if err != nil {
		return err
	}
	s.initializeBlockLog()
	if err := ctx.Err(); err != nil {
		return err
	}
	if provider, ok := s.source.(interface{ DeviceHandoverClient() devicegate.Remote }); ok {
		if consumer, supported := s.kernel.(kernel.DeviceGateConsumer); supported {
			s.deviceGate = devicegate.New(provider.DeviceHandoverClient(), func(err error) {
				s.logger().Warn("设备来源协调失败", "error", err)
			})
			consumer.SetDeviceGate(s.deviceGate)
			if err := s.deviceGate.Start(ctx); err != nil {
				s.logger().Warn("设备来源协调等待恢复", "error", err)
			}
		}
	}

	if s.cfg.Node.PushInterval == 0 && bootstrap.PushInterval > 0 {
		s.pushInterval = bootstrap.PushInterval
	} else {
		s.pushInterval = s.cfg.Node.PushInterval
	}
	if s.pushInterval == 0 {
		s.pushInterval = 60
	}

	if s.cfg.Node.PullInterval == 0 && bootstrap.PullInterval > 0 {
		s.pullInterval = bootstrap.PullInterval
	} else {
		s.pullInterval = s.cfg.Node.PullInterval
	}
	if s.pullInterval == 0 {
		s.pullInterval = 60
	}
	intervals := s.cfg.Node
	intervals.PushInterval, intervals.PullInterval = s.pushInterval, s.pullInterval
	if err := config.ValidateIntervals(intervals, s.cfg.WS); err != nil {
		return fmt.Errorf("negotiated intervals: %w", err)
	}

	if bootstrap.Push != nil {
		s.wsClient = bootstrap.Push
	}
	s.machineMailbox = bootstrap.Mailbox
	if s.machineMailbox != nil {
		s.machineMailboxCh = s.machineMailbox.NotifyCh()
	}
	if bootstrap.Config == nil {
		if bootstrap.Push != nil {
			// In machine mode a shared WS client may be available before the first
			// per-node snapshot arrives. In that case we wait for subsequent WS/REST
			// updates instead of failing startup.
			s.prepareUserState(bootstrap.Users)
			s.markMailboxReadyAndDrain(ctx)
			return nil
		}
		return fmt.Errorf("initial config is nil")
	}
	if s.configKernelCheck != nil && !s.configKernelCheck(bootstrap.Config) {
		return nil
	}
	s.metricsMu.Lock()
	s.lastConfig = bootstrap.Config
	s.metricsMu.Unlock()
	s.applyDeviceIPExclude(bootstrap.Config)
	s.applySchedulingTargets(bootstrap.Config)
	s.lastConfigHash = computeConfigHash(bootstrap.Config)
	s.updateUserState(bootstrap.Users)

	s.logger().Info("initial snapshot ready",
		"protocol", bootstrap.Config.Protocol,
		"port", bootstrap.Config.ServerPort,
		"users", len(bootstrap.Users),
	)

	// 应用失败由节点自身记录并停止内核；初始同步仍完成，继续等待面板修正。
	s.applyChanges(ctx, true, false)
	s.controlVersion.Accept(bootstrap.ControlVersion)
	s.applyDeviceSnapshot(bootstrap.DeviceVersion, bootstrap.DeviceUsers)
	s.markMailboxReadyAndDrain(ctx)
	return nil
}

// applyRemoteOverrides updates service-level settings (log level, cert config)
// from the panel's NodeConfig. The bool reports whether cert paths changed;
// an error means the remote setting was not applied and the runtime must stop.
func (s *Service) applyRemoteOverrides(ctx context.Context, nc *model.NodeSpec) (bool, error) {
	if nc == nil {
		return false, nil
	}

	// Certificate configuration from panel (panel-first: takes precedence over local config)
	if nc.CertConfig != nil {
		return s.applyNodeCert(ctx, nc.CertConfig)
	}

	// Legacy fields (deprecated: prefer cert_config)
	if nc.AutoTLS != s.cfg.Cert.AutoTLS {
		s.logger().Info("cert: auto_tls policy changed (deprecated field)", "new", nc.AutoTLS)
		s.cfg.Cert.AutoTLS = nc.AutoTLS
	}
	if nc.Domain != "" && nc.Domain != s.cfg.Cert.Domain {
		s.cfg.Cert.Domain = nc.Domain
	}

	return s.cert.Reconfigure(ctx, s.cfg.Cert)
}

// applyPanelCert converts a panel CertConfig into the local config format and
// reconfigures the cert manager. Reports whether cert paths changed.
func (s *Service) applyNodeCert(ctx context.Context, newCfg *config.CertConfig) (bool, error) {
	if newCfg == nil {
		return false, nil
	}
	cfgCopy := *newCfg
	cfgCopy.CertDir = s.cfg.Cert.CertDir
	if !s.cfg.IsStandalone() {
		if err := cert.RestrictPanelConfig(&cfgCopy, s.localCert); err != nil {
			return false, fmt.Errorf("runtime certificate configuration: %w", err)
		}
	}

	changed, err := s.cert.Reconfigure(ctx, cfgCopy)
	if err != nil {
		s.logger().Error("failed to apply runtime cert config", "mode", cfgCopy.CertMode, "error", err)
		return false, fmt.Errorf("runtime certificate configuration: %w", err)
	}
	s.cfg.Cert = cfgCopy
	if changed {
		msg := fmt.Sprintf("cert: material updated, has_cert=%v", s.cert.HasCert())
		if s.nodeLog != nil {
			s.nodeLog.Info(msg)
		} else {
			s.logger().Info(msg)
		}
	}
	return changed, nil
}

// startWSClient starts the push client goroutine if a client is configured.
func (s *Service) startWSClient(ctx context.Context) {
	if s.wsClient == nil {
		return
	}
	wsCtx, wsCancel := context.WithCancel(ctx)
	s.wsCancel = wsCancel
	go s.wsClient.Run(wsCtx)
}

func (s *Service) markMailboxReadyAndDrain(ctx context.Context) {
	if s.machineMailbox == nil {
		return
	}
	s.machineMailbox.MarkReady()
	s.drainMachineMailbox(ctx)
}

func (s *Service) drainMachineMailbox(ctx context.Context) {
	if s.machineMailbox == nil {
		return
	}
	if event := s.machineMailbox.DrainIfReady(); event != nil {
		s.handleWSEvent(ctx, *event)
	}
}

func (s *Service) requestWSResync(ctx context.Context, reason string) {
	s.wsResyncPending.Store(true)
	s.wsSynchronized = false
	if s.nodeLog != nil {
		s.nodeLog.Warn("ws state may be stale, scheduling REST reconciliation", "reason", reason)
	} else {
		s.logger().Warn("ws state may be stale, scheduling REST reconciliation", "reason", reason)
	}
	s.pullViaAPIAsync(ctx)
}

// handleWSStatus reacts to WS connectivity changes.

// - On disconnect: record timestamp, immediately REST poll.
// - On reconnect: clear disconnect timestamp, REST poll to catch missed events.
func (s *Service) handleWSStatus(ctx context.Context, status controlplane.StatusChange) {
	if status.ReadCurrent {
		if s.wsClient == nil {
			return
		}
		status.Connected = s.wsClient.IsConnected()
		if push, ok := s.wsClient.(interface{ TakeResync() bool }); ok && push.TakeResync() {
			status.NeedsResync = true
		}
	}
	s.wsSynchronized = false
	if status.NeedsResync {
		s.requestWSResync(ctx, "drop_detected")
	}
	if status.Connected {
		s.metricsMu.Lock()
		s.wsDisconnectAt = time.Time{}
		s.metricsMu.Unlock()
		// Use nodeLog if available, otherwise core
		if s.nodeLog != nil {
			s.nodeLog.Info("ws connected")
		} else {
			s.logger().Info("ws connected")
		}
		// 先完成一次完整对账，再停止 HTTP 兜底。
		s.pullViaAPIAsync(ctx)
	} else {
		s.metricsMu.Lock()
		if s.wsDisconnectAt.IsZero() {
			s.wsDisconnectAt = time.Now()
		}
		s.metricsMu.Unlock()
		if s.nodeLog != nil {
			s.nodeLog.Info("ws disconnected")
		} else {
			s.logger().Info("ws disconnected")
		}
		// 新协议由 HTTP 继续更新全局设备快照，只有超过有效期才清除。
		if !s.realtimeEnabled() {
			s.kernel.ClearGlobalDevices()
		}
		s.pullViaAPIAsync(ctx)
	}
}

// wsDiscovery periodically checks WS availability:
//
//  1. REST-only mode (wsClient == nil): Re-handshake to check if panel now has
//     WS enabled. If so, create and start a WS client. This handles the case
//     where WS was not enabled at startup but enabled later.
//
//  2. WS disconnected for >10 min: Re-handshake to check if WS config changed.
//     If WS is now disabled, stop the WS client and switch to REST-only.
//     If WS config changed (different URL/channel), restart with new config.
func (s *Service) wsDiscovery(ctx context.Context) {
	if !s.source.SupportsDiscovery() {
		return
	}
	if s.wsClient != nil && s.wsClient.IsConnected() && s.realtimeEnabled() {
		return
	}
	if !s.discoveryActive.CompareAndSwap(false, true) {
		return
	}
	if s.discoveryResults == nil {
		s.discoveryResults = make(chan discoveryResult, 1)
	}
	go func() {
		defer s.discoveryActive.Store(false)
		push, err := s.source.Discover(ctx, s.wsEvents, s.wsStatusCh)
		select {
		case s.discoveryResults <- discoveryResult{push: push, err: err}:
		case <-ctx.Done():
		}
	}()
}

func (s *Service) applyWSDiscovery(ctx context.Context, result discoveryResult) {
	pushClient, err := result.push, result.err
	if err != nil {
		s.logger().Debug("push discovery failed", "error", err)
		return
	}

	if pushClient != s.wsClient {
		if s.wsCancel != nil {
			s.wsCancel()
		}
		s.wsCancel = nil
		s.metricsMu.Lock()
		s.wsClient = pushClient
		s.wsDisconnectAt = time.Now()
		s.metricsMu.Unlock()
		s.wsSynchronized = false
		s.controlGeneration++
		if pushClient != nil {
			s.startWSClient(ctx)
		}
	}
	if s.source.SupportsPolling() {
		s.pullViaAPIAsync(ctx)
	}
}

// handleWSEvent processes data events received via WebSocket
func (s *Service) handleWSEvent(ctx context.Context, event controlplane.Event) {
	switch event.Type {
	case controlplane.EventSyncSnapshot:
		if event.Config == nil || event.Users == nil {
			return
		}
		s.controlGeneration++
		s.applyPullResult(ctx, pullResult{
			config: event.Config, users: event.Users,
			configHash: computeConfigHash(event.Config), userHash: computeUserHash(event.Users),
			controlVersion: event.Version, generation: s.controlGeneration,
		})

	default:
		s.logger().Debug(fmt.Sprintf("unknown ws event: %v", event.Type))
	}
}

// pullViaAPIAsync fetches config/users from the panel API in a background
// goroutine and sends the result to pullResults for the main goroutine to apply.
func (s *Service) pullViaAPIAsync(ctx context.Context) {
	if s.source == nil || !s.source.SupportsPolling() {
		return
	}
	if s.pullPending.Load() || !s.pullActive.CompareAndSwap(false, true) {
		s.logger().Debug("pull already in progress, skipping")
		return
	}
	if s.pullBackoff.shouldSkip() {
		s.logger().Debug("skipping pull due to backoff")
		s.pullActive.Store(false)
		return
	}

	startedGeneration := s.controlGeneration

	go func() {
		snapshot, err := s.source.Poll(ctx)
		if err != nil {
			s.pullActive.Store(false)
			s.logger().Error("poll control plane failed", "error", err)
			s.pullBackoff.onFailure()
			return
		}
		s.pullBackoff.onSuccess()

		result := pullResult{
			fromPoll: true, generation: startedGeneration,
			controlVersion: snapshot.ControlVersion, deviceVersion: snapshot.DeviceVersion,
			deviceUsers: snapshot.DeviceUsers,
		}
		if snapshot.Config != nil {
			result.config = snapshot.Config
			result.configHash = computeConfigHash(snapshot.Config)
		}
		if snapshot.Users != nil {
			result.users = snapshot.Users
			result.userHash = computeUserHash(snapshot.Users)
		}

		s.pullPending.Store(true)
		s.pullActive.Store(false)
		select {
		case s.pullResults <- result:
		case <-ctx.Done():
			s.pullPending.Store(false)
			s.pullActive.Store(false)
		}
	}()
}

// applyPullResult processes the result of an async pullViaAPI on the main goroutine.
func (s *Service) applyPullResult(ctx context.Context, result pullResult) {
	if result.fromPoll {
		s.pullPending.Store(false)
	}
	if result.generation != s.controlGeneration {
		s.requestWSResync(ctx, "discarded_snapshot")
		return
	}
	if !s.controlVersion.Accept(result.controlVersion) {
		// 面板副本可能暂时落后于推送；保留完整对账需求，按轮询周期重试，避免紧密请求循环。
		s.wsSynchronized = false
		s.wsResyncPending.Store(true)
		return
	}
	s.wsResyncPending.Store(false)
	s.applyDeviceSnapshot(result.deviceVersion, result.deviceUsers)
	if result.config != nil {
		// 名单和其他配置一样，只在顺序校验通过后由主循环应用。
		s.applyDeviceIPExclude(result.config)
		s.applySchedulingTargets(result.config)
		if result.configHash != "" && result.configHash == s.lastConfigHash {
			result.config = nil
		}
	}
	s.wsSynchronized = s.wsClient != nil && s.wsClient.IsConnected()

	needsReload := result.config != nil
	usersChanged := result.users != nil && result.userHash != s.lastUserHash
	if !needsReload {
		if usersChanged {
			s.applyUserUpdate(ctx, result.users, result.userHash)
		}
		return
	}

	if usersChanged {
		s.prepareUserState(result.users)
	}

	applied := s.applyConfigUpdate(ctx, result.config, result.configHash)
	if !applied {
		return
	}
	if usersChanged && !s.lastConfig.IsRelayLanding() {
		s.lastUserHash = result.userHash
	}
}

// ─── User state helpers ─────────────────────────────────────────────────────

func (s *Service) updateUserState(users []model.UserSpec) {
	if s.lastConfig.IsRelayLanding() {
		users = nil
	}
	s.prepareUserState(users)
}

func (s *Service) prepareUserState(users []model.UserSpec) {
	if users == nil {
		users = []model.UserSpec{}
	}

	if s.deviceGate != nil {
		ids := make([]int, 0, len(users))
		for _, user := range users {
			ids = append(ids, user.ID)
		}
		s.deviceGate.SetUsers(ids)
		s.deviceGate.CheckPermissions()
	}
	s.limiter.UpdateUsers(users)
	s.speedTracker.UpdateBuckets()
	// 已建立的连接立即按新的套餐限速执行。
	if refresher, ok := s.kernel.(kernel.SpeedLimitRefresher); ok {
		refresher.RefreshSpeedLimits()
	}

	s.metricsMu.Lock()
	s.lastUsers = append([]model.UserSpec{}, users...)
	s.metricsMu.Unlock()
	s.lastUserHash = computeUserHash(users)
	s.autoSpeed.rules = nil
	s.updateAutoSpeed(time.Now())
}

// applyConfigUpdate 先把配置作为待应用状态交给内核。
// 无论成功还是失败，lastConfig 都保留面板最新要求；失败时节点保持停止，
// 这样后续用户同步不会误把旧配置重新启动起来。
func (s *Service) applyConfigUpdate(ctx context.Context, config *model.NodeSpec, hash string) bool {
	if s.configKernelCheck != nil && !s.configKernelCheck(config) {
		return false
	}
	s.applySchedulingTargets(config)
	// 仅来源策略变化不重建中转监听，避免切换前置出口时中断已有连接。
	policyOnly := s.kernel.IsRunning() && computeKernelConfigHash(s.lastConfig) == computeKernelConfigHash(config) && s.appliedState.TLSHash == s.currentTLSHash()
	s.metricsMu.Lock()
	s.lastConfig = config
	s.metricsMu.Unlock()
	s.lastConfigHash = hash
	if policyOnly {
		if config.ManagesFirewall() && !s.applyFirewall(ctx, config, s.lastUsers) {
			return false
		}
		s.appliedState.Config = config
		// A full snapshot can change users together with health or renewal
		// settings. Those settings avoid a reload, but users still need applying.
		if computeUserHash(s.appliedState.Users) != computeUserHash(s.lastUsers) {
			return s.applyUserUpdate(ctx, s.lastUsers, s.lastUserHash)
		}
		return true
	}

	if !s.applyChanges(ctx, true, false) {
		// 失败配置仍作为当前期望状态保留，避免任何后台路径拉起旧配置。
		return false
	}

	if s.nodeLog == nil {
		s.nodeLog = nlog.ForNode(config.Protocol, config.ServerPort)
	}
	s.nodeLog.Info(fmt.Sprintf("config updated, %d users", len(s.lastUsers)))
	return true
}

func (s *Service) setTimeUsage(config *model.NodeSpec) {
	timesync.Default().SetUsage(s.timeConsumer, config != nil && config.UsesSS2022())
}

// startKernel 对每次启动执行完整检查，包括由用户变化触发的故障恢复。
func (s *Service) startKernel(ctx context.Context, nc *model.NodeSpec, users []model.UserSpec) bool {
	if !s.prepareRuntime(ctx, nc, users) {
		return false
	}
	if err := s.setMeterRole(ctx, nc); err != nil {
		s.failRuntime("旧角色流量尚未完整保存", nc, users, err)
		// A failed read or disk write is transient. Retry the same desired config.
		s.failedRuntimeHash = ""
		s.meterSwitchPending = true
		return false
	}
	prepared, err := s.prepareSourcePolicy(ctx, nc)
	if err != nil {
		s.failRuntime("准备来源拦截失败", nc, users, err)
		s.sourcePolicyFailureHash = s.failedRuntimeHash
		return false
	}
	if !nc.ManagesFirewall() {
		if !s.applyFirewall(ctx, nc, users) {
			return false
		}
	} else if (nc.SourcePolicy.Enabled() || nc.HasRelayFirewall()) && !s.prepareFirewall(ctx, nc, users) {
		return false
	}
	material := s.tlsCert()
	if err := s.kernel.Start(ctx, prepared, users, material); err != nil {
		s.failRuntimeWithTLS("启动内核失败", nc, users, material, err)
		return false
	}
	if nc.ManagesFirewall() && !s.applyFirewall(ctx, nc, users) {
		return false
	}

	s.runtimeApplied(nc, users, material)

	// Initialize node logger on first successful start
	if s.nodeLog == nil {
		s.nodeLog = nlog.ForNode(nc.Protocol, nc.ServerPort)
	}
	s.speedTracker.SetLogCallback(func(msg string) {
		fullMsg := fmt.Sprintf("speedtracker: %s active_limiters=%d", msg, s.speedTracker.LimitedUserCount())
		s.nodeLog.Info(fullMsg)
	})
	s.nodeLog.Info(fmt.Sprintf("started, %d users", len(users)))
	return true
}

// ensureRunning starts the kernel if it is not running and there are users +
// config available. Returns true if the kernel is running afterwards.
func (s *Service) ensureRunning(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if s.kernel.IsRunning() {
		return true
	}
	if s.lastConfig == nil || !s.applyChanges(ctx, true, false) {
		return false
	}
	return s.kernel.IsRunning()
}

// ─── User update entry points ───────────────────────────────────────────────

// applyUserUpdate replaces the full user set and hot-swaps the kernel.
// Called when a new user snapshot arrives.
func (s *Service) applyUserUpdate(ctx context.Context, users []model.UserSpec, newHash string) bool {
	if s.lastConfig == nil {
		s.prepareUserState(users)
		s.requestWSResync(ctx, "users_before_config")
		return true
	}
	if s.lastConfig.IsRelayLanding() || s.lastConfig.Protocol == "balancer" {
		return s.syncLandingUserState(ctx)
	}
	// 先保存最新用户状态，再尝试启动内核。否则内核停止时
	// ensureRunning 只能看到旧的空用户列表，会把首个用户更新丢掉。
	wasRunning := s.kernel.IsRunning()
	s.prepareUserState(users)
	if !s.ensureRunning(ctx) {
		// 没有用户时可以保持空闲；配置或证书仍错误时继续报告失败。
		return s.runtimeError == nil
	}
	if !wasRunning {
		if newHash != "" {
			s.lastUserHash = newHash
		}
		return true
	}

	added, removed, err := s.kernel.UpdateUsers(users)
	if err != nil {
		s.failRuntime("更新用户失败", s.lastConfig, users, err)
		return false
	}
	s.appliedState.Users = s.lastUsers
	if newHash != "" {
		s.lastUserHash = newHash
	}
	if s.nodeLog != nil && (added > 0 || removed > 0) {
		s.nodeLog.Info(fmt.Sprintf("users updated: +%d -%d", added, removed))
	}
	return true
}

// 落地的用户消息只清理普通用户状态；恢复已停止的内核仍须通过原有配置校验。
func (s *Service) syncLandingUserState(ctx context.Context) bool {
	s.prepareUserState(nil)
	if !s.ensureRunning(ctx) {
		return false
	}
	s.appliedState.Users = s.lastUsers
	return true
}

// applyChanges applies config changes to the kernel. User-only changes are
// handled by applyUserUpdate via the kernel user API.
func (s *Service) applyChanges(ctx context.Context, configChanged, usersChanged bool) bool {
	if ctx.Err() != nil {
		return false
	}
	if !configChanged || s.lastConfig == nil {
		return true
	}

	// A landing node serves only the internal transit inbound, so an empty user
	// set is its normal state and must not shut the kernel down.
	isLanding := s.lastConfig.IsRelayLanding() || s.lastConfig.Protocol == "balancer"
	if isLanding {
		// 配置与用户同批到达、证书重载时也不能把普通用户带入落地。
		s.prepareUserState(nil)
	}

	roleChanged := s.meterRole != "" && s.meterRole != meterRole(s.lastConfig)
	if (!s.kernel.IsRunning() || roleChanged) && (len(s.lastUsers) > 0 || isLanding || independentProbe(s.lastConfig)) {
		return s.startKernel(ctx, s.lastConfig, s.lastUsers)
	}
	if !s.prepareRuntime(ctx, s.lastConfig, s.lastUsers) {
		return false
	}
	if len(s.lastUsers) == 0 && !isLanding && !independentProbe(s.lastConfig) {
		s.stopKernel()
		s.runtimeApplied(nil, nil, s.tlsCert())
		s.meterSwitchPending = false
		return true
	}

	// If config changed, delegate to kernel.Reload. The kernel implementation
	// decides whether to hot-swap users, reconstruct inbounds, or restart itself.
	// 来源规则变更先停旧监听，避免重载过程中出现没有保护的监听窗口。
	if s.kernel.IsRunning() && ((s.lastConfig.AccessPolicyVersion > 0 && s.appliedState.Config != nil && !slices.Equal(s.lastConfig.DeviceIPExclude, s.appliedState.Config.DeviceIPExclude)) || (s.lastConfig.ManagesFirewall() && s.lastConfig.SourcePolicy.Enabled()) ||
		(s.appliedState.Config != nil && s.appliedState.Config.ManagesFirewall() && s.appliedState.Config.SourcePolicy.Enabled()) ||
		(s.appliedState.Config != nil && s.appliedState.Config.ManagesFirewall() != s.lastConfig.ManagesFirewall())) {
		s.stopKernel()
		return s.startKernel(ctx, s.lastConfig, s.lastUsers)
	}
	prepared, err := s.prepareSourcePolicy(ctx, s.lastConfig)
	if err != nil {
		s.failRuntime("准备来源拦截失败", s.lastConfig, s.lastUsers, err)
		s.sourcePolicyFailureHash = s.failedRuntimeHash
		return false
	}
	material := s.tlsCert()
	if err := s.kernel.Reload(ctx, prepared, s.lastUsers, material); err != nil {
		s.failRuntimeWithTLS("重载内核失败", s.lastConfig, s.lastUsers, material, err)
		return false
	}
	if s.lastConfig.ManagesFirewall() && !s.applyFirewall(ctx, s.lastConfig, s.lastUsers) {
		return false
	}
	s.runtimeApplied(s.lastConfig, s.lastUsers, material)
	if s.nodeLog != nil {
		s.nodeLog.Info(fmt.Sprintf("config updated, %d users", len(s.lastUsers)))
	}
	return true
}

func (s *Service) trackAndEnforce(ctx context.Context) bool {
	if s.meterSwitchPending && ctx.Err() == nil {
		s.applyChanges(ctx, true, false)
	}
	s.retrySourceFirewall(ctx)
	checkSource := s.lastConfig != nil && s.lastConfig.ManagesFirewall() && s.lastConfig.SourcePolicy.Enabled()
	needsSourceApply := checkSource && (!s.firewallAppliedForCurrent() || s.firewallHasBackgroundError())
	interval := 30 * time.Second
	if needsSourceApply {
		interval = 5 * time.Second
	}
	checkLanding := s.lastConfig != nil && s.lastConfig.ManagesFirewall() && s.lastConfig.IsRelayLanding() && !checkSource
	if (needsSourceApply || checkLanding || s.firewallNotice.Load() != nil) && s.kernel.IsRunning() && time.Since(s.lastFirewallRetry) >= interval {
		s.lastFirewallRetry = time.Now()
		s.applyFirewall(ctx, s.lastConfig, s.lastUsers)
	}
	// 删除最后一个用户时，普通节点正常停止；中转落地仍应持续运行。
	if s.appliedState.Config != nil && (len(s.lastUsers) > 0 || s.lastConfig.IsRelayLanding() || s.lastConfig.Protocol == "balancer" || independentProbe(s.lastConfig)) && !s.kernel.IsRunning() {
		s.failRuntime("内核意外停止", s.lastConfig, s.lastUsers, fmt.Errorf("内核已不在运行"))
	}
	connCount, userCount, err := s.collectTrafficSample(ctx)
	if err != nil {
		s.logger().Debug("get user traffic failed", "error", err)
		return false
	}

	// Only log stats if there's actual traffic or connections
	if connCount > 0 || userCount > 0 {
		if s.nodeLog != nil {
			s.nodeLog.Debug(fmt.Sprintf("tracker: %d conns, %d users online", connCount, userCount))
		} else {
			nlog.TrackerStats(connCount, userCount)
		}
	}
	return true
}

func meterRole(config *model.NodeSpec) string {
	switch {
	case config.IsRelayEntry():
		return "entry"
	case config.IsRelayLanding():
		return "landing"
	default:
		return "direct"
	}
}

func (s *Service) setMeterRole(ctx context.Context, next *model.NodeSpec) error {
	role := meterRole(next)
	if s.meterRole != "" && s.meterRole != role {
		// Reload can keep old connections alive. Fully stop the old runtime so
		// every byte up to and including teardown has one provable role.
		s.stopKernel()
		if _, _, err := s.collectTraffic(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.meterRole == "entry" && s.relayReadFailed.Load() {
			return errors.New("旧前置流量明细读取失败")
		}
		if err := s.persistPending(); err != nil {
			return err
		}
	}
	s.tracker.SetEntryRuntime(role == "entry")
	s.meterRole = role
	s.meterSwitchPending = false
	return nil
}

// collectTraffic 采样并同步落盘；用于角色切换、退出排空及直接测试调用。
func (s *Service) collectTraffic(ctx context.Context) (connCount, userCount int, err error) {
	connCount, userCount, err = s.collectTrafficSample(ctx)
	if err != nil {
		return 0, 0, err
	}
	if persistErr := s.persistPending(); persistErr == nil {
		s.retireConfirmedIfPersisted()
	}
	return connCount, userCount, nil
}

// collectTrafficSample 只在内存中采样内核计数并通知后台合并落盘，避免每秒主循环阻塞于加密与 fsync。
func (s *Service) collectTrafficSample(ctx context.Context) (connCount, userCount int, err error) {
	defer func() { s.meterReadFailed.Store(err != nil) }()
	var traffic map[int][2]int64
	ids, compact := s.userUsageDemand()
	now := time.Now()
	s.usageBatch = nil
	if compact && !s.usageMode {
		s.tracker.ProcessConnectionCounts(nil, nil)
		s.tracker.ProcessIPConnectionCounts(nil)
		s.tracker.ProcessRelayAlive(nil)
	}
	s.usageMode = compact
	if compact {
		detailIDs := ids
		if len(ids) > 0 && !s.usageDetailsDue() {
			detailIDs = nil
		}
		sample := s.kernel.(kernel.UsageReader).ReadUserUsage(ctx, detailIDs)
		connCount = sample.Connections
		traffic = sample.Traffic.Users
		s.relayReadFailed.Store(false)
		s.tracker.ProcessSummary(traffic, sample.OnlineUsers, connCount)
		s.tracker.ProcessRelay(sample.Traffic.Relay)
		s.tracker.ProcessRelayUser(sample.Traffic.RelayUsers)
		s.sampleRequestedUsage(ids, sample, now)
	} else {
		var aliveIPs map[int]map[string]bool
		traffic, aliveIPs, connCount, err = s.kernel.GetUserTraffic(ctx)
		if err != nil {
			s.userSpeed = userSpeedSampler{maxGap: s.userSpeed.maxGap}
			return 0, 0, err
		}
		s.userSpeed.sample(traffic, now)
		s.updateAutoSpeed(now)
		s.tracker.Process(traffic, aliveIPs, connCount)
		s.trackRelayTraffic(ctx)
		s.trackRelayAlive(ctx)
		s.trackConnectionCounts(ctx)
	}
	s.retireConfirmedIfPersisted()
	if s.pendingStore != nil && s.persistWake != nil {
		s.reportMu.Lock()
		dirty := !s.pendingPersisted || s.tracker.PendingRevision() != s.persistedRevision || s.meterWriteFailed.Load()
		s.reportMu.Unlock()
		if dirty {
			select {
			case s.persistWake <- struct{}{}:
			default:
			}
		}
	}
	return connCount, len(traffic), nil
}

func (s *Service) retireConfirmedIfPersisted() {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.retryReport != nil {
		return
	}
	if s.pendingStore != nil && (!s.pendingPersisted || s.tracker.PendingRevision() != s.persistedRevision) {
		return
	}
	if retire, ok := s.kernel.(kernel.TrafficRetirer); ok {
		s.tracker.RetireConfirmed(retire.RetireTraffic)
	}
}

func (s *Service) runPendingPersister(ctx context.Context) {
	if s.pendingStore == nil {
		<-ctx.Done()
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.persistWake:
		}
		// Coalesce 1-second samples into periodic background writes off the main loop.
		// Outbound report batches always persist synchronously before network send.
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		_ = s.persistPending()
	}
}

// pushReportAsync 在后台发送报告，避免慢 HTTP 阻塞主循环；同一时间只允许一个推送。
func (s *Service) pushReportAsync() {
	if !s.sink.SupportsReporting() {
		return
	}
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	if s.pushClosing {
		return
	}
	if !s.pushActive.CompareAndSwap(false, true) {
		s.logger().Debug("push already in progress, skipping")
		return
	}
	if s.pushBackoff.shouldSkip() {
		s.logger().Debug("skipping report due to backoff")
		s.pushActive.Store(false)
		return
	}

	// Assemble batch in memory without blocking the main event loop on disk fsync;
	// sendReportContext persists s.retryReport synchronously on the worker goroutine before sending.
	batch := s.takeReportBatchWithPersist(false)
	if batch == nil {
		s.pushActive.Store(false)
		return
	}
	s.pushWG.Add(1)

	go func() {
		defer s.pushWG.Done()
		defer s.pushActive.Store(false)
		if err := s.sendReport(batch); err != nil {
			s.rememberFailedReport(batch)
			s.pushBackoff.onFailure()
			return
		}
		s.forgetCompletedReport(batch)
		s.pushBackoff.onSuccess()
		nlog.ReportPushed(len(batch.payload.Traffic))
	}()
}

// finalReportBudget 是退出时最后上报的总时限，需小于服务管理器 150 秒的停止等待。
// 时限内仍未成功的数据已经写入磁盘，下次启动继续上报。
var finalReportBudget = 90 * time.Second

// finalReportRetryDelays 是最后上报失败后的等待间隔，用于跨过面板短暂重启等情况。
var finalReportRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

// pushReportSync 等待在途报告并补采停止后的累计计数，先重试旧批次再刷出最后增量。
func (s *Service) pushReportSync() {
	if !s.sink.SupportsReporting() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), finalReportBudget)
	defer cancel()
	// 退出期限从等待在途请求开始，不能等完请求后重新计时。
	defer func() {
		_ = s.persistPending()
		if err := s.pendingStore.compact(); err != nil {
			s.logger().Warn("failed to compact pending traffic on shutdown", "error", err)
		}
	}()
	s.pushMu.Lock()
	s.pushClosing = true
	s.pushMu.Unlock()
	finished := make(chan struct{})
	go func() {
		s.pushWG.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
		s.logger().Warn("in-flight report exceeded shutdown budget; pending traffic saved")
		return
	}

	// 不调用 trackAndEnforce，避免退出采样把已经停止的内核重新启动。
	if _, _, err := s.collectTraffic(ctx); err != nil {
		s.logger().Warn("failed to collect final traffic", "error", err)
	}

	s.reportMu.Lock()
	hasRetry := s.retryReport != nil
	hasDeferred := s.deferredLegacy != nil
	s.reportMu.Unlock()
	batchCount := 1
	if hasRetry {
		batchCount++
	}
	if hasDeferred {
		batchCount++
	}
	for range batchCount {
		if ctx.Err() != nil {
			return
		}
		batch := s.takeReportBatch()
		if batch == nil {
			return
		}
		if !s.pushFinalBatch(ctx, batch) {
			return
		}
	}
}

// pushFinalBatch 在总时限内重试同一批次；返回 false 表示放弃，批次保留在磁盘上。
func (s *Service) pushFinalBatch(ctx context.Context, batch *reportBatch) bool {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		err := s.sendReportContext(ctx, batch)
		if err == nil {
			s.forgetCompletedReport(batch)
			return true
		}
		s.rememberFailedReport(batch)
		deadline, _ := ctx.Deadline()
		if attempt >= len(finalReportRetryDelays) || time.Now().Add(finalReportRetryDelays[attempt]).After(deadline) {
			return false
		}
		s.logger().Debug("retrying final traffic report", "attempt", attempt+1)
		timer := time.NewTimer(finalReportRetryDelays[attempt])
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}

// takeReportBatch 优先返回失败批次。新产生的数据留在 tracker 中，直到旧批次成功，
// 因而重试不会在同一 ID 下混入已经接受过的新流量。
// 新批次在发出前先连同编号写入磁盘：即使发送成功后进程立即退出，重启后
// 原样重发的批次也会被面板按编号去重。
func (s *Service) takeReportBatch() *reportBatch {
	return s.takeReportBatchWithPersist(true)
}

func (s *Service) takeReportBatchWithPersist(persistNow bool) *reportBatch {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.retryReport == nil && s.deferredLegacy != nil {
		s.retryReport = restoredReport(s.deferredLegacy)
		s.deferredLegacy = nil
		if persistNow {
			_ = s.persistBatchLocked(s.retryReport)
		}
	}
	if s.retryReport != nil {
		return s.retryReport
	}
	// Heartbeats and telemetry have their own channel. Only new accounting data
	// needs a durable batch; existing retries above always retain their identity.
	events := s.collectLimitEvents()
	if !s.tracker.HasPendingTraffic() && len(events) == 0 {
		return nil
	}

	// Flush transfers ownership of the pending maps; a retry keeps these exact counters.
	reportID := s.nextReportIDLocked()
	direct, entry := s.tracker.FlushScopedTraffic()
	batch := &reportBatch{id: reportID, payload: controlplane.ReportPayload{
		ReportID: reportID, ScopedTraffic: true, DirectTraffic: direct, EntryTraffic: entry,
		Traffic: tracker.TotalTraffic(direct, entry), RelayTraffic: s.tracker.FlushRelayTraffic(),
		RelayUserTraffic: s.tracker.FlushRelayUserTraffic(), LimitEvents: events,
	}}
	// 在发出请求前登记批次，期间的采样保存必须包含这个未确认批次。
	s.retryReport = batch
	if persistNow {
		_ = s.persistBatchLocked(batch)
	}
	return batch
}

// restorePendingReports 读取上次运行保存的数据：未确认批次作为待重试批次原样重发，
// 尚未组成批次的流量并入本次累计。
func restoredReport(batch *pendingBatch) *reportBatch {
	return &reportBatch{id: batch.ID, payload: controlplane.ReportPayload{
		ReportID: batch.ID, ScopedTraffic: batch.Scoped, DirectTraffic: batch.Direct, EntryTraffic: batch.Entry,
		Traffic: batch.aggregate(), RelayTraffic: batch.Relay, RelayUserTraffic: batch.RelayUser, LimitEvents: batch.LimitEvents,
	}}
}

func (s *Service) restorePendingReports() {
	if s.pendingStore == nil {
		return
	}
	batch, deferred, pending, err := s.pendingStore.loadQueue()
	if err != nil {
		s.logger().Error("failed to restore pending traffic", "error", err)
		return
	}
	if !pending.Scoped && !pending.empty() {
		// These bytes predate classification. Seal them by themselves so fresh
		// traffic can accumulate safely even while the older batch awaits an ACK.
		legacy := &pendingBatch{ID: s.nextReportIDLocked(), pendingTraffic: pending}
		if batch == nil {
			batch = legacy
		} else {
			deferred = legacy
		}
		pending = pendingTraffic{}
	}
	if deferred != nil || batch != nil && !batch.Scoped && !batch.pendingTraffic.empty() {
		s.logger().Warn("发现旧版未区分角色的待报流量，保留独立批次；切换到要求分类上报的面板前须先排空或核对历史账本")
	}
	s.deferredLegacy = deferred
	if batch != nil {
		s.retryReport = restoredReport(batch)
	}
	if len(pending.Direct) > 0 || len(pending.Entry) > 0 {
		s.tracker.RestoreScopedTraffic(pending.Direct, pending.Entry)
	}
	if len(pending.Relay) > 0 {
		s.tracker.RestoreRelayTraffic(pending.Relay)
	}
	if len(pending.RelayUser) > 0 {
		s.tracker.RestoreRelayUserTraffic(pending.RelayUser)
	}
	if batch != nil || !pending.empty() {
		users := len(pending.Direct) + len(pending.Entry)
		if batch != nil {
			users += len(s.retryReport.payload.Traffic)
		}
		s.logger().Info("restored pending traffic from previous run", "has_batch", batch != nil, "user_entries", users)
	}
}

// persistPending 保存当前待重试批次和尚未刷出的流量。
func (s *Service) persistPending() error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	return s.persistBatchLocked(s.retryReport)
}

// persistBatch 保存指定批次和尚未刷出的流量；batch 为 nil 表示没有待确认批次。
// 调用方持有 reportMu，批次变更、快照和落盘不能交错，否则旧快照会覆盖新状态。
func (s *Service) persistBatchLocked(batch *reportBatch) error {
	if s.pendingStore == nil {
		return nil
	}
	revision := s.tracker.PendingRevision()
	if s.pendingPersisted && revision == s.persistedRevision && batch == s.persistedBatch {
		return nil
	}
	var saved *pendingBatch
	if batch != nil {
		if batch.stored == nil {
			batch.stored = &pendingBatch{ID: batch.id, LimitEvents: batch.payload.LimitEvents, pendingTraffic: pendingTraffic{
				Scoped:    batch.payload.ScopedTraffic,
				Direct:    batch.payload.DirectTraffic,
				Entry:     batch.payload.EntryTraffic,
				Relay:     batch.payload.RelayTraffic,
				RelayUser: batch.payload.RelayUserTraffic,
			}}
			if !batch.payload.ScopedTraffic {
				batch.stored.Traffic = batch.payload.Traffic
			}
		}
		saved = batch.stored
	}
	direct, entry, relay, relayUser := s.tracker.ScopedPendingSnapshot()
	pending := pendingTraffic{Scoped: true, Direct: direct, Entry: entry, Relay: relay, RelayUser: relayUser}
	err := s.pendingStore.saveQueue(saved, s.deferredLegacy, pending)
	s.meterWriteFailed.Store(err != nil)
	s.failures.Report(s.logger(), "保存待报流量失败", err)
	if err != nil {
		return err
	}
	s.persistedBatch, s.persistedRevision, s.pendingPersisted = batch, revision, true
	return nil
}

// 落盘失败时保留原编号并暂停发送，避免面板收到后重启却用新编号再报一次。
func (s *Service) sendReport(batch *reportBatch) error {
	return s.sendReportContext(context.Background(), batch)
}

func (s *Service) sendReportContext(ctx context.Context, batch *reportBatch) (err error) {
	defer func() { s.meterReportFailed.Store(err != nil) }()
	if err := s.persistPending(); err != nil {
		return fmt.Errorf("save report before sending: %w", err)
	}
	defer func() { s.failures.Report(s.logger(), "上报流量失败", err) }()
	return s.sink.Report(ctx, batch.payload)
}

// collectLimitEvents 取出本周期的连接超限统计并转成上报格式。
// 快照即清零，所以只能在组装批次时调用一次；上报失败时批次会整体重试，
// 事件跟着批次走，不会丢。
func (s *Service) collectLimitEvents() []panel.LimitEvent {
	stats := s.limiter.SnapshotLimitEvents()
	if len(stats) == 0 {
		return nil
	}
	events := make([]panel.LimitEvent, 0, len(stats))
	for userID, stat := range stats {
		if stat.SpeedHits > 0 {
			events = append(events, panel.LimitEvent{UserID: userID, Kind: "speed", Limit: stat.SpeedLimit,
				Count: stat.SpeedHits, OccurredAt: stat.SpeedFirst, LastAt: stat.SpeedLast})
		}
		if stat.ConnHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindConcurrent,
				Limit:    stat.ConnLimit,
				Observed: stat.PeakConn,
				Count:    stat.ConnHits,
				Snapshot: stat.ConnSnapshot,
			})
		}
		if stat.RateHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindRate,
				Limit:    stat.RateLimit,
				Count:    stat.RateHits,
				Snapshot: stat.RateSnapshot,
			})
		}
		if stat.DeviceHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindDevice,
				Limit:    stat.DeviceLimit,
				Observed: stat.PeakDevices,
				Count:    stat.DeviceHits,
				IPs:      stat.DeviceIPs,
				Snapshot: stat.DeviceSnapshot,
			})
		}
	}
	// 用户 ID 顺序固定，便于面板日志和重试比对。
	sort.Slice(events, func(i, j int) bool {
		if events[i].UserID != events[j].UserID {
			return events[i].UserID < events[j].UserID
		}
		return events[i].Kind < events[j].Kind
	})
	return events
}

// trackRelayTraffic 从入口内部出站采集按逻辑节点统计的中转流量；不支持该能力的内核跳过。
func (s *Service) trackRelayTraffic(ctx context.Context) {
	// 内核可能仍在结算上一个中转配置，不能只按当前节点角色过滤。
	reader, ok := s.kernel.(kernel.RelayTrafficReader)
	if !ok {
		return
	}
	relay, err := reader.GetRelayTraffic(ctx)
	if err != nil {
		s.relayReadFailed.Store(true)
		s.failures.Report(s.logger(), "get relay traffic failed", err)
		return
	}
	s.tracker.ProcessRelay(relay)
	s.failures.Report(s.logger(), "get relay traffic failed", nil)

	userReader, ok := s.kernel.(kernel.RelayUserTrafficReader)
	if !ok {
		return
	}
	relayUser, err := userReader.GetRelayUserTraffic(ctx)
	if err != nil {
		s.relayReadFailed.Store(true)
		s.failures.Report(s.logger(), "get per-user relay traffic failed", err)
		return
	}
	s.relayReadFailed.Store(false)
	s.tracker.ProcessRelayUser(relayUser)
	s.failures.Report(s.logger(), "get per-user relay traffic failed", nil)
}

// trackRelayAlive 采样中转入口按实际出网节点拆分的在线来源；不支持该能力的内核跳过。
func (s *Service) trackRelayAlive(ctx context.Context) {
	reader, ok := s.kernel.(kernel.RelayUserAliveReader)
	if !ok {
		return
	}
	alive, err := reader.GetRelayUserAlive(ctx)
	if err != nil {
		s.failures.Report(s.logger(), "get per-node relay alive failed", err)
		return
	}
	s.tracker.ProcessRelayAlive(alive)
	s.failures.Report(s.logger(), "get per-node relay alive failed", nil)
}

// trackConnectionCounts 采集内核真实连接数；内核不支持时不使用在线来源数代替。
func (s *Service) trackConnectionCounts(ctx context.Context) {
	var ipCounts map[int]map[string]int
	if reader, ok := s.kernel.(kernel.IPConnectionSnapshotReader); ok {
		var err error
		ipCounts, err = reader.GetIPConnectionSnapshot(ctx)
		s.failures.Report(s.logger(), "get IP connection snapshot failed", err)
		if err != nil {
			ipCounts = nil
		}
	}
	s.tracker.ProcessIPConnectionCounts(ipCounts)
	reader, ok := s.kernel.(kernel.ConnectionSnapshotReader)
	if !ok {
		return
	}
	users, relay, err := reader.GetConnectionSnapshot(ctx)
	s.failures.Report(s.logger(), "get connection snapshot failed", err)
	if err != nil {
		s.tracker.ProcessConnectionCounts(nil, nil)
		return
	}
	s.tracker.ProcessConnectionCounts(users, relay)
}

func (s *Service) nextReportIDLocked() string {
	seq := s.reportSeq.Add(1)
	if s.reportBoot == "" {
		s.reportBoot = newReportBootID()
	}
	return fmt.Sprintf("%s-%d", s.reportBoot, seq)
}

func (s *Service) rememberFailedReport(batch *reportBatch) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	s.retryReport = batch
	// 顺带更新磁盘上的累计流量，缩小进程被强制结束时的损失。
	_ = s.persistBatchLocked(batch)
}

func (s *Service) forgetCompletedReport(batch *reportBatch) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.retryReport == batch {
		// 删除磁盘批次失败时继续保留同一编号，不能用新批次覆盖旧的确认状态。
		if err := s.persistBatchLocked(nil); err != nil {
			return
		}
		s.retryReport = nil
	}
}

func cloneTraffic(src map[int][2]int64) map[int][2]int64 {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[int][2]int64, len(src))
	for uid, value := range src {
		dst[uid] = value
	}
	return dst
}

// buildMetrics aggregates node-level metrics to be reported to the panel.
// This includes active connections, per-core CPU, GC stats, API call stats,
// WebSocket status, and limiter hit counts.
func (s *Service) buildMetrics(status monitor.Status) map[string]interface{} {
	s.metricsMu.RLock()
	lastUsers := s.lastUsers
	wsClient := s.wsClient
	s.metricsMu.RUnlock()

	m := make(map[string]interface{})
	if notice := s.firewallNotice.Load(); notice != nil {
		m["firewall_warning"] = *notice
	}
	if results := s.scheduler.Snapshot(); len(results) > 0 {
		m["scheduling_probes"] = results
	}

	m["uptime"] = status.Uptime
	m["goroutines"] = status.Goroutines

	// Active connections (last measured during tracker.Process()).
	m["active_connections"] = s.tracker.ActiveConnections()
	m["total_connections"] = s.tracker.TotalConnections()
	m["active_users"] = s.tracker.OnlineCount()
	m["total_users"] = len(lastUsers)

	// Speed
	m["inbound_speed"] = s.tracker.InboundSpeed()
	m["outbound_speed"] = s.tracker.OutboundSpeed()

	// Per-core CPU usage (if available).
	if !status.HostSkipped && len(status.CPUPerCore) > 0 {
		m["cpu_per_core"] = status.CPUPerCore
	}

	if !status.HostSkipped {
		m["load"] = map[string]interface{}{
			"load1":  status.Load1,
			"load5":  status.Load5,
			"load15": status.Load15,
		}
	}

	// Speed Limiter metrics
	m["speed_limiter"] = map[string]interface{}{
		"has_limits":    s.speedTracker.HasLimits(),
		"limited_users": s.speedTracker.LimitedUserCount(),
	}

	// GC metrics.
	m["gc"] = map[string]interface{}{
		"num_gc":        status.NumGC,
		"last_pause_ms": status.LastPauseMS,
	}

	// API metrics.
	api := s.source.Metrics()
	m["api"] = map[string]interface{}{
		"success": api.Success,
		"failure": api.Failure,
	}

	// WebSocket status.
	wsEnabled := wsClient != nil
	wsConnected := wsEnabled && wsClient.IsConnected()
	m["ws"] = map[string]interface{}{
		"enabled":   wsEnabled,
		"connected": wsConnected,
	}

	// Limiter metrics.
	lm := s.limiter.SnapshotMetrics()
	m["limits"] = map[string]interface{}{
		"device_limit_events": lm.DeviceLimitEvents,
		"conn_limit_events":   lm.ConnLimitEvents,
		"speed_limited_users": s.speedTracker.LimitedUserCount(),
	}

	return m
}

func (s *Service) applySchedulingTargets(cfg *model.NodeSpec) {
	if cfg != nil && s.scheduler != nil {
		s.scheduler.Update(cfg.SchedulingTargets)
	}
}

// applyDeviceIPExclude 更新当前实例的前置服务器名单，不影响同进程其他节点。
// 名单内来源只豁免设备计数，PROXY 信任由独立名单决定。
func (s *Service) applyDeviceIPExclude(cfg *model.NodeSpec) {
	setter, ok := s.kernel.(interface {
		SetDeviceIPExclude([]string) ([]string, bool)
	})
	if !ok {
		return
	}
	invalid, changed := setter.SetDeviceIPExclude(cfg.DeviceIPExclude)
	if len(invalid) > 0 {
		s.logger().Warn("device ip exclude list has invalid entries, skipped", "entries", invalid)
	}
	if changed {
		if cfg.AccessPolicyVersion > 0 && s.deviceGate != nil {
			s.deviceGate.RetireExcluded(cfg.DeviceIPExclude)
		}
		s.logger().Info("device ip exclude list updated", "entries", len(cfg.DeviceIPExclude)-len(invalid))
	}
}

// computeConfigHash returns a deterministic hash of the node config.
// It uses JSON marshaling to ensure all fields are captured, ensuring that
// any configuration change correctly triggers a kernel reload.
func computeConfigHash(cfg *model.NodeSpec) string {
	if cfg == nil {
		return ""
	}
	h := sha256.New()
	// We marshal the entire config to be safe. Node config updates are low-frequency,
	// so the robustness of capturing all fields outweighs the micro-performance of manual hashing.
	data, _ := json.Marshal(cfg)
	if cfg.AccessPolicyVersion > 0 {
		excluded, _ := json.Marshal(cfg.DeviceIPExclude)
		h.Write(excluded)
	}
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// computeUserHash returns a deterministic hash of the user list for change detection.
// Uses direct byte encoding instead of binary.Write to avoid reflection overhead.
func computeUserHash(users []model.UserSpec) string {
	sorted := make([]model.UserSpec, len(users))
	copy(sorted, users)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	h := sha256.New()
	var buf [8]byte
	for _, u := range sorted {
		binary.LittleEndian.PutUint64(buf[:], uint64(u.ID))
		h.Write(buf[:])
		io.WriteString(h, u.UUID)
		binary.LittleEndian.PutUint64(buf[:], uint64(u.SpeedLimit))
		h.Write(buf[:])
		binary.LittleEndian.PutUint64(buf[:], uint64(u.DeviceLimit))
		h.Write(buf[:])
		binary.LittleEndian.PutUint64(buf[:], uint64(u.ConnLimit))
		h.Write(buf[:])
		binary.LittleEndian.PutUint64(buf[:], uint64(u.ConnRateLimit))
		h.Write(buf[:])
		data, _ := json.Marshal(u.AutoSpeedLimit)
		h.Write(data)
		io.WriteString(h, u.RelayRoutesKey())
		if u.WireGuard != nil {
			data, _ := json.Marshal(u.WireGuard)
			h.Write(data)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ─── Runtime validation ─────────────────────────────────────────────────

func validateNodeRuntime(cfg *config.Config, kcfgSupported []string, spec *model.NodeSpec, tls kernel.TLSCert) error {
	if spec == nil {
		return fmt.Errorf("node spec is nil")
	}
	if !containsString(kcfgSupported, spec.Protocol) {
		return fmt.Errorf("protocol %q is not supported by kernel %q", spec.Protocol, cfgKernelType(cfg))
	}
	var kcfg config.KernelConfig
	if cfg != nil {
		kcfg = cfg.Kernel
	}
	if _, err := config.ResolveKernelLogLevel(kcfg.LogLevel, spec.KernelLogLevel); err != nil {
		return err
	}
	if err := model.ValidateNodeSpec(spec, kcfg); err != nil {
		return err
	}
	if err := validateTLSRequirements(spec, tls, cfgKernelType(cfg)); err != nil {
		return err
	}
	if err := validateRuntimeCertConfig(spec); err != nil {
		return err
	}
	return nil
}

func validateTLSRequirements(spec *model.NodeSpec, tls kernel.TLSCert, kernelType string) error {
	needsCert := false
	switch spec.Protocol {
	case "hysteria", "hysteria2", "tuic", "anytls":
		needsCert = true
	case "trojan":
		if spec.TLS != 2 {
			needsCert = true
		}
	}
	if needsCert && !hasUsableTLSConfig(spec, tls) {
		return fmt.Errorf("protocol %q requires TLS certificate files", spec.Protocol)
	}
	if spec.TLS == 2 {
		if err := validateRealityRequirements(spec, kernelType); err != nil {
			return err
		}
	}
	return nil
}

func hasUsableTLSConfig(spec *model.NodeSpec, tls kernel.TLSCert) bool {
	if tls.HasCert() {
		return true
	}
	if spec == nil || spec.CertConfig == nil {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(spec.CertConfig.CertMode))
	switch mode {
	case "self":
		return true
	case "content":
		return strings.TrimSpace(spec.CertConfig.CertContent) != "" && strings.TrimSpace(spec.CertConfig.KeyContent) != ""
	case "file":
		return strings.TrimSpace(spec.CertConfig.CertFile) != "" && strings.TrimSpace(spec.CertConfig.KeyFile) != ""
	case "http":
		return strings.TrimSpace(spec.CertConfig.Domain) != ""
	case "dns":
		return strings.TrimSpace(spec.CertConfig.Domain) != "" && strings.TrimSpace(spec.CertConfig.DNSProvider) != ""
	default:
		return false
	}
}

func validateRuntimeCertConfig(spec *model.NodeSpec) error {
	if spec == nil || spec.CertConfig == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(spec.CertConfig.CertMode))
	if mode != "dns" {
		return nil
	}
	provider := strings.TrimSpace(spec.CertConfig.DNSProvider)
	if provider == "" {
		return fmt.Errorf("dns cert mode requires cert_config.dns_provider")
	}
	if _, ok := dnsproviders.Get(provider); !ok {
		return fmt.Errorf("unsupported cert_config.dns_provider %q (supported: %s)", provider, strings.Join(dnsproviders.CanonicalNames(), ", "))
	}
	return nil
}

func validateRealityRequirements(spec *model.NodeSpec, _ string) error {
	if spec.TLSSettings == nil {
		return fmt.Errorf("reality tls requires tls_settings")
	}
	privateKey := strings.TrimSpace(stringValue(spec.TLSSettings["private_key"]))
	serverName := strings.TrimSpace(stringValue(spec.TLSSettings["server_name"]))
	dest := strings.TrimSpace(stringValue(spec.TLSSettings["dest"]))
	if privateKey == "" {
		return fmt.Errorf("reality tls requires tls_settings.private_key")
	}
	if serverName == "" && dest == "" {
		return fmt.Errorf("reality tls requires tls_settings.server_name or tls_settings.dest")
	}
	return nil
}

func cfgKernelType(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(cfg.Kernel.Type))
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func stringValue(v any) string {
	switch value := v.(type) {
	case string:
		return value
	default:
		return ""
	}
}
