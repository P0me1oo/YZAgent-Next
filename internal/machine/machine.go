// Package machine implements the machine-mode orchestrator that dynamically
// discovers nodes from the panel's machine API and manages their lifecycles.
package machine

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/agentcli"
	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/portforward"
	"github.com/P0me1oo/YZ-Agent/internal/realityscan"
	"github.com/P0me1oo/YZ-Agent/internal/service"
)

// nodeHandle tracks a running node service.
type nodeHandle struct {
	proxyWarning     func() string
	triggerTelemetry func()
	cancel           context.CancelFunc
	protect          context.CancelFunc
	done             chan struct{}
	mailbox          *controlplane.NodeMailbox
	kernel           string // actual runtime kernel after transport compatibility resolution
	configuredKernel string // panel-selected kernel used to detect selection changes
}

// Orchestrator manages all nodes bound to a panel machine. It:
//   - discovers nodes via POST /machine/nodes
//   - starts / stops Service instances as nodes are added / removed
//   - maintains a shared WS connection that demuxes events by node_id
//   - coordinates machine-level handshake, control, forwarding, and traffic
type nodesPushJob struct {
	payload *panel.MachineNodesResponse
	ws      *panel.WSClient
	gen     uint64
}

type Orchestrator struct {
	failures     nlog.Failures
	agentVersion string
	bootID       string
	cfg          *config.Config
	firewall     firewall.Controller
	client       *panel.Client // machine-level client (no node_id)

	mu                 sync.Mutex
	nodes              map[int]*nodeHandle // node_id -> handle
	trafficMeter       *machinetraffic.Meter
	trafficBlocked     atomic.Bool
	trafficEnabled     atomic.Bool
	trafficDecisionMu  sync.Mutex
	controlWake        chan struct{}
	controlPushCh      chan *panel.ControlPushPayload
	reportWake         chan struct{}
	reportIntervalCh   chan time.Duration
	forwardingWake     chan struct{}
	forwardingSyncWake chan struct{}
	forwardingPushCh   chan portforward.Policy
	trafficSyncWake    chan struct{}
	trafficPushCh      chan *machinetraffic.Policy
	trafficGeneration  atomic.Uint64

	// Per-node mailbox keyed by node_id. Shared WS events are aggregated here
	// and each node service drains the latest state when ready.
	eventsMu  sync.RWMutex
	mailboxes map[int]*controlplane.NodeMailbox
	statuses  map[int]chan<- controlplane.StatusChange

	// Shared WS client (nil when WS is disabled).
	ws                    *panel.WSClient
	wsCancel              context.CancelFunc
	wsMu                  sync.RWMutex
	wsURL                 string
	wsDiscovering         atomic.Bool
	stateActive           atomic.Bool
	reportPending         atomic.Bool
	rediscoverMu          sync.Mutex
	rediscoverActive      atomic.Bool
	rediscoverPending     atomic.Bool
	pendingNodesPush      atomic.Pointer[nodesPushJob]
	nodesPushRunning      atomic.Bool
	discoverySocket       atomic.Pointer[panel.WSClient]
	discoveryVersion      atomic.Uint64
	lastDiscovery         atomic.Int64
	initialDiscoveryFresh atomic.Bool

	// runCtx is stored from Run() so that onWSEvent can trigger rediscover
	// for sync.nodes events without blocking the main loop.
	runCtx     context.Context
	jobsMu     sync.Mutex
	jobs       sync.WaitGroup
	jobsClosed bool

	pullInterval time.Duration

	statusMu      sync.Mutex
	nodeStatuses  map[int]service.RuntimeStatus
	statusHandler func(service.RuntimeStatus)
}

// New creates a machine orchestrator from the given config.
func New(cfg *config.Config) *Orchestrator {
	config.BindPrivacy(cfg)
	panelCfg := config.PanelConfig{
		URL:       cfg.Panel.URL,
		Token:     cfg.Machine.Token,
		MachineID: cfg.Machine.MachineID,
	}
	o := &Orchestrator{
		cfg:                cfg,
		forwardingWake:     make(chan struct{}, 1),
		forwardingSyncWake: make(chan struct{}, 1),
		forwardingPushCh:   make(chan portforward.Policy, 1),
		trafficSyncWake:    make(chan struct{}, 1),
		trafficPushCh:      make(chan *machinetraffic.Policy, 1),
		controlWake:        make(chan struct{}, 1),
		controlPushCh:      make(chan *panel.ControlPushPayload, 1),
		reportWake:         make(chan struct{}, 1),
		reportIntervalCh:   make(chan time.Duration, 1),
		client:             panel.NewClient(panelCfg),
		nodes:              make(map[int]*nodeHandle),
		mailboxes:          make(map[int]*controlplane.NodeMailbox),
		statuses:           make(map[int]chan<- controlplane.StatusChange),
		nodeStatuses:       make(map[int]service.RuntimeStatus),
	}
	o.client.SetWebSocketProvider(o.currentWebSocket)
	o.client.EnableMachineReport(o.wakeMachineReport)
	o.client.SetReportIntervalHandler(func(d time.Duration) {
		select {
		case <-o.reportIntervalCh:
		default:
		}
		select {
		case o.reportIntervalCh <- d:
		default:
		}
	})
	return o
}

