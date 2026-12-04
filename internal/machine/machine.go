// Package machine implements the machine-mode orchestrator that dynamically
// discovers nodes from the panel's machine API and manages their lifecycles.
package machine

import (
	"context"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/agentcli"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/monitor"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/realityscan"
	"github.com/P0me1oo/YZ-Agent/internal/service"
)

// nodeHandle tracks a running node service.
type nodeHandle struct {
	proxyWarning     func() string
	cancel           context.CancelFunc
	protect          context.CancelFunc
	done             chan struct{}
	mailbox          *controlplane.NodeMailbox
	kernel           string // actual runtime kernel after transport compatibility resolution
	configuredKernel string // panel-selected kernel used to detect selection changes
}

// Orchestrator manages all nodes bound to a panel machine. It:
//   - discovers nodes via GET /machine/nodes
//   - starts / stops Service instances as nodes are added / removed
//   - maintains a shared WS connection that demuxes events by node_id
//   - reports machine-level load via POST /machine/status
type Orchestrator struct {
	failures     nlog.Failures
	agentVersion string
	bootID       string
	cfg          *config.Config
	firewall     firewall.Controller
	client       *panel.Client // machine-level client (no node_id)

	mu                sync.Mutex
	nodes             map[int]*nodeHandle // node_id → handle
	trafficMeter      *machinetraffic.Meter
	trafficBlocked    atomic.Bool
	trafficEnabled    atomic.Bool
	trafficDecisionMu sync.Mutex
	controlWake        chan struct{}
	forwardingWake     chan struct{}
	forwardingSyncWake chan struct{}
	trafficSyncWake    chan struct{}
	trafficGeneration  atomic.Uint64

	// Per-node mailbox keyed by node_id. Shared WS events are aggregated here
	// and each node service drains the latest state when ready.
	eventsMu  sync.RWMutex
	mailboxes map[int]*controlplane.NodeMailbox
	statuses  map[int]chan<- controlplane.StatusChange

	// Shared WS client (nil when WS is disabled).
	ws                *panel.WSClient
	wsCancel          context.CancelFunc
	wsMu              sync.RWMutex
	wsURL             string
	wsDiscovering     atomic.Bool
	stateActive       atomic.Bool
	rediscoverActive  atomic.Bool
	rediscoverPending atomic.Bool
	discoverySocket   atomic.Pointer[panel.WSClient]
	discoveryVersion  atomic.Uint64
	lastDiscovery     atomic.Int64

	// runCtx is stored from Run() so that onWSEvent can trigger rediscover
	// for sync.nodes events without blocking the main loop.
	runCtx     context.Context
	jobsMu     sync.Mutex
	jobs       sync.WaitGroup
	jobsClosed bool

	pullInterval time.Duration
	pushInterval time.Duration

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
	return &Orchestrator{
		cfg:                cfg,
		forwardingWake:     make(chan struct{}, 1),
		forwardingSyncWake: make(chan struct{}, 1),
		trafficSyncWake:    make(chan struct{}, 1),
		controlWake:        make(chan struct{}, 1),
		client:             panel.NewClient(panelCfg),
		nodes:              make(map[int]*nodeHandle),
		mailboxes:          make(map[int]*controlplane.NodeMailbox),
		statuses:           make(map[int]chan<- controlplane.StatusChange),
		nodeStatuses:       make(map[int]service.RuntimeStatus),
	}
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
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		opReport := agentcli.RemoteResult(key)
		scanReport := scanner.Snapshot()
		command, scan, err := o.client.ExchangeMachineControlCapabilities(ctx, o.agentVersion, o.bootID, agentcli.RemoteCapabilities(), opReport, scanReport)
		select {
		case <-ctx.Done():
			return
		default:
		}
		o.failures.Report(o.logger(), "machine control exchange failed", err)
		if err == nil && command != nil {
			o.failures.Report(o.logger(), "machine operation could not start", agentcli.StartRemote(key, *command))
		}
		if err == nil {
			scanner.Accept(ctx, scan)
		}
		next := 5 * time.Second
		if err == nil {
			activeOp := command != nil || (opReport != nil && opReport.Status == "running")
			activeScan := scan != nil || (scanReport != nil && scanReport.Status == "running")
			if activeOp || activeScan {
				next = 2 * time.Second
			} else if ws := o.currentWebSocket(); ws != nil && ws.IsConnected() {
				if o.client.HostMetricsEnabled() {
					// Keep 10s host metrics fresh within the 30s delta window and 35s monitor lease over WS.
					next = 15 * time.Second
				} else {
					next = 60 * time.Second
				}
			}
		}
		timer.Reset(next)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-o.controlWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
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
	if err != nil {
		if forwardingError != nil {
			o.notifyStatus(service.RuntimeFailed)
			return fmt.Errorf("initial node discovery: %w", err)
		}
		o.logger().Warn("panel unavailable; waiting for authenticated node and forwarding policies", "error", err)
		nodesResp = &panel.MachineNodesResponse{BaseConfig: panel.MachineBaseConfig{PullInterval: 30, PushInterval: 5}}
	}

	if err := o.initTraffic(ctx, nodesResp.Traffic); err != nil {
		o.logger().Error("machine traffic initialization failed; proxies remain protected", "error", err)
	}
	close(forwardingReady)
	o.runJob(func() { o.trafficLoop(ctx) })
	if o.trafficEnabled.Load() {
		// 首次有效采样可能已经解除面板的等待计量状态，重新取得管理员启用的节点。
		if refreshed, err := o.client.GetMachineNodesContext(ctx); err == nil {
			nodesResp = refreshed
		}
	}
	o.applyIntervals(nodesResp.BaseConfig)
	o.logger().Info(fmt.Sprintf("machine %d: discovered %d nodes",
		o.cfg.Machine.MachineID, len(nodesResp.Nodes)))

	wanted := make(map[int]panel.MachineNode, len(nodesResp.Nodes))
	for _, node := range nodesResp.Nodes {
		wanted[node.ID] = node
	}
	o.reconcileNodeStatuses(wanted)

	// Start machine-level WS as early as possible so sync.nodes can reach an
	// empty machine before the first node is attached.
	o.tryStartWS(ctx)

	// Start initial nodes.
	o.startNodes(ctx, nodesResp.Nodes)
	discoveryTicker := time.NewTicker(min(o.pullInterval, 10*time.Second))
	statusTicker := time.NewTicker(o.pushInterval)
	stateTicker := time.NewTicker(time.Second)
	wsDiscoveryTicker := time.NewTicker(10 * time.Second)
	defer discoveryTicker.Stop()
	defer statusTicker.Stop()
	defer stateTicker.Stop()
	defer wsDiscoveryTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			o.notifyStatus(service.RuntimeStopped)
			return nil

		case <-discoveryTicker.C:
			ws := o.currentWebSocket()
			synchronized := ws != nil && ws.IsConnected() && o.discoverySocket.Load() == ws && o.discoveryVersion.Load() == ws.Generation()
			if !synchronized || time.Since(time.UnixMilli(o.lastDiscovery.Load())) >= 5*time.Minute {
				o.runJob(func() { o.rediscover(ctx) })
			}

		case <-statusTicker.C:
			if !o.client.RealtimeEnabled() {
				o.reportMachineStatusContext(ctx)
			}
		case <-stateTicker.C:
			o.publishRuntimeState(ctx)
		case <-wsDiscoveryTicker.C:
			if ws := o.currentWebSocket(); ws == nil || !ws.IsConnected() {
				o.runJob(func() { o.tryStartWS(ctx) })
			}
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
	mb := controlplane.NewNodeMailbox()
	o.nodes[mn.ID] = &nodeHandle{
		cancel: cancel, done: done, mailbox: mb,
		protect: func() { cancelCause(service.ErrTrafficProtection) },
		kernel:  wantedKernel, configuredKernel: wantedKernel,
	}
	o.mu.Unlock()

	o.eventsMu.Lock()
	o.mailboxes[mn.ID] = mb
	o.eventsMu.Unlock()
	o.setNodeStatus(mn.ID, service.RuntimeStarting)

	nodeCfg := o.cfg.ExpandMachineNode(mn.ID, mn.Type)
	nodeCfg.Kernel.Type = wantedKernel

	perNodeClient := o.client.ForNode(mn.ID)

	// Pre-fetch node config to detect transport-based kernel requirements.
	// If the transport (e.g. xhttp) is incompatible with the configured kernel
	// (e.g. singbox), auto-switch to the required kernel for this node.
	cfgSnapshot, prefetchErr := perNodeClient.GetConfigContext(nodeCtx)
	if prefetchErr == nil && cfgSnapshot != nil {
		if snapshotKernel := strings.TrimSpace(cfgSnapshot.KernelType); snapshotKernel != "" {
			if normalized, normalizeErr := model.NormalizeKernelType(snapshotKernel); normalizeErr == nil {
				nodeCfg.Kernel.Type = normalized
			}
		}
		if resolved := model.ResolveKernelForTransport(cfgSnapshot.Network, nodeCfg.Kernel.Type); resolved != nodeCfg.Kernel.Type {
			o.logger().Info(fmt.Sprintf("machine: auto-switching kernel for node %d (%s→%s, transport=%s)",
				mn.ID, nodeCfg.Kernel.Type, resolved, cfgSnapshot.Network))
			nodeCfg.Kernel.Type = resolved
		}
	}
	o.mu.Lock()
	if handle, ok := o.nodes[mn.ID]; ok {
		handle.kernel = nodeCfg.Kernel.Type
	}
	o.mu.Unlock()

	push := &machineNodePush{provider: o.currentWebSocket}

	// The registerFn is called by MachinePanelControlPlane.Initial() to expose
	// the node mailbox + status channel to the Service.
	nodeID := mn.ID
	registerFn := func(st chan<- controlplane.StatusChange) *controlplane.NodeMailbox {
		o.registerNode(nodeID, st)
		return mb
	}

	cp := controlplane.NewMachinePanelControlPlane(perNodeClient, push, registerFn)
	svc := service.NewWithControlPlane(nodeCfg, cp)
	o.mu.Lock()
	o.nodes[mn.ID].proxyWarning = svc.ProxyMeterWarning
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
	if nodesResp.Traffic != nil && !o.trafficEnabled.Load() {
		if err := o.activateTraffic(ctx, nodesResp.Traffic, false); err != nil {
			o.logger().Error("machine traffic activation failed", "error", err)
		}
	}
	if nodesResp.TrafficBlocked {
		o.setTrafficBlocked(true)
	}
	if ctx.Err() != nil || o.rediscoverPending.Load() {
		return
	}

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

	o.startNodes(ctx, nodesResp.Nodes)
	if ws != nil && ws == o.currentWebSocket() && ws.IsConnected() && generation == ws.Generation() {
		o.discoveryVersion.Store(generation)
		o.discoverySocket.Store(ws)
		o.lastDiscovery.Store(time.Now().UnixMilli())
	}
}

