package panel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/monitor"
)

type machineNodeReportItem struct {
	NodeID   int                    `json:"node_id"`
	Run      string                 `json:"run,omitempty"`
	Epoch    string                 `json:"epoch,omitempty"`
	Sequence uint64                 `json:"sequence"`
	State    map[string]interface{} `json:"state"`
}

type machineReportReceipt struct {
	Permissions           map[int]devicegate.PermissionProbe `json:"device_permissions"`
	Accepted              bool                               `json:"accepted"`
	HostMetricsVersion    int                                `json:"host_metrics_version"`
	ReportIntervalSeconds int                                `json:"report_interval_seconds"`
	Nodes                 map[string]RPCReceipt              `json:"nodes"`
}

// OperationsDigest captures comparable urgency fields without JSON round-trips.
type OperationsDigest struct {
	Valid           bool
	Run             string
	Runtime         string
	Error           string
	Control         StateVersion
	PolicyWarning   string
	FirewallWarning string
	RelayFirewall   string
	RenewalID       string
	RenewalStatus   string
}

// OperationsDigester allows typed runtime snapshots to provide a zero-allocation urgency digest.
type OperationsDigester interface {
	OperationsDigest() OperationsDigest
}

type stagedNodeEntry struct {
	client    *Client
	state     StatePayload
	opsDigest OperationsDigest
	hasOps    bool
	dirty     bool
	gen       uint64
}

type machineReportAggregator struct {
	flushMu          sync.Mutex
	mu               sync.Mutex
	wake             func()
	onIntervalChange func(time.Duration)
	intervalSec      int
	lastFallback     time.Time
	nodes            map[int]*stagedNodeEntry
	clients          map[int]*Client
}

func newMachineReportAggregator(wake func()) *machineReportAggregator {
	return &machineReportAggregator{
		wake:        wake,
		intervalSec: 3,
		nodes:       make(map[int]*stagedNodeEntry),
		clients:     make(map[int]*Client),
	}
}

func (a *machineReportAggregator) registerClient(nodeID int, client *Client) {
	a.mu.Lock()
	if a.clients == nil {
		a.clients = make(map[int]*Client)
	}
	a.clients[nodeID] = client
	a.mu.Unlock()
}

// EnableMachineReport 启用整机合并状态上报，由机器编排器统一将主机指标与节点状态合并发送。
func (c *Client) EnableMachineReport(wake func()) {
	if c.aggregator == nil {
		c.aggregator = newMachineReportAggregator(wake)
		return
	}
	c.aggregator.mu.Lock()
	c.aggregator.wake = wake
	c.aggregator.mu.Unlock()
}

// SetReportIntervalHandler 注册整机上报周期动态切换回调（例如面板有无管理员在线时在 1s 与 3s 间自动切换）。
func (c *Client) SetReportIntervalHandler(fn func(time.Duration)) {
	if c.aggregator == nil {
		c.aggregator = newMachineReportAggregator(nil)
	}
	c.aggregator.mu.Lock()
	c.aggregator.onIntervalChange = fn
	c.aggregator.mu.Unlock()
}

// ReportInterval 返回当前生效的整机聚合上报周期（默认 3 秒）。
func (c *Client) ReportInterval() time.Duration {
	agg := c.aggregator
	if agg == nil && c.parent != nil {
		agg = c.parent.aggregator
	}
	if agg == nil {
		return 3 * time.Second
	}
	agg.mu.Lock()
	sec := agg.intervalSec
	agg.mu.Unlock()
	if sec < 1 {
		sec = 3
	}
	return time.Duration(sec) * time.Second
}

// ApplyReportIntervalSeconds 应用面板下发的目标上报秒数（1..60 秒），并在变化时触发编排器变速。
func (c *Client) ApplyReportIntervalSeconds(seconds int) bool {
	if seconds < 1 || seconds > 60 {
		return false
	}
	if c.aggregator == nil {
		c.aggregator = newMachineReportAggregator(nil)
	}
	d := time.Duration(seconds) * time.Second

	var notify func(time.Duration)
	c.aggregator.mu.Lock()
	changed := c.aggregator.intervalSec != seconds
	if changed {
		c.aggregator.intervalSec = seconds
		notify = c.aggregator.onIntervalChange
	}
	c.aggregator.mu.Unlock()
	if changed && notify != nil {
		notify(d)
	}
	return changed
}