func (o *Orchestrator) logger() *nlog.NodeLog {
	if o.cfg == nil {
		return nlog.Core()
	}
	return nlog.Scoped(o.cfg.LogScope(), 0, "agent")
}

// Client returns the shared machine-level panel client.
func (o *Orchestrator) Client() *panel.Client {
	return o.client
}

// SetStatusHandler reports the aggregate state of all managed nodes.
func (o *Orchestrator) SetStatusHandler(handler func(service.RuntimeStatus)) {
	o.statusHandler = handler
}

func (o *Orchestrator) SetFirewallController(controller firewall.Controller) { o.firewall = controller }

func (o *Orchestrator) SetBindingDeletionHandler(handle func(binding.Confirmation)) {
	o.client.SetBindingDeletionHandler(handle)
}

func (o *Orchestrator) SetAgentRuntime(version, bootID string) {
	o.agentVersion, o.bootID = version, bootID
}

const (
	machineAddressInterval = 5 * time.Minute
)

func wsHandshakeDelay(attempt int) time.Duration {
	switch attempt {
	case 0:
		return 10 * time.Second
	case 1:
		return 20 * time.Second
	default:
		return 60 * time.Second
	}
}

// addressLoop 定期分别经 IPv4、IPv6 连接面板。控制请求只走系统默认的地址族，
// 双栈服务器上面板只能看到其中一个公网地址，另一个靠这里补报。
func (o *Orchestrator) addressLoop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for _, network := range []string{"tcp4", "tcp6"} {
			_, err := o.client.ReportMachineAddress(ctx, network)
			if err != nil && ctx.Err() == nil {
				// 服务器没有某一种地址族的公网出口时，这一路每次都会失败，只在调试日志里记录。
				o.logger().Debug("machine address report failed", "network", network, "error", err)
			}
		}
		timer.Reset(machineAddressInterval)
	}
}

func (o *Orchestrator) controlLoop(ctx context.Context) {
	key := agentcli.RemoteKey(o.cfg.Panel.URL, o.cfg.Machine.MachineID)
	scanner := realityscan.NewRunner()
	scanner.SetDoneHandler(func() {
		select {
		case o.controlWake <- struct{}{}:
		default:
		}
	})
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()
	registered := false
	var reportedOpKey string
	var reportedScanKey string
	opReportKey := func(op *panel.MachineOperation) string {
		if op == nil {
			return ""
		}
		return op.ID + ":" + op.Status + ":" + op.Error + ":" + op.Result
	}
	scanReportKey := func(rep *realityscan.Report) string {
		if rep == nil {
			return ""
		}
		return rep.ID + ":" + rep.Status + ":" + rep.Error
	}
	drainTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	scheduleNext := func(active bool) {
		drainTimer()
		if active {
			timer.Reset(2 * time.Second)
			return
		}
		if !registered {
			timer.Reset(5 * time.Second)
			return
		}
		if ws := o.currentWebSocket(); ws != nil && ws.IsConnected() {
			return
		}
		timer.Reset(5 * time.Second)
	}
	hasPendingWork := func(op *panel.MachineOperation, scan *realityscan.Report) (running bool, unreported bool) {
		if op != nil {
			if op.Status == "running" {
				running = true
			} else if opReportKey(op) != reportedOpKey {
				unreported = true
			}
		}
		if scan != nil {
			if scan.Status == "running" {
				running = true
			} else if scanReportKey(scan) != reportedScanKey {
				unreported = true
			}
		}
		return running, unreported
	}
	doExchange := func() bool {
		opReport := agentcli.RemoteResult(key)
		scanReport := scanner.Snapshot()
		command, scan, err := o.client.ExchangeMachineControlCapabilities(ctx, o.agentVersion, o.bootID, agentcli.RemoteCapabilities(), opReport, scanReport)
		select {
		case <-ctx.Done():
			return false
		default:
		}
		o.failures.Report(o.logger(), "machine control exchange failed", err)
		if err == nil {
			registered = true
			reportedOpKey = opReportKey(opReport)
			reportedScanKey = scanReportKey(scanReport)
			if command != nil {
				o.failures.Report(o.logger(), "machine operation could not start", agentcli.StartRemote(key, *command))
			}
			scanner.Accept(ctx, scan)
		} else {
			drainTimer()
			timer.Reset(5 * time.Second)
			return true
		}
		afterOp := agentcli.RemoteResult(key)
		afterScan := scanner.Snapshot()
		running, unreported := hasPendingWork(afterOp, afterScan)
		if unreported {
			drainTimer()
			timer.Reset(0)
			return true
		}
		scheduleNext(command != nil || scan != nil || running)
		return true
	}
	if !doExchange() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case push := <-o.controlPushCh:
			if push == nil {
				continue
			}
			o.client.ApplyControlPush(push)
			if push.Command != nil {
				o.failures.Report(o.logger(), "machine operation could not start", agentcli.StartRemote(key, *push.Command))
			}
			prevScan := scanner.Snapshot()
			hasUnreportedFinishedScan := prevScan != nil && prevScan.Status != "running" && scanReportKey(prevScan) != reportedScanKey
			if push.RealityScan != nil || !hasUnreportedFinishedScan {
				scanner.Accept(ctx, push.RealityScan)
			}
			opReport := agentcli.RemoteResult(key)
			scanReport := scanner.Snapshot()
			running, unreported := hasPendingWork(opReport, scanReport)
			if unreported {
				if !doExchange() {
					return
				}
				continue
			}
			scheduleNext(push.Command != nil || push.RealityScan != nil || running)
		case <-o.controlWake:
			if !doExchange() {
				return
			}
		case <-timer.C:
			if !doExchange() {
				return
			}
		}
	}
}