// ─── Machine status reporting ────────────────────────────────────────────

func (o *Orchestrator) reportMachineStatus() { o.reportMachineStatusContext(context.Background()) }

func (o *Orchestrator) reportMachineStatusContext(ctx context.Context) {
	if !o.client.HostMonitoringEnabled() {
		return
	}
	s := monitor.Collect()
	if err := o.client.ReportMachineStatusContext(
		ctx,
		s.CPU,
		[2]uint64{s.MemTotal, s.MemUsed},
		[2]uint64{s.SwapTotal, s.SwapUsed},
		[2]uint64{s.DiskTotal, s.DiskUsed},
		s.NetInSpeed, s.NetOutSpeed,
	); err != nil {
		o.logger().Warn("machine status report failed", "error", err)
	}
}

// ─── WS mux ─────────────────────────────────────────────────────────────

func (o *Orchestrator) tryStartWS(ctx context.Context) {
	if !o.wsDiscovering.CompareAndSwap(false, true) {
		return
	}
	defer o.wsDiscovering.Store(false)
	hs, err := o.client.HandshakeContext(ctx)
	if err != nil {
		o.logger().Warn("machine ws discovery failed", "error", err)
		return
	}
	if ctx.Err() != nil {
		return
	}
	o.client.SetWebSocketProvider(o.currentWebSocket)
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

// onWSEvent routes a WS event to the correct node's channel.
// sync.nodes is a machine-level event that triggers immediate rediscovery.
func (o *Orchestrator) onWSEvent(event panel.WSEvent) {
	if event.Type == panel.WSEventMachineDeleted || event.Type == panel.WSEventSyncControl {
		select {
		case o.controlWake <- struct{}{}:
		default:
		}
		return
	}
	if event.Type == panel.WSEventSyncForwarding {
		if o.forwardingSyncWake != nil {
			select {
			case o.forwardingSyncWake <- struct{}{}:
			default:
			}
		}
		return
	}
	if event.Type == panel.WSEventSyncTraffic {
		if o.trafficSyncWake != nil {
			select {
			case o.trafficSyncWake <- struct{}{}:
			default:
			}
		}
		return
	}
	// sync.nodes is a machine-level event, not per-node
	if event.Type == panel.WSEventSyncNodes {
		select {
		case o.controlWake <- struct{}{}:
		default:
		}
		o.logger().Info("machine received sync.nodes, triggering immediate rediscovery")
		o.runJob(func() { o.rediscover(o.runCtx) })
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
	// 连接变化立即重新取得节点列表；完整同步完成后再停止十秒兜底。
	o.discoverySocket.Store(nil)
	if o.runCtx != nil {
		o.runJob(func() { o.rediscover(o.runCtx) })
	}
	if status.Connected {
		for _, ch := range []chan struct{}{o.controlWake, o.forwardingSyncWake, o.trafficSyncWake} {
			if ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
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
	o.eventsMu.Lock()
	delete(o.mailboxes, nodeID)
	delete(o.statuses, nodeID)
	o.eventsMu.Unlock()
}

func (o *Orchestrator) applyIntervals(bc panel.MachineBaseConfig) {
	o.pullInterval = time.Duration(bc.PullInterval) * time.Second
	if o.pullInterval < 30*time.Second {
		o.pullInterval = 60 * time.Second
	}
	o.pushInterval = time.Duration(bc.PushInterval) * time.Second
	if o.pushInterval < 10*time.Second {
		o.pushInterval = 60 * time.Second
	}
}

// ─── Virtual PushClient ─────────────────────────────────────────────────

// machineNodePush implements controlplane.PushClient for a single node
// backed by the shared machine WS connection. Events are routed by the
// WS mux directly to the Service's channels; this adapter only provides
// connectivity status and send capabilities.
type machineNodePush struct {
	ws       *panel.WSClient
	provider func() *panel.WSClient
}

func (p *machineNodePush) WebSocket() *panel.WSClient {
	if p.provider != nil {
		return p.provider()
	}
	return p.ws
}

func (p *machineNodePush) Run(ctx context.Context) {
	// The shared WS mux pushes events into our channels; we just wait.
	<-ctx.Done()
}

func (p *machineNodePush) IsConnected() bool {
	ws := p.WebSocket()
	return ws != nil && ws.IsConnected()
}
