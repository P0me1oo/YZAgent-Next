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
)

func TestTelemetryDemandLeaseAndCompatibility(t *testing.T) {
	c := &Client{}
	check := func(details bool) {
		t.Helper()
		if d := c.TelemetryNeeds(); d != details {
			t.Fatalf("采样需求 = %v，预期 %v", d, details)
		}
	}
	check(true)
	idle := &TelemetryDemand{DetailInterval: 60, LeaseSeconds: 30}
	c.acceptTelemetry(idle, StatePayload{})
	check(true)
	c.acceptTelemetry(idle, StatePayload{Metrics: map[string]interface{}{"scheduling_probes": []interface{}{}}})
	check(false)
	c.realtime.lastDetail.Store(time.Now().Add(-61 * time.Second).UnixNano())
	check(true)
	c.acceptTelemetry(&TelemetryDemand{DetailInterval: 1, LeaseSeconds: 30}, StatePayload{Metrics: map[string]interface{}{}})
	check(true)
	c.acceptTelemetry(idle, StatePayload{Metrics: map[string]interface{}{}})
	c.realtime.telemetry.Store(&telemetryLease{demand: *idle, until: time.Now().Add(-time.Second)})
	check(true)
	c.acceptTelemetry(nil, StatePayload{})
	check(true)
	c.acceptTelemetry(&TelemetryDemand{DetailInterval: 999, LeaseSeconds: 30}, StatePayload{})
	check(true)
}

func TestDeviceDetailLeaseExpiresAndLegacyReceiptRestoresSnapshots(t *testing.T) {
	c := &Client{}
	demand := &TelemetryDemand{DetailInterval: 60, LeaseSeconds: 60, OmitDeviceDetails: true}
	if c.OmitDeviceDetails() {
		t.Fatal("new connection skipped device snapshots")
	}
	c.acceptTelemetry(demand, StatePayload{})
	if !c.OmitDeviceDetails() {
		t.Fatal("device detail opt-out ignored")
	}
	c.realtime.telemetry.Store(&telemetryLease{demand: *demand, until: time.Now().Add(-time.Second)})
	if c.OmitDeviceDetails() {
		t.Fatal("expired opt-out skipped device snapshots")
	}
	c.acceptTelemetry(demand, StatePayload{})
	c.acceptTelemetry(nil, StatePayload{})
	if c.OmitDeviceDetails() {
		t.Fatal("old panel did not receive device snapshots")
	}
}

func TestTelemetryHTTPAcknowledgementControlsNextSample(t *testing.T) {
	var watching atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/machine/report" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Nodes []machineNodeReportItem `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Nodes) != 1 {
			t.Errorf("unexpected machine report body: %v %+v", err, body)
		}
		interval := 60
		if watching.Load() {
			interval = 1
		}
		n := body.Nodes[0]
		ep := n.Epoch
		if ep == "" {
			ep = strings.Repeat("a", 32)
		}
		_ = json.NewEncoder(w).Encode(machineReportReceipt{
			Accepted:           true,
			HostMetricsVersion: 1,
			Nodes: map[string]RPCReceipt{
				"1": {
					StateVersion: StateVersion{Epoch: ep, Sequence: n.Sequence},
					Accepted:     true,
					Telemetry:    &TelemetryDemand{DetailInterval: interval, LeaseSeconds: 30},
				},
			},
		})
	}))
	defer server.Close()
	mc := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1})
	mc.policy().realtimeEnabled.Store(true)
	c := mc.ForNode(1)
	if err := c.PublishState(context.Background(), StatePayload{Metrics: map[string]interface{}{"scheduling_probes": []interface{}{}}}); err != nil {
		t.Fatal(err)
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if c.TelemetryNeeds() {
		t.Fatal("空闲确认未停止高频展示")
	}
	watching.Store(true)
	mc.aggregator.lastFallback = time.Now().Add(-11 * time.Second)
	if err := c.PublishState(context.Background(), StatePayload{}); err != nil {
		t.Fatal(err)
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if !c.TelemetryNeeds() {
		t.Fatal("HTTP 订阅确认未恢复展示")
	}
}

func TestRejectedHeartbeatImmediatelyRestoresFullTelemetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}))
	defer server.Close()
	mc := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1})
	mc.policy().realtimeEnabled.Store(true)
	c := mc.ForNode(1)
	c.realtime.version = StateVersion{Epoch: strings.Repeat("a", 32)}
	c.acceptTelemetry(&TelemetryDemand{DetailInterval: 60, LeaseSeconds: 30}, StatePayload{Metrics: map[string]interface{}{}})
	before := c.realtime.lastDetail.Load()
	if err := c.PublishState(context.Background(), StatePayload{}); err != nil {
		t.Fatal(err)
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err == nil {
		t.Fatal("错误确认被接受")
	}
	if !c.TelemetryNeeds() {
		t.Fatal("面板拒绝后未立即恢复完整采样")
	}
	if c.realtime.lastDetail.Load() != before {
		t.Fatal("未确认的报告更新了采样时间")
	}
}