func (o *Orchestrator) notifyStatus(status service.RuntimeStatus) {
	if o.statusHandler != nil {
		o.statusHandler(status)
	}
}

func (o *Orchestrator) setNodeStatus(nodeID int, status service.RuntimeStatus) {
	o.statusMu.Lock()
	o.nodeStatuses[nodeID] = status
	aggregate := o.aggregateNodeStatusLocked()
	o.statusMu.Unlock()
	o.notifyStatus(aggregate)
}

func (o *Orchestrator) removeNodeStatus(nodeID int) {
	o.statusMu.Lock()
	delete(o.nodeStatuses, nodeID)
	aggregate := o.aggregateNodeStatusLocked()
	o.statusMu.Unlock()
	o.notifyStatus(aggregate)
}

func (o *Orchestrator) hasFailedNodes() bool {
	o.statusMu.Lock()
	defer o.statusMu.Unlock()
	for _, st := range o.nodeStatuses {
		if st == service.RuntimeFailed {
			return true
		}
	}
	return false
}

func (o *Orchestrator) reconcileNodeStatuses(wanted map[int]panel.MachineNode) {
	var ids []int
	for id := range wanted {
		ids = append(ids, id)
	}
	if o.cfg != nil && o.firewall != nil {
		firewall.ExpectNodes(o.firewall, o.cfg.InstanceID, ids)
	}
	o.statusMu.Lock()
	for nodeID := range o.nodeStatuses {
		if _, ok := wanted[nodeID]; !ok {
			delete(o.nodeStatuses, nodeID)
		}
	}
	for nodeID := range wanted {
		if _, ok := o.nodeStatuses[nodeID]; !ok {
			o.nodeStatuses[nodeID] = service.RuntimeStarting
		}
	}
	aggregate := o.aggregateNodeStatusLocked()
	o.statusMu.Unlock()
	o.notifyStatus(aggregate)
}

func (o *Orchestrator) aggregateNodeStatusLocked() service.RuntimeStatus {
	aggregate := service.RuntimeRunning
	for _, nodeStatus := range o.nodeStatuses {
		if nodeStatus == service.RuntimeFailed {
			return service.RuntimeFailed
		}
		if nodeStatus == service.RuntimeStarting || nodeStatus == service.RuntimeStopped {
			aggregate = service.RuntimeStarting
		}
	}
	return aggregate
}

func (o *Orchestrator) runJob(run func()) {
	o.jobsMu.Lock()
	defer o.jobsMu.Unlock()
	if !o.jobsClosed {
		o.jobs.Go(run)
	}
}

func (o *Orchestrator) ensureMailbox(nodeID int) *controlplane.NodeMailbox {
	o.eventsMu.Lock()
	defer o.eventsMu.Unlock()
	if o.mailboxes == nil {
		o.mailboxes = make(map[int]*controlplane.NodeMailbox)
	}
	if mb, ok := o.mailboxes[nodeID]; ok {
		return mb
	}
	mb := controlplane.NewNodeMailbox()
	o.mailboxes[nodeID] = mb
	return mb
}