// RemoveMachineReportNode 在节点停止时移除其待上报缓存。
func (c *Client) RemoveMachineReportNode(nodeID int) {
	if c.aggregator == nil || nodeID <= 0 {
		return
	}
	c.aggregator.mu.Lock()
	delete(c.aggregator.nodes, nodeID)
	delete(c.aggregator.clients, nodeID)
	c.aggregator.mu.Unlock()
}

// ApplyTelemetryPush 将长连接主动下发的遥测订阅租约立即应用到各节点客户端，并返回需要立即采样的节点编号。
func (c *Client) ApplyTelemetryPush(demands map[int]TelemetryDemand) []int {
	if c.aggregator == nil || len(demands) == 0 {
		return nil
	}
	c.aggregator.mu.Lock()
	targets := make(map[int]*Client, len(demands))
	for nodeID := range demands {
		if client, ok := c.aggregator.clients[nodeID]; ok && client != nil {
			targets[nodeID] = client
		} else if entry, ok := c.aggregator.nodes[nodeID]; ok && entry != nil && entry.client != nil {
			targets[nodeID] = entry.client
		}
	}
	c.aggregator.mu.Unlock()

	var wakeNodes []int
	for nodeID, client := range targets {
		demand := demands[nodeID]
		client.acceptTelemetry(&demand, StatePayload{})
		if ids, ok := client.UserUsageDemand(); ok && len(ids) > 0 {
			wakeNodes = append(wakeNodes, nodeID)
		}
	}
	sort.Ints(wakeNodes)
	return wakeNodes
}

// MachineReportDue 判断当前是否允许执行一次整机合并上报（长连接直通，HTTP 兜底遵循 10 秒节流）。
func (c *Client) MachineReportDue() bool {
	if !c.RealtimeEnabled() {
		return false
	}
	if c.realtimeSocket() != nil {
		return true
	}
	if c.aggregator == nil {
		return true
	}
	c.aggregator.mu.Lock()
	defer c.aggregator.mu.Unlock()
	return time.Since(c.aggregator.lastFallback) >= realtimeFallbackInterval
}

func (a *machineReportAggregator) stateDue(c *Client) bool {
	if c.realtimeSocket() != nil {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Since(a.lastFallback) >= realtimeFallbackInterval
}

func digestOperations(ops any) OperationsDigest {
	if ops == nil {
		return OperationsDigest{}
	}
	if d, ok := ops.(OperationsDigester); ok {
		return d.OperationsDigest()
	}
	m, ok := ops.(map[string]any)
	if !ok {
		return OperationsDigest{}
	}
	str := func(k string) string {
		v, _ := m[k].(string)
		return v
	}
	out := OperationsDigest{
		Valid:           true,
		Run:             str("run"),
		Runtime:         str("runtime"),
		Error:           str("error"),
		PolicyWarning:   str("policy_warning"),
		FirewallWarning: str("firewall_warning"),
		RelayFirewall:   str("relay_firewall"),
	}
	switch ctrl := m["control"].(type) {
	case StateVersion:
		out.Control = ctrl
	case map[string]any:
		out.Control.Epoch, _ = ctrl["epoch"].(string)
		switch seq := ctrl["sequence"].(type) {
		case int:
			out.Control.Sequence = uint64(seq)
		case uint64:
			out.Control.Sequence = seq
		case float64:
			out.Control.Sequence = uint64(seq)
		}
	}
	if ren, ok := m["renewal"].(map[string]any); ok {
		out.RenewalID, _ = ren["id"].(string)
		out.RenewalStatus, _ = ren["status"].(string)
	}
	return out
}

func ensureClientRun(c *Client) error {
	if c.realtime.run != "" {
		return nil
	}
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return err
	}
	c.realtime.run = hex.EncodeToString(value[:])
	return nil
}

