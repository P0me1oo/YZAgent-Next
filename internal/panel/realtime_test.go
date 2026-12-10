package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/gorilla/websocket"
)

func TestRealtimeHTTPPreservesEmptySnapshotsAndUsesFallbackInterval(t *testing.T) {
	var posts atomic.Int32
	var sequence atomic.Uint64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/machine/report" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		posts.Add(1)
		var body struct {
			Nodes []machineNodeReportItem `json:"nodes"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Nodes) != 1 {
			t.Errorf("expected 1 node state, got %d", len(body.Nodes))
			w.WriteHeader(400)
			return
		}
		state := body.Nodes[0].State
		if ips, ok := state["ip_connection_counts"].(map[string]interface{}); !ok || len(ips) != 0 {
			t.Error("IP 空快照丢失")
		}
		if _, ok := state["online"]; !ok {
			t.Error("空在线快照被省略")
		}
		if _, ok := state["alive"]; !ok {
			t.Error("空设备快照被省略")
		}
		ep := body.Nodes[0].Epoch
		if ep == "" {
			ep = strings.Repeat("a", 32)
		}
		seq := body.Nodes[0].Sequence
		sequence.Store(seq)
		_ = json.NewEncoder(w).Encode(machineReportReceipt{
			Accepted:           true,
			HostMetricsVersion: 1,
			Nodes: map[string]RPCReceipt{
				"1": {StateVersion: StateVersion{Epoch: ep, Sequence: seq}, Accepted: true},
			},
		})
	}))
	defer server.Close()
	mc := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1})
	mc.policy().realtimeEnabled.Store(true)
	client := mc.ForNode(1)
	state := StatePayload{IPConnectionCounts: map[int]map[string]int{}, Online: map[int]int{}, Alive: map[int][]string{}}
	if !client.StateDue() {
		t.Fatal("first sample postponed")
	}
	if err := client.PublishState(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if client.StateDue() {
		t.Fatal("prepared a disposable fallback sample")
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 {
		t.Fatal("HTTP 兜底未遵循十秒间隔")
	}
	mc.aggregator.lastFallback = time.Now().Add(-11 * time.Second)
	if !client.StateDue() {
		t.Fatal("latest sample not collected after the fallback interval")
	}
	if err := client.PublishState(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if err := mc.FlushMachineReport(context.Background(), "v6.0.0", "boot-1"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 2 || sequence.Load() != 2 {
		t.Fatal("下一次 HTTP 状态没有使用新序号")
	}
}

func TestRealtimeTrafficFallsBackWithUnchangedBatchAfterSocketCloses(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	settlements := 0
	var httpPosts atomic.Int32
	upgrader := websocket.Upgrader{}
	checkBill := func(body map[string]interface{}) {
		t.Helper()
		for field, want := range map[string]string{
			"direct_traffic": `{"1":[10,20]}`, "entry_traffic": `{"1":[30,40]}`,
			"relay_user_traffic": `{"1":{"0":[5,6]}}`, "relay_loads": `{"9":[7,8]}`,
		} {
			got, _ := json.Marshal(body[field])
			if string(got) != want {
				t.Errorf("%s = %s, want %s", field, got, want)
			}
		}
		if body["rate_version"] != "test-version" || body["traffic_accounting"] != scopedTrafficVersion || body["traffic"] != nil || body["relay_traffic"] != nil {
			t.Error("unexpected traffic contract")
		}
	}
	accept := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		if !seen[id] {
			seen[id] = true
			settlements++
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
			_ = conn.WriteJSON(wsMessage{Event: "sync.ready"})
			var message wsMessage
			if conn.ReadJSON(&message) != nil {
				return
			}
			var body map[string]interface{}
			_ = json.Unmarshal(message.Data, &body)
			checkBill(body)
			accept(body["report_id"].(string))
			return // 接收后断开，不发送确认。
		}
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/api/v2/server/report" {
			w.WriteHeader(404)
			return
		}
		httpPosts.Add(1)
		checkBill(body)
		id, _ := body["report_id"].(string)
		if id != "test-persisted-batch" {
			t.Errorf("切换通道改变了批次编号: %q", id)
		}
		if _, ok := body["alive"]; ok {
			t.Error("流量重试携带了旧在线状态")
		}
		if _, ok := body["status"]; ok {
			t.Error("流量重试携带了旧负载状态")
		}
		accept(id)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": true, "receipt": RPCReceipt{ReportID: id, Accepted: true}})
	}))
	defer server.Close()
	ready := make(chan struct{}, 1)
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", "dedicated-test", WSClientConfig{MachineID: 1}, nil, func(status WSStatusChange) {
		if status.Connected {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); ws.Run(ctx) }()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("测试长连接未就绪")
	}
	client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 1})
	client.policy().realtimeEnabled.Store(true)
	client.policy().scopedAccounting.Store(true)
	client.SetWebSocketProvider(func() *WSClient { return ws })
	err := client.ReportScopedTraffic(ctx, "test-persisted-batch", "test-version",
		map[int][2]int64{1: {10, 20}}, map[int][2]int64{1: {30, 40}},
		map[int]map[int][2]int64{1: {0: {5, 6}}}, map[int][2]int64{-9: {7, 8}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if httpPosts.Load() != 1 {
		t.Fatal("没有回退到 HTTP")
	}
	mu.Lock()
	count := settlements
	mu.Unlock()
	if count != 1 {
		t.Fatalf("同批次被模拟服务结算 %d 次", count)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("断开后长连接任务未退出")
	}
}

func TestRealtimeTrafficRequiresMatchingHTTPReceipt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": true, "receipt": RPCReceipt{ReportID: "another-batch", Accepted: true}})
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 1})
	client.policy().realtimeEnabled.Store(true)
	if err := client.reportRealtime(context.Background(), map[string]interface{}{"report_id": "expected-batch"}); err == nil {
		t.Fatal("错误批次确认不能清理待重试数据")
	}
}

func TestWSLateReceiptCannotCompleteNextRequest(t *testing.T) {
	ws := NewWSClient("", "", WSClientConfig{MachineID: 1}, nil, nil)
	ws.writeCh = make(chan wsMessage, 2)
	ws.connected.Store(true)
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := ws.Request(firstCtx, "report.traffic", 1, map[string]interface{}{"report_id": "first"})
		firstDone <- err
	}()
	first := <-ws.writeCh
	var firstBody map[string]interface{}
	_ = json.Unmarshal(first.Data, &firstBody)
	cancelFirst()
	if <-firstDone == nil {
		t.Fatal("取消的请求应保留未确认状态")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	secondDone := make(chan error, 1)
	go func() {
		_, err := ws.Request(ctx, "report.traffic", 1, map[string]interface{}{"report_id": "second"})
		secondDone <- err
	}()
	second := <-ws.writeCh
	var secondBody map[string]interface{}
	_ = json.Unmarshal(second.Data, &secondBody)
	late, _ := json.Marshal(RPCReceipt{RequestID: firstBody["request_id"].(string), NodeID: 1, ReportID: "first", Accepted: true})
	ws.receiveReceipt(wsMessage{Event: "traffic.ack", Data: late})
	select {
	case <-secondDone:
		t.Fatal("迟到确认完成了下一次请求")
	default:
	}
	correct, _ := json.Marshal(RPCReceipt{RequestID: secondBody["request_id"].(string), NodeID: 1, ReportID: "second", Accepted: true})
	ws.receiveReceipt(wsMessage{Event: "traffic.ack", Data: correct})
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
}

func TestVersionGateRejectsOlderAndRetiredBaselines(t *testing.T) {
	gate := VersionGate{}
	for _, version := range []StateVersion{{Epoch: "a", Sequence: 5}, {Epoch: "a", Sequence: 6}, {Epoch: "b", Sequence: 1}} {
		if !gate.Accept(version) {
			t.Fatal("新版本被拒绝")
		}
	}
	for _, version := range []StateVersion{{Epoch: "a", Sequence: 99}, {Epoch: "b", Sequence: 0}, {}} {
		if gate.Accept(version) {
			t.Fatal("旧版本重新生效")
		}
	}
}

func TestRealtimeRemoteErrorsKeepSocketHealthyAndResetSessionOnConflict(t *testing.T) {
	var httpStateCalls atomic.Int32
	var httpReportCalls atomic.Int32
	var stateStep atomic.Int32
	var reportStep atomic.Int32
	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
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
				var body map[string]interface{}
				_ = json.Unmarshal(msg.Data, &body)
				reqID, _ := body["request_id"].(string)
				nodeID, _ := body["node_id"].(float64)
				switch msg.Event {
				case "machine.report":
					var req struct {
						Nodes []machineNodeReportItem `json:"nodes"`
					}
					_ = json.Unmarshal(msg.Data, &req)
					switch step := stateStep.Add(1); step {
					case 1, 3:
						ep := "epoch-1"
						if step == 3 {
							ep = "epoch-2"
						}
						acks := map[string]any{}
						for _, item := range req.Nodes {
							acks[jsonNumberKey(item.NodeID)] = map[string]any{
								"accepted": true,
								"epoch":    ep,
								"sequence": item.Sequence,
							}
						}
						ack, _ := json.Marshal(map[string]any{
							"request_id": reqID,
							"node_id":    0,
							"accepted":   true,
							"nodes":      acks,
						})
						_ = conn.WriteJSON(wsMessage{Event: "machine.report.ack", Data: ack})
					case 2:
						ack, _ := json.Marshal(map[string]any{
							"request_id": reqID,
							"node_id":    0,
							"accepted":   true,
							"nodes": map[string]any{
								"1": map[string]any{"accepted": false, "code": http.StatusConflict},
							},
						})
						_ = conn.WriteJSON(wsMessage{Event: "machine.report.ack", Data: ack})
					default:
						rej, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: 0, Code: http.StatusBadRequest})
						_ = conn.WriteJSON(wsMessage{Event: "machine.report.error", Data: rej})
					}
				case "report.traffic":
					reportID, _ := body["report_id"].(string)
					if reportStep.Add(1) == 1 {
						rej, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: int(nodeID), ReportID: reportID, Code: http.StatusConflict})
						_ = conn.WriteJSON(wsMessage{Event: "traffic.error", Data: rej})
					} else {
						ack, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: int(nodeID), ReportID: reportID, Accepted: true})
						_ = conn.WriteJSON(wsMessage{Event: "traffic.ack", Data: ack})
					}
				}
			}
		case "/api/v2/server/machine/report":
			httpStateCalls.Add(1)
			w.WriteHeader(http.StatusConflict)
		case "/api/v2/server/report":
			httpReportCalls.Add(1)
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ready := make(chan struct{}, 1)
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", "test-token", WSClientConfig{MachineID: 1}, nil, func(st WSStatusChange) {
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
		t.Fatal("websocket not ready")
	}

	mc := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1, Token: "test-token"})
	mc.policy().realtimeEnabled.Store(true)
	mc.policy().scopedAccounting.Store(true)
	mc.SetWebSocketProvider(func() *WSClient { return ws })
	client := mc.ForNode(1)

	_ = client.PublishState(ctx, StatePayload{})
	if err := mc.FlushMachineReport(ctx, "v6.0.0", "boot-1"); err != nil {
		t.Fatalf("first FlushMachineReport failed: %v", err)
	}

	// Node 409 inside machine.report.ack resets local node session version without quarantining WS or hitting HTTP.
	_ = client.PublishState(ctx, StatePayload{})
	if err := mc.FlushMachineReport(ctx, "v6.0.0", "boot-1"); err != nil {
		t.Fatalf("second FlushMachineReport failed: %v", err)
	}
	if httpStateCalls.Load() != 0 {
		t.Fatalf("409 over WS should not resend state via HTTP, got %d HTTP calls", httpStateCalls.Load())
	}
	if client.realtimeSocket() == nil || !client.StateDue() {
		t.Fatal("healthy websocket was quarantined or StateDue throttled after 409")
	}
	if client.realtime.version.Epoch != "" {
		t.Fatalf("expected local runtime session reset on 409, got %+v", client.realtime.version)
	}

	// Next FlushMachineReport re-establishes epoch via run over the same healthy WS.
	if err := mc.FlushMachineReport(ctx, "v6.0.0", "boot-1"); err != nil {
		t.Fatalf("FlushMachineReport after 409 reset failed: %v", err)
	}
	if client.realtime.version.Epoch != "epoch-2" {
		t.Fatalf("expected re-established epoch-2, version=%+v", client.realtime.version)
	}

	// Non-409 business error (400) also preserves socket health and skips HTTP resend.
	_ = client.PublishState(ctx, StatePayload{})
	err := mc.FlushMachineReport(ctx, "v6.0.0", "boot-1")
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 RemoteError, got %v", err)
	}
	if httpStateCalls.Load() != 0 || client.realtimeSocket() == nil {
		t.Fatal("400 over WS quarantined socket or resent via HTTP")
	}

	// Traffic business rejection over WS also preserves socket health and skips HTTP resend.
	err = client.ReportScopedTraffic(ctx, "batch-conflict", "test-version", map[int][2]int64{1: {10, 20}}, nil, nil, nil, nil)
	if !errors.As(err, &remote) || remote.Code != http.StatusConflict {
		t.Fatalf("expected traffic 409 RemoteError, got %v", err)
	}
	if httpReportCalls.Load() != 0 || client.realtimeSocket() == nil {
		t.Fatal("traffic RemoteError over WS quarantined socket or resent via HTTP")
	}
	if err := client.ReportScopedTraffic(ctx, "batch-ok", "test-version", map[int][2]int64{1: {30, 40}}, nil, nil, nil, nil); err != nil {
		t.Fatalf("subsequent traffic report over same WS failed: %v", err)
	}
	if httpReportCalls.Load() != 0 {
		t.Fatalf("expected traffic report to succeed over WS without HTTP fallback, got %d HTTP calls", httpReportCalls.Load())
	}

	cancel()
	<-done
}