// Run is the main loop. It blocks until ctx is cancelled.
func (o *Orchestrator) Run(ctx context.Context) error {
	if o.cfg.PrivacyError != nil {
		return o.cfg.PrivacyError
	}
	o.notifyStatus(service.RuntimeStarting)
	ctx, cancel := context.WithCancel(ctx)
	o.runCtx = ctx
	defer func() {
		cancel()
		o.jobsMu.Lock()
		o.jobsClosed = true
		o.jobsMu.Unlock()
		o.jobs.Wait()
		o.stopAll()
	}()
	if o.agentVersion != "" {
		o.runJob(func() { o.controlLoop(ctx) })
		o.runJob(func() { o.addressLoop(ctx) })
	}
	forwardingManager, forwardingError := o.newForwardingManager()
	forwardingReady := make(chan struct{})
	if forwardingError == nil {
		o.runJob(func() { o.forwardingLoop(ctx, forwardingManager, forwardingReady) })
	} else {
		o.logger().Error("forwarding manager unavailable", "error", forwardingError)
	}
	nodesResp, err := o.client.GetMachineNodesContext(ctx)
	initialNodesOK := err == nil
	if err != nil {
		if forwardingError != nil {
			o.notifyStatus(service.RuntimeFailed)
			return fmt.Errorf("initial node discovery: %w", err)
		}
		o.logger().Warn("panel unavailable; waiting for authenticated node and forwarding policies", "error", err)
		nodesResp = &panel.MachineNodesResponse{BaseConfig: panel.Settings{PullInterval: 30, PushInterval: 5}}
	}

	if err := o.initTraffic(ctx, nodesResp.Traffic); err != nil {
		o.logger().Error("machine traffic initialization failed; proxies remain protected", "error", err)
	}
	if nodesResp.TrafficBlocked && o.trafficBlocked.Load() {
		o.setTrafficBlocked(true)
	}
	close(forwardingReady)
	o.runJob(func() { o.trafficLoop(ctx) })
	if nodesResp.TrafficBlocked && o.trafficEnabled.Load() && !o.trafficBlocked.Load() {
		// 仅当首次响应因等待计量采样而封锁节点且初始化后已解封时，才补拉一次节点列表。
		if refreshed, refreshErr := o.client.GetMachineNodesContext(ctx); refreshErr == nil {
			nodesResp = refreshed
			initialNodesOK = true
		}
	}
	if initialNodesOK {
		o.lastDiscovery.Store(time.Now().UnixMilli())
		o.initialDiscoveryFresh.Store(true)
	}
	o.applyIntervals(nodesResp.BaseConfig)
	o.logger().Info(fmt.Sprintf("machine %d: discovered %d nodes",
		o.cfg.Machine.MachineID, len(nodesResp.Nodes)))

	wanted := make(map[int]panel.MachineNode, len(nodesResp.Nodes))
	for _, node := range nodesResp.Nodes {
		wanted[node.ID] = node
	}
	o.reconcileNodeStatuses(wanted)

	// 预先为启用节点注册 NodeMailbox，确保共享 WS 建立后立即推送的 sync.snapshot 不被丢弃。
	if !o.trafficBlocked.Load() {
		for _, node := range nodesResp.Nodes {
			o.ensureMailbox(node.ID)
		}
	}

	// 统一在机器级执行 /handshake 并尽早启动共享 WS，随后并行启动节点服务。
	o.tryStartWS(ctx)
	o.startNodes(ctx, nodesResp.Nodes)
	o.publishRuntimeState(ctx)

	currentReportInterval := o.client.ReportInterval()
	if currentReportInterval <= 0 {
		currentReportInterval = machineReportInterval
	}
	discoveryTicker := time.NewTicker(min(o.pullInterval, 10*time.Second))
	stateTicker := time.NewTicker(currentReportInterval)
	wsAttempt := 0
	wsTimer := time.NewTimer(wsHandshakeDelay(wsAttempt))
	defer discoveryTicker.Stop()
	defer stateTicker.Stop()
	defer wsTimer.Stop()

	for {
		select {
		case <-ctx.Done():
			o.notifyStatus(service.RuntimeStopped)
			return nil

		case <-discoveryTicker.C:
			ws := o.currentWebSocket()
			synchronized := ws != nil && ws.IsConnected() && o.discoverySocket.Load() == ws && o.discoveryVersion.Load() == ws.Generation()
			if !synchronized {
				o.runJob(func() { o.rediscover(ctx) })
			}

		case nextInterval := <-o.reportIntervalCh:
			if nextInterval >= time.Second && nextInterval != currentReportInterval {
				faster := nextInterval < currentReportInterval
				currentReportInterval = nextInterval
				stateTicker.Reset(currentReportInterval)
				if faster {
					o.publishRuntimeState(ctx)
				}
			}

		case <-stateTicker.C:
			o.publishRuntimeState(ctx)

		case <-o.reportWake:
			o.publishRuntimeState(ctx)

		case <-wsTimer.C:
			if ws := o.currentWebSocket(); ws != nil && ws.IsConnected() {
				wsAttempt = 0
			} else {
				o.runJob(func() { o.tryStartWS(ctx) })
				wsAttempt++
			}
			wsTimer.Reset(wsHandshakeDelay(wsAttempt))
		}
	}
}