func (a *machineReportAggregator) stageNodeState(c *Client, state StatePayload) error {
	if !c.RealtimeEnabled() {
		return nil
	}
	c.realtime.stateMu.Lock()
	if err := ensureClientRun(c); err != nil {
		c.realtime.stateMu.Unlock()
		return err
	}
	firstEpoch := c.realtime.version.Epoch == ""
	c.realtime.stateMu.Unlock()

	opsDigest := digestOperations(state.Operations)
	var wake func()

	a.mu.Lock()
	entry, ok := a.nodes[c.nodeID]
	if !ok {
		entry = &stagedNodeEntry{client: c}
		a.nodes[c.nodeID] = entry
	} else {
		entry.client = c
	}
	if entry.dirty {
		if state.Metrics == nil && entry.state.Metrics != nil {
			state.Metrics = entry.state.Metrics
		}
		if state.UserUsage == nil && entry.state.UserUsage != nil {
			state.UserUsage = entry.state.UserUsage
		}
	}
	urgent := firstEpoch || state.UserUsage != nil || !entry.hasOps || entry.opsDigest != opsDigest
	entry.state = state
	entry.opsDigest = opsDigest
	entry.hasOps = true
	entry.dirty = true
	entry.gen++
	if urgent && a.wake != nil && (c.realtimeSocket() != nil || time.Since(a.lastFallback) >= realtimeFallbackInterval) {
		wake = a.wake
	}
	a.mu.Unlock()

	if wake != nil {
		wake()
	}
	return nil
}

func (c *Client) SetPendingTrafficReader(read func() (int64, bool)) {
	if c.aggregator == nil {
		return
	}
	c.aggregator.mu.Lock()
	defer c.aggregator.mu.Unlock()
	c.pendingTraffic = read
}

func (a *machineReportAggregator) pendingBytes() *int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	var total int64
	for _, c := range a.clients {
		if c.pendingTraffic == nil {
			return nil
		}
		n, ok := c.pendingTraffic()
		if !ok || n < 0 || n > math.MaxInt64-total {
			return nil
		}
		total += n
	}
	return &total
}

type flushingNode struct {
	nodeID  int
	client  *Client
	state   StatePayload
	gen     uint64
	version StateVersion
	item    machineNodeReportItem
}

// SetFirstMachineReportHandler installs a callback before the report loop starts.
func (c *Client) SetFirstMachineReportHandler(f func()) { c.onFirstMachineReport = f }