func TestTelemetryReceiptsAreIsolatedOnSharedMachineSocket(t *testing.T) {
	ws := NewWSClient("", "", WSClientConfig{MachineID: 1}, nil, nil)
	ws.writeCh = make(chan wsMessage, 2)
	ws.connected.Store(true)
	mc := NewClient(config.PanelConfig{MachineID: 1})
	mc.policy().realtimeEnabled.Store(true)
	mc.SetWebSocketProvider(func() *WSClient { return ws })
	node1 := mc.ForNode(1)
	node2 := mc.ForNode(2)
	for _, c := range []*Client{node1, node2} {
		c.realtime.version = StateVersion{Epoch: strings.Repeat("a", 32)}
		if err := c.PublishState(t.Context(), StatePayload{Metrics: map[string]interface{}{"scheduling_probes": []interface{}{}}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- mc.FlushMachineReport(ctx, "v6.0.0", "boot-1")
	}()
	var msg wsMessage
	select {
	case msg = <-ws.writeCh:
	case <-ctx.Done():
		t.Fatal("没有发送状态")
	}
	var req struct {
		RequestID string                  `json:"request_id"`
		Nodes     []machineNodeReportItem `json:"nodes"`
	}
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		t.Fatal(err)
	}
	acks := make(map[string]RPCReceipt, len(req.Nodes))
	for _, item := range req.Nodes {
		detailInterval := 60
		if item.NodeID == 2 {
			detailInterval = 1
		}
		acks[jsonNumberKey(item.NodeID)] = RPCReceipt{
			Accepted:     true,
			StateVersion: StateVersion{Epoch: item.Epoch, Sequence: item.Sequence},
			Telemetry:    &TelemetryDemand{DetailInterval: detailInterval, LeaseSeconds: 30},
		}
	}
	body, err := json.Marshal(map[string]any{
		"request_id":           req.RequestID,
		"node_id":              0,
		"accepted":             true,
		"host_metrics_version": 1,
		"nodes":                acks,
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.receiveReceipt(wsMessage{Event: "machine.report.ack", Data: body})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if node1.TelemetryNeeds() {
		t.Fatal("节点 2 的高频订阅错误开启了节点 1 的详细采样")
	}
	if !node2.TelemetryNeeds() {
		t.Fatal("节点 2 的详细采样确认没有生效")
	}
}

func TestIdleStateRetainsEmptyBusinessSnapshots(t *testing.T) {
	state := StatePayload{Alive: map[int][]string{}, Online: map[int]int{}, IPConnectionCounts: map[int]map[string]int{}}
	data := state.mapValue()
	for _, key := range []string{"alive", "online", "ip_connection_counts"} {
		if _, ok := data[key]; !ok {
			t.Fatalf("必要的空快照被省略：%s", key)
		}
	}
	for _, key := range []string{"metrics", "user_usage"} {
		if _, ok := data[key]; ok {
			t.Fatalf("无人查看时仍发送展示数据：%s", key)
		}
	}
}