// ─── Node lifecycle ──────────────────────────────────────────────────────

// startNodes 有限并发准备节点，慢请求只占用一个准备槽。
func (o *Orchestrator) startNodes(ctx context.Context, nodes []panel.MachineNode) {
	jobs := make(chan panel.MachineNode)
	var wg sync.WaitGroup
	for range min(4, len(nodes)) {
		wg.Go(func() {
			for node := range jobs {
				if ctx.Err() == nil {
					o.startNode(ctx, node)
				}
			}
		})
	}
	for _, node := range nodes {
		select {
		case jobs <- node:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		}
	}
	close(jobs)
	wg.Wait()
}

func (o *Orchestrator) startNode(ctx context.Context, mn panel.MachineNode) {
	wantedKernel := o.machineNodeKernel(mn)
	o.mu.Lock()
	if current, exists := o.nodes[mn.ID]; exists {
		if current.configuredKernel == wantedKernel {
			o.mu.Unlock()
			return
		}
		o.mu.Unlock()
		// Kernel changes cannot be hot-reloaded because the kernel backend is
		// selected when the Service is constructed. Restart only this node.
		o.stopNode(mn.ID)
		o.mu.Lock()
		if _, exists := o.nodes[mn.ID]; exists {
			o.mu.Unlock()
			return
		}
	}

	if o.trafficBlocked.Load() || ctx.Err() != nil {
		o.mu.Unlock()
		return
	}
	nodeCtx, cancelCause := context.WithCancelCause(ctx)
	cancel := func() { cancelCause(context.Canceled) }
	done := make(chan struct{})
	mb := o.ensureMailbox(mn.ID)
	o.nodes[mn.ID] = &nodeHandle{
		cancel: cancel, done: done, mailbox: mb,
		protect: func() { cancelCause(service.ErrTrafficProtection) },
		kernel:  wantedKernel, configuredKernel: wantedKernel,
	}
	o.mu.Unlock()

	o.setNodeStatus(mn.ID, service.RuntimeStarting)

	nodeCfg := o.cfg.ExpandMachineNode(mn.ID, mn.Type)
	nodeCfg.Kernel.Type = wantedKernel

	perNodeClient := o.client.ForNode(mn.ID)
	nodeID := mn.ID
	registerFn := func(st chan<- controlplane.StatusChange) *controlplane.NodeMailbox {
		o.registerNode(nodeID, st)
		return mb
	}

	cp := controlplane.NewMachinePanelControlPlane(perNodeClient, registerFn)
	svc := service.NewWithControlPlane(nodeCfg, cp)
	perNodeClient.SetPendingTrafficReader(svc.PendingTrafficBytes)
	o.mu.Lock()
	o.nodes[mn.ID].proxyWarning = svc.ProxyMeterWarning
	o.nodes[mn.ID].triggerTelemetry = svc.TriggerTelemetrySample
	o.mu.Unlock()
	svc.SetFirewallController(o.firewall)
	var kernelChanged atomic.Bool
	svc.SetConfigKernelCheck(func(spec *model.NodeSpec) bool {
		target := wantedKernel
		if value, err := model.NormalizeKernelType(spec.KernelType); err == nil {
			target = value
		}
		target = model.ResolveKernelForTransport(spec.Network, target)
		if target == nodeCfg.Kernel.Type {
			return true
		}
		kernelChanged.Store(true)
		cancel()
		return false
	})
	svc.SetStatusHandler(func(status service.RuntimeStatus) {
		o.setNodeStatus(mn.ID, status)
	})

	o.logger().Info(fmt.Sprintf("machine: starting node %d (%s/%s)",
		mn.ID, mn.Type, mn.Name))

	go func() {
		defer close(done)
		err := svc.Run(nodeCtx)
		if err != nil {
			o.logger().Error("machine node exited with error",
				"node_id", mn.ID, "error", err)
		}
		o.unregisterNode(mn.ID)
		o.finishNode(mn.ID, done, err)
		if kernelChanged.Load() && ctx.Err() == nil {
			o.runJob(func() { o.rediscover(ctx) })
		}
	}()
}

