package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/gorilla/websocket"
)

func TestMachineReportCoalescesNodesDistributesTelemetryAndHandlesConflict(t *testing.T) {
	var wsReports atomic.Int32
	var httpReports atomic.Int32
	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/machine/report":
			httpReports.Add(1)
			var req struct {
				Nodes []machineNodeReportItem `json:"nodes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			acks := make(map[string]RPCReceipt, len(req.Nodes))
			for _, item := range req.Nodes {
				ep := item.Epoch
				if ep == "" {
					ep = "http-epoch"
				}
				acks[jsonNumberKey(item.NodeID)] = RPCReceipt{
					Accepted:     true,
					StateVersion: StateVersion{Epoch: ep, Sequence: item.Sequence},
				}
			}
			_ = json.NewEncoder(w).Encode(machineReportReceipt{
				Accepted:           true,
				HostMetricsVersion: 1,
				Nodes:              acks,
			})
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
			_ = conn.WriteJSON(wsMessage{Event: "sync.ready"})
			for {
				var msg wsMessage
				if conn.ReadJSON(&msg) != nil {
					return
				}
				if msg.Event != "machine.report" {
					t.Errorf("unexpected ws event %s", msg.Event)
					return
				}
				step := wsReports.Add(1)
				var req struct {
					RequestID string                  `json:"request_id"`
					BootID    string                  `json:"boot_id"`
					Version   string                  `json:"version"`
					Host      json.RawMessage         `json:"host_metrics"`
					Nodes     []machineNodeReportItem `json:"nodes"`
				}
				_ = json.Unmarshal(msg.Data, &req)
				acks := make(map[string]any, len(req.Nodes))
				for _, item := range req.Nodes {
					if step == 2 && item.NodeID == 2 {
						acks[jsonNumberKey(item.NodeID)] = map[string]any{
							"accepted": false,
							"code":     http.StatusConflict,
						}
						continue
					}
					ep := item.Epoch
					if ep == "" {
						ep = "epoch-node-" + jsonNumberKey(item.NodeID)
						if step >= 3 && item.NodeID == 2 {
							ep = "epoch-node-2-reset"
						}
					}
					acks[jsonNumberKey(item.NodeID)] = map[string]any{
						"accepted": true,
						"epoch":    ep,
						"sequence": item.Sequence,
						"telemetry": TelemetryDemand{
							DetailInterval:    60,
							LeaseSeconds:      60,
							OmitDeviceDetails: true,
							UserUsageVersion:  1,
							UserUsageIDs:      []int{item.NodeID * 10},
						},
					}
				}
				ackData, _ := json.Marshal(map[string]any{
					"request_id":           req.RequestID,
					"node_id":              0,
					"accepted":             true,
					"host_metrics_version": 1,
					"nodes":                acks,
				})
				_ = conn.WriteJSON(wsMessage{Event: "machine.report.ack", Data: ackData})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ready := make(chan struct{}, 1)
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", "tok", WSClientConfig{MachineID: 1}, nil, func(st WSStatusChange) {
		if st.Connected {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); ws.Run(ctx) }()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("ws not ready")
	}

	var wakes atomic.Int32
	machineClient := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1, Token: "tok"})
	machineClient.policy().realtimeEnabled.Store(true)
	machineClient.SetWebSocketProvider(func() *WSClient { return ws })
	machineClient.EnableMachineReport(func() { wakes.Add(1) })

	node1 := machineClient.ForNode(1)
	node2 := machineClient.ForNode(2)

	count1, count2 := 3, 5
	ops := map[string]any{"run": "r1", "runtime": "running", "control": map[string]any{"epoch": "ce", "sequence": 1}}
	if err := node1.PublishState(ctx, StatePayload{OnlineCount: &count1, Operations: ops}); err != nil {
		t.Fatal(err)
	}
	if err := node2.PublishState(ctx, StatePayload{OnlineCount: &count2, Operations: ops}); err != nil {
		t.Fatal(err)
	}
	if wakes.Load() != 2 {
		t.Fatalf("initial node reports should trigger urgent wake, got %d", wakes.Load())
	}

	if err := machineClient.FlushMachineReport(ctx, "v2.60.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if ids, ok := node1.UserUsageDemand(); !ok || len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("node1 did not receive telemetry lease: %v %v", ids, ok)
	}
	if ids, ok := node2.UserUsageDemand(); !ok || len(ids) != 1 || ids[0] != 20 {
		t.Fatalf("node2 did not receive telemetry lease: %v %v", ids, ok)
	}

	// Steady-state ticks with unchanged operations and no UserUsage must NOT wake urgently.
	wakes.Store(0)
	_ = node1.PublishState(ctx, StatePayload{OnlineCount: &count1, Operations: ops})
	_ = node2.PublishState(ctx, StatePayload{OnlineCount: &count2, Operations: ops})
	if wakes.Load() != 0 {
		t.Fatalf("steady-state ticks should coalesce quietly without urgent wake, got %d", wakes.Load())
	}

	// Step 2 returns 409 conflict on node2 only; node2 resets epoch while node1 stays intact.
	if err := machineClient.FlushMachineReport(ctx, "v2.60.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if node1.realtime.version.Epoch != "epoch-node-1" {
		t.Fatalf("node1 epoch changed unexpectedly: %+v", node1.realtime.version)
	}
	if node2.realtime.version.Epoch != "" {
		t.Fatalf("node2 epoch should reset on 409, got %+v", node2.realtime.version)
	}

	// Step 3 re-establishes node2 automatically via run without extra HTTP calls.
	if err := machineClient.FlushMachineReport(ctx, "v2.60.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if node2.realtime.version.Epoch != "epoch-node-2-reset" {
		t.Fatalf("node2 did not re-establish epoch after 409, got %+v", node2.realtime.version)
	}

	// UserUsage batch triggers immediate wake.
	wakes.Store(0)
	_ = node1.PublishState(ctx, StatePayload{
		OnlineCount: &count1,
		Operations:  ops,
		UserUsage:   &UserUsageBatch{SampledAt: time.Now().Unix(), Users: map[int]UserUsage{10: {}}},
	})
	if wakes.Load() != 1 {
		t.Fatalf("UserUsage sample must trigger urgent wake, got %d", wakes.Load())
	}

	// Disconnect WS and verify HTTP fallback + 10s quiet window.
	cancel()
	<-done
	bg := context.Background()
	if err := machineClient.FlushMachineReport(bg, "v2.60.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if httpReports.Load() != 1 {
		t.Fatalf("expected 1 HTTP fallback report, got %d", httpReports.Load())
	}
	if machineClient.MachineReportDue() || node1.StateDue() {
		t.Fatal("HTTP fallback should enforce 10s quiet window")
	}
}

func TestAdaptiveReportIntervalSwitching(t *testing.T) {
	c := NewClient(config.PanelConfig{URL: "http://127.0.0.1:1", MachineID: 1, Token: "tok"})
	other := NewClient(config.PanelConfig{URL: "http://127.0.0.1:2", MachineID: 2, Token: "tok2"})
	var observed []time.Duration
	c.SetReportIntervalHandler(func(d time.Duration) {
		observed = append(observed, d)
	})
	if got := c.ReportInterval(); got != 3*time.Second {
		t.Fatalf("default report interval = %v, want 3s", got)
	}

	if !c.ApplyReportIntervalSeconds(1) {
		t.Fatal("expected ApplyReportIntervalSeconds(1) to report change")
	}
	if got := c.ReportInterval(); got != time.Second {
		t.Fatalf("after 1s switch: client=%v", got)
	}
	// Another panel instance remaining at 3s must not overwrite c's 1s cadence.
	other.ApplyReportIntervalSeconds(3)
	if got := c.ReportInterval(); got != time.Second || c.ForNode(1).ReportInterval() != time.Second {
		t.Fatalf("multi-instance interval interference: root=%v child=%v", got, c.ForNode(1).ReportInterval())
	}
	if c.ApplyReportIntervalSeconds(1) {
		t.Fatal("duplicate interval should be no-op")
	}
	if !c.ApplyReportIntervalSeconds(3) {
		t.Fatal("expected ApplyReportIntervalSeconds(3) to report change")
	}
	if len(observed) != 2 || observed[0] != time.Second || observed[1] != 3*time.Second {
		t.Fatalf("unexpected callback transitions: %v", observed)
	}
}

func jsonNumberKey(id int) string {
	data, _ := json.Marshal(id)
	return string(data)
}

func TestStageNodeStatePreservesDirtyUserUsageAndMetricsAcrossRoutineTicks(t *testing.T) {
	var attempts atomic.Int32
	var receivedUsage atomic.Bool
	var receivedMetrics atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := attempts.Add(1)
		if attempt == 1 {
			// Simulate transient network/server failure during first flush.
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Nodes []struct {
				NodeID   int          `json:"node_id"`
				Sequence uint64       `json:"sequence"`
				State    StatePayload `json:"state"`
			} `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		acks := make(map[string]RPCReceipt, len(req.Nodes))
		for _, item := range req.Nodes {
			if item.State.UserUsage != nil && len(item.State.UserUsage.Users) == 1 {
				receivedUsage.Store(true)
			}
			if item.State.Metrics != nil {
				receivedMetrics.Store(true)
			}
			acks[jsonNumberKey(item.NodeID)] = RPCReceipt{
				Accepted:     true,
				StateVersion: StateVersion{Epoch: "ep-preserve", Sequence: item.Sequence},
			}
		}
		_ = json.NewEncoder(w).Encode(machineReportReceipt{
			Accepted:           true,
			HostMetricsVersion: 1,
			Nodes:              acks,
		})
	}))
	defer server.Close()

	root := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1, Token: "tok"})
	root.policy().realtimeEnabled.Store(true)
	root.EnableMachineReport(nil)
	node := root.ForNode(1)

	count := 2
	conns := 3
	ops := map[string]any{"run": "run-preserve", "runtime": "running"}
	// 1. Urgent state arrives with UserUsage and Metrics.
	_ = node.PublishState(t.Context(), StatePayload{
		OnlineCount: &count,
		Operations:  ops,
		UserUsage:   &UserUsageBatch{SampledAt: time.Now().Unix(), Users: map[int]UserUsage{42: {Connections: &conns}}},
		Metrics:     map[string]any{"scheduling": []any{}},
	})
	// 2. Routine 1s state tick arrives BEFORE flush without UserUsage or Metrics.
	_ = node.PublishState(t.Context(), StatePayload{
		OnlineCount: &count,
		Operations:  ops,
	})

	// 3. First flush fails with 503; simulate another routine tick arriving before retry.
	if err := root.FlushMachineReport(t.Context(), "v6.0.0", "boot-1"); err == nil {
		t.Fatal("expected first flush to fail with 503")
	}
	_ = node.PublishState(t.Context(), StatePayload{
		OnlineCount: &count,
		Operations:  ops,
	})

	// 4. Bypass 10s HTTP fallback cooldown for immediate white-box retry; second flush must still carry un-flushed UserUsage and Metrics.
	root.aggregator.mu.Lock()
	root.aggregator.lastFallback = time.Time{}
	root.aggregator.mu.Unlock()
	if err := root.FlushMachineReport(t.Context(), "v6.0.0", "boot-1"); err != nil {
		t.Fatalf("second flush failed: %v", err)
	}
	if !receivedUsage.Load() || !receivedMetrics.Load() {
		t.Fatalf("un-flushed telemetry lost across routine ticks / failed flush: usage=%v metrics=%v",
			receivedUsage.Load(), receivedMetrics.Load())
	}
}