// FlushMachineReport 将整机主机负载与所有脏节点状态合并为单次请求上报面板。
func (c *Client) FlushMachineReport(ctx context.Context, agentVersion, bootID string) error {
	if !c.RealtimeEnabled() {
		return nil
	}
	if c.aggregator == nil {
		c.aggregator = newMachineReportAggregator(nil)
	}
	agg := c.aggregator
	agg.flushMu.Lock()
	defer agg.flushMu.Unlock()

	ws := c.realtimeSocket()
	agg.mu.Lock()
	if ws == nil && time.Since(agg.lastFallback) < realtimeFallbackInterval {
		agg.mu.Unlock()
		return nil
	}
	nodeIDs := make([]int, 0, len(agg.nodes))
	for id, entry := range agg.nodes {
		if entry.dirty && entry.client != nil {
			nodeIDs = append(nodeIDs, id)
		}
	}
	sort.Ints(nodeIDs)
	flushing := make([]flushingNode, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		entry := agg.nodes[id]
		flushing = append(flushing, flushingNode{
			nodeID: id,
			client: entry.client,
			state:  entry.state,
			gen:    entry.gen,
		})
		entry.dirty = false
	}
	probeStart := time.Now()
	var probes map[int]devicegate.PermissionProbe
	var managers map[int]*devicegate.Manager
	for id, client := range agg.clients {
		manager := client.deviceManager.Load()
		if probe, ok := manager.PermissionProbe(probeStart); ok {
			if probes == nil {
				probes = make(map[int]devicegate.PermissionProbe)
				managers = make(map[int]*devicegate.Manager)
			}
			probes[id] = probe
			managers[id] = manager
			if len(probes) == 256 {
				break
			}
		}
	}
	agg.mu.Unlock()

	items := make([]machineNodeReportItem, 0, len(flushing))
	for i := range flushing {
		fn := &flushing[i]
		fn.client.realtime.stateMu.Lock()
		if err := ensureClientRun(fn.client); err != nil {
			fn.client.realtime.stateMu.Unlock()
			return err
		}
		fn.client.realtime.version.Sequence++
		fn.version = fn.client.realtime.version
		run := fn.client.realtime.run
		fn.client.realtime.stateMu.Unlock()

		item := machineNodeReportItem{
			NodeID:   fn.nodeID,
			Epoch:    fn.version.Epoch,
			Sequence: fn.version.Sequence,
			State:    fn.state.mapValue(),
		}
		if item.Epoch == "" {
			item.Run = run
		}
		fn.item = item
		items = append(items, item)
	}

	restoreDirty := func(failed []flushingNode) {
		if len(failed) == 0 {
			return
		}
		agg.mu.Lock()
		for _, fn := range failed {
			fn.client.realtime.telemetry.Store(nil)
			entry, ok := agg.nodes[fn.nodeID]
			if !ok {
				continue
			}
			if entry.gen == fn.gen {
				entry.dirty = true
				continue
			}
			if entry.state.Metrics == nil && fn.state.Metrics != nil {
				entry.state.Metrics = fn.state.Metrics
				entry.dirty = true
			}
			if entry.state.UserUsage == nil && fn.state.UserUsage != nil {
				entry.state.UserUsage = fn.state.UserUsage
				entry.dirty = true
			}
		}
		agg.mu.Unlock()
	}

	payload := map[string]interface{}{
		"tcp_congestion": monitor.TCPCongestion(),
	}
	if agentVersion != "" {
		payload["version"] = agentVersion
	}
	if bootID != "" {
		payload["boot_id"] = bootID
	}
	var sampledAt int64
	sample := monitor.CollectHostSampleFor(c.ReportInterval())
	if sample.SampledAt != 0 && sample.SampledAt != c.lastHostSample.Load() {
		sample.PendingTrafficBytes = agg.pendingBytes()
		payload["host_metrics"] = sample
		sampledAt = sample.SampledAt
	}
	if len(probes) > 0 {
		payload["device_permissions"] = probes
	}
	if len(items) > 0 {
		payload["nodes"] = items
	}

	applyReceipt := func(res *machineReportReceipt) error {
		if !res.Accepted {
			restoreDirty(flushing)
			return fmt.Errorf("panel did not accept machine report")
		}
		if c.onFirstMachineReport != nil {
			c.onFirstMachineReport()
			c.onFirstMachineReport = nil
		}
		for id, probe := range probes {
			managers[id].ConfirmPermissionProbe(probe, res.Permissions[id], probeStart)
		}
		c.hostMetricsEnabled.Store(res.HostMetricsVersion == 1)
		if res.ReportIntervalSeconds > 0 {
			c.ApplyReportIntervalSeconds(res.ReportIntervalSeconds)
		}
		if sampledAt != 0 && res.HostMetricsVersion == 1 {
			c.lastHostSample.Store(sampledAt)
		}
		var failed []flushingNode
		for _, fn := range flushing {
			nr, ok := res.Nodes[strconv.Itoa(fn.nodeID)]
			if !ok || !nr.Accepted {
				if ok && nr.Code == http.StatusConflict {
					fn.client.realtime.stateMu.Lock()
					fn.client.realtime.version = StateVersion{}
					fn.client.realtime.stateMu.Unlock()
				}
				failed = append(failed, fn)
				continue
			}
			if nr.Epoch == "" || (fn.version.Epoch != "" && nr.Epoch != fn.version.Epoch) || nr.Sequence < fn.version.Sequence {
				failed = append(failed, fn)
				continue
			}
			fn.client.realtime.stateMu.Lock()
			if fn.client.realtime.version.Epoch == "" {
				fn.client.realtime.version.Epoch = nr.Epoch
			}
			if nr.Sequence > fn.client.realtime.version.Sequence {
				fn.client.realtime.version.Sequence = nr.Sequence
			}
			fn.client.realtime.stateMu.Unlock()
			fn.client.acceptTelemetry(nr.Telemetry, fn.state)
		}
		restoreDirty(failed)
		return nil
	}

	if ws != nil {
		ackCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		receipt, wsErr := ws.Request(ackCtx, "machine.report", 0, payload)
		cancel()
		if wsErr == nil && len(receipt.Raw) > 0 {
			var parsed machineReportReceipt
			if err := json.Unmarshal(receipt.Raw, &parsed); err == nil {
				agg.mu.Lock()
				agg.lastFallback = time.Time{}
				agg.mu.Unlock()
				return applyReceipt(&parsed)
			}
		}
		var remote *RemoteError
		if errors.As(wsErr, &remote) {
			restoreDirty(flushing)
			return wsErr
		}
		if ctx.Err() != nil {
			restoreDirty(flushing)
			return ctx.Err()
		}
	}

	agg.mu.Lock()
	agg.lastFallback = time.Now()
	agg.mu.Unlock()

	var parsed machineReportReceipt
	if err := c.realtimeHTTP(ctx, http.MethodPost, "/api/v2/server/machine/report", payload, &parsed); err != nil {
		restoreDirty(flushing)
		return err
	}
	return applyReceipt(&parsed)
}