func (o *Orchestrator) machineNodeKernel(mn panel.MachineNode) string {
	if normalized, err := model.NormalizeKernelType(mn.KernelType); err == nil {
		return normalized
	}
	if normalized, err := model.NormalizeKernelType(o.cfg.Kernel.Type); err == nil {
		return normalized
	}
	return "xray"
}

func (o *Orchestrator) finishNode(nodeID int, done chan struct{}, runErr error) {
	o.mu.Lock()
	if current, ok := o.nodes[nodeID]; ok && current.done == done {
		delete(o.nodes, nodeID)
	}
	o.mu.Unlock()
	if runErr != nil {
		o.setNodeStatus(nodeID, service.RuntimeFailed)
	}
	// 提额可能早于旧服务完成退出；退出后重新发现，避免等待长连接的周期校对。
	if runErr == nil && o.trafficEnabled.Load() && !o.trafficBlocked.Load() && o.runCtx != nil && o.runCtx.Err() == nil {
		o.runJob(func() { o.rediscover(o.runCtx) })
	}
}

func (o *Orchestrator) stopNode(nodeID int) {
	o.mu.Lock()
	h, ok := o.nodes[nodeID]
	if !ok {
		o.mu.Unlock()
		return
	}
	o.mu.Unlock()

	o.eventsMu.Lock()
	delete(o.mailboxes, nodeID)
	o.eventsMu.Unlock()

	o.logger().Info(fmt.Sprintf("machine: stopping node %d", nodeID))
	h.cancel()
	<-h.done
	o.mu.Lock()
	if current, ok := o.nodes[nodeID]; ok && current == h {
		delete(o.nodes, nodeID)
	}
	o.mu.Unlock()
	o.removeNodeStatus(nodeID)
}

func (o *Orchestrator) stopAll() {
	o.mu.Lock()
	handles := make(map[int]*nodeHandle, len(o.nodes))
	for id, h := range o.nodes {
		handles[id] = h
	}
	o.mu.Unlock()

	for id, h := range handles {
		o.logger().Info(fmt.Sprintf("machine: stopping node %d", id))
		h.cancel()
	}
	for _, h := range handles {
		<-h.done
	}

	o.wsMu.RLock()
	cancelWS := o.wsCancel
	o.wsMu.RUnlock()
	if cancelWS != nil {
		cancelWS()
	}
}

// ─── Node discovery ──────────────────────────────────────────────────────

func (o *Orchestrator) rediscover(ctx context.Context) {
	o.rediscoverPending.Store(true)
	if !o.rediscoverActive.CompareAndSwap(false, true) {
		return
	}
	defer o.rediscoverActive.Store(false)
	for o.rediscoverPending.Swap(false) && ctx.Err() == nil {
		o.rediscoverOnce(ctx)
	}
}

func (o *Orchestrator) rediscoverOnce(ctx context.Context) {
	o.rediscoverMu.Lock()
	defer o.rediscoverMu.Unlock()
	ws := o.currentWebSocket()
	var generation uint64
	if ws != nil {
		generation = ws.Generation()
	}
	nodesResp, err := o.client.GetMachineNodesContext(ctx)
	if err != nil {
		o.logger().Warn("machine node discovery failed", "error", err)
		return
	}
	if ctx.Err() != nil || o.rediscoverPending.Load() {
		return
	}
	o.applyMachineNodes(ctx, nodesResp, ws, generation)
}

func (o *Orchestrator) applyMachineNodes(ctx context.Context, nodesResp *panel.MachineNodesResponse, ws *panel.WSClient, generation uint64) {
	if nodesResp == nil || ctx.Err() != nil {
		return
	}
	o.client.ApplyNodesPayload(nodesResp)
	if nodesResp.Traffic != nil && !o.trafficEnabled.Load() {
		if err := o.activateTraffic(ctx, nodesResp.Traffic, false); err != nil {
			o.logger().Error("machine traffic activation failed", "error", err)
		}
	}
	if nodesResp.TrafficBlocked {
		o.setTrafficBlocked(true)
	}
	o.applyIntervals(nodesResp.BaseConfig)

	wanted := make(map[int]panel.MachineNode, len(nodesResp.Nodes))
	for _, n := range nodesResp.Nodes {
		wanted[n.ID] = n
	}

	o.mu.Lock()
	var toRemove []int
	for id := range o.nodes {
		if _, ok := wanted[id]; !ok {
			toRemove = append(toRemove, id)
		}
	}
	o.mu.Unlock()

	for _, id := range toRemove {
		o.stopNode(id)
	}
	o.reconcileNodeStatuses(wanted)

	if !o.trafficBlocked.Load() {
		for _, node := range nodesResp.Nodes {
			o.ensureMailbox(node.ID)
		}
	}
	o.startNodes(ctx, nodesResp.Nodes)
	o.lastDiscovery.Store(time.Now().UnixMilli())
	if ws != nil && ws == o.currentWebSocket() && ws.IsConnected() && generation == ws.Generation() {
		o.discoveryVersion.Store(generation)
		o.discoverySocket.Store(ws)
	}
}

// ─── WS mux ─────────────────────────────────────────────────────────────

func (o *Orchestrator) tryStartWS(ctx context.Context) {
	if !o.wsDiscovering.CompareAndSwap(false, true) {
		return
	}
	defer o.wsDiscovering.Store(false)
	wasReady := o.client.HandshakeReady()
	hs, err := o.client.HandshakeContext(ctx)
	if err != nil {
		o.logger().Warn("machine ws discovery failed", "error", err)
		return
	}
	if ctx.Err() != nil {
		return
	}
	o.client.SetWebSocketProvider(o.currentWebSocket)
	if !wasReady && o.hasFailedNodes() {
		o.runJob(func() { o.rediscover(ctx) })
	}
	o.wsMu.Lock()
	oldCancel := o.wsCancel
	if !hs.WebSocket.Enabled || hs.WebSocket.WSURL == "" {
		o.ws, o.wsCancel, o.wsURL = nil, nil, ""
		o.wsMu.Unlock()
		if oldCancel != nil {
			oldCancel()
			o.onWSStatus(panel.WSStatusChange{Connected: false})
		}
		return
	}
	if o.ws != nil && o.wsURL == hs.WebSocket.WSURL {
		o.wsMu.Unlock()
		return
	}
	wsCfg := panel.WSClientConfig{
		HandshakeTimeout: time.Duration(o.cfg.WS.HandshakeTimeout) * time.Second,
		BackoffInitial:   time.Duration(o.cfg.WS.BackoffInitial) * time.Second,
		BackoffMax:       time.Duration(o.cfg.WS.BackoffMax) * time.Second,
		MachineID:        o.cfg.Machine.MachineID,
	}
	var next *panel.WSClient
	next = panel.NewWSClient(hs.WebSocket.WSURL, o.cfg.Machine.Token, wsCfg,
		func(event panel.WSEvent) {
			if o.currentWebSocket() == next {
				o.onWSEvent(event)
			}
		},
		func(status panel.WSStatusChange) {
			if o.currentWebSocket() == next {
				o.onWSStatus(status)
			}
		})
	wsCtx, cancel := context.WithCancel(ctx)
	o.ws, o.wsCancel, o.wsURL = next, cancel, hs.WebSocket.WSURL
	o.wsMu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	o.runJob(func() { next.Run(wsCtx) })
}

func (o *Orchestrator) currentWebSocket() *panel.WSClient {
	o.wsMu.RLock()
	defer o.wsMu.RUnlock()
	return o.ws
}

// onWSEvent routes a WS event to the correct node's mailbox or applies direct machine-level payloads.
func (o *Orchestrator) onWSEvent(event panel.WSEvent) {
	switch event.Type {
	case panel.WSEventMachineDeleted:
		o.client.RequestBindingDeletionCheck()
		select {
		case o.controlWake <- struct{}{}:
		default:
		}
		return
	case panel.WSEventSyncControl:
		if event.ControlPayload != nil && o.controlPushCh != nil {
			select {
			case <-o.controlPushCh:
			default:
			}
			select {
			case o.controlPushCh <- event.ControlPayload:
			default:
			}
		}
		return
	case panel.WSEventSyncForwarding:
		if event.ForwardingPolicy != nil && o.forwardingPushCh != nil {
			select {
			case <-o.forwardingPushCh:
			default:
			}
			select {
			case o.forwardingPushCh <- *event.ForwardingPolicy:
			default:
			}
		}
		return
	case panel.WSEventSyncTraffic:
		if event.TrafficPolicy != nil && o.trafficPushCh != nil {
			select {
			case <-o.trafficPushCh:
			default:
			}
			select {
			case o.trafficPushCh <- event.TrafficPolicy:
			default:
			}
		}
		return
	case panel.WSEventSyncTelemetry:
		if event.ReportIntervalSeconds > 0 {
			o.client.ApplyReportIntervalSeconds(event.ReportIntervalSeconds)
		}
		wakeNodes := o.client.ApplyTelemetryPush(event.TelemetryNodes)
		if len(wakeNodes) > 0 {
			o.mu.Lock()
			triggers := make([]func(), 0, len(wakeNodes))
			for _, id := range wakeNodes {
				if h, ok := o.nodes[id]; ok && h.triggerTelemetry != nil {
					triggers = append(triggers, h.triggerTelemetry)
				}
			}
			o.mu.Unlock()
			for _, trigger := range triggers {
				trigger()
			}
		}
		return
	case panel.WSEventSyncNodes:
		if event.NodesPayload != nil && o.runCtx != nil {
			ws := o.currentWebSocket()
			var gen uint64
			if ws != nil {
				gen = ws.Generation()
			}
			o.logger().Info("machine received sync.nodes direct payload, applying node list")
			o.pendingNodesPush.Store(&nodesPushJob{payload: event.NodesPayload, ws: ws, gen: gen})
			if o.nodesPushRunning.CompareAndSwap(false, true) {
				o.runJob(func() {
					for {
						job := o.pendingNodesPush.Swap(nil)
						if job == nil {
							o.nodesPushRunning.Store(false)
							if o.pendingNodesPush.Load() == nil || !o.nodesPushRunning.CompareAndSwap(false, true) {
								return
							}
							continue
						}
						o.rediscoverMu.Lock()
						o.applyMachineNodes(o.runCtx, job.payload, job.ws, job.gen)
						o.rediscoverMu.Unlock()
					}
				})
			}
		}
		return
	}

	nodeID := event.NodeID
	if nodeID == 0 {
		o.logger().Debug("machine ws event missing node_id, dropping", "type", event.Type)
		return
	}

	// 无效配置同样送到对应节点，由该节点停止内核并保留待修正状态。
	translated := controlplane.TranslateWSEvent(event)

	o.eventsMu.RLock()
	mailbox, ok := o.mailboxes[nodeID]
	o.eventsMu.RUnlock()
	if !ok {
		o.logger().Debug("machine ws event for unknown node", "node_id", nodeID, "type", event.Type)
		return
	}
	mailbox.Apply(translated)
}

// onWSStatus broadcasts WS connectivity changes to all registered nodes.
func (o *Orchestrator) onWSStatus(status panel.WSStatusChange) {
	if status.Connected {
		ws := o.currentWebSocket()
		if ws != nil && ws.IsConnected() && o.initialDiscoveryFresh.Swap(false) &&
			time.Since(time.UnixMilli(o.lastDiscovery.Load())) < 10*time.Second {
			// 冷启动刚拉取过 /machine/nodes，紧邻启动的首次 sync.ready 直接确认当前连接代次，不重复拉取。
			o.discoveryVersion.Store(ws.Generation())
			o.discoverySocket.Store(ws)
		} else {
			o.discoverySocket.Store(nil)
			if o.runCtx != nil {
				o.runJob(func() { o.rediscover(o.runCtx) })
			}
		}
		for _, ch := range []chan struct{}{o.controlWake, o.forwardingSyncWake, o.trafficSyncWake} {
			if ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
		o.wakeMachineReport()
	} else {
		o.initialDiscoveryFresh.Store(false)
		o.discoverySocket.Store(nil)
		for _, ch := range []chan struct{}{o.controlWake, o.forwardingSyncWake, o.trafficSyncWake} {
			if ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
		if o.runCtx != nil {
			o.runJob(func() { o.rediscover(o.runCtx) })
		}
	}
	change := controlplane.StatusChange{Connected: status.Connected, ReadCurrent: true}
	o.eventsMu.RLock()
	defer o.eventsMu.RUnlock()
	for _, ch := range o.statuses {
		select {
		case ch <- change:
		default:
		}
	}
}

func (o *Orchestrator) registerNode(nodeID int, st chan<- controlplane.StatusChange) {
	o.eventsMu.Lock()
	o.statuses[nodeID] = st
	o.eventsMu.Unlock()
}

func (o *Orchestrator) unregisterNode(nodeID int) {
	if o.client != nil {
		o.client.RemoveMachineReportNode(nodeID)
	}
	o.eventsMu.Lock()
	delete(o.mailboxes, nodeID)
	delete(o.statuses, nodeID)
	o.eventsMu.Unlock()
}

func (o *Orchestrator) applyIntervals(bc panel.Settings) {
	o.pullInterval = time.Duration(bc.PullInterval) * time.Second
	if o.pullInterval < 30*time.Second {
		o.pullInterval = 60 * time.Second
	}
}
