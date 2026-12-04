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
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/v2/server/realtime/begin":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": StateVersion{Epoch: strings.Repeat("a", 32)}})
		case "/api/v2/server/realtime/state":
			posts.Add(1)
			state, ok := body["state"].(map[string]interface{})
			if !ok {
				t.Error("没有状态对象")
				w.WriteHeader(400)
				return
			}
			if ips, ok := state["ip_connection_counts"].(map[string]interface{}); !ok || len(ips) != 0 {
				t.Error("IP 空快照丢失")
			}
			if _, ok := state["connection_counts"]; !ok {
				t.Error("空连接快照被省略")
			}
			if _, ok := state["alive"]; !ok {
				t.Error("空设备快照被省略")
			}
			if speeds, ok := state["user_speeds"].(map[string]interface{}); !ok || len(speeds) != 0 {
				t.Error("空网速快照未保留")
			}
			seq := uint64(body["sequence"].(float64))
			sequence.Store(seq)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": RPCReceipt{StateVersion: StateVersion{Epoch: body["epoch"].(string), Sequence: seq}, Accepted: true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 1})
	client.realtime.enabled.Store(true)
	state := StatePayload{IPConnectionCounts: map[int]map[string]int{}, Alive: map[int][]string{}, ConnectionCounts: map[int]int{}, UserSpeeds: map[int][2]int64{}}
	if !client.StateDue() {
		t.Fatal("first sample postponed")
	}
	if err := client.PublishState(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if client.StateDue() {
		t.Fatal("prepared a disposable fallback sample")
	}
	if err := client.PublishState(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 {
		t.Fatal("HTTP 兜底未遵循十秒间隔")
	}
	client.realtime.lastFallback = time.Now().Add(-11 * time.Second)
	if !client.StateDue() {
		t.Fatal("latest sample not collected after the fallback interval")
	}
	if err := client.PublishState(context.Background(), state); err != nil {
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
		if body["traffic_accounting"] != scopedTrafficVersion || body["traffic"] != nil || body["relay_traffic"] != nil {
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
	client.realtime.enabled.Store(true)
	client.scopedAccounting.Store(true)
	client.SetWebSocketProvider(func() *WSClient { return ws })
	err := client.ReportScopedTraffic(ctx, "test-persisted-batch",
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
	client.realtime.enabled.Store(true)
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
	var beginCalls atomic.Int32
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
				nodeID := int(body["node_id"].(float64))
				switch msg.Event {
				case "runtime.state":
					switch stateStep.Add(1) {
					case 1, 3:
						epoch, _ := body["epoch"].(string)
						seq := uint64(body["sequence"].(float64))
						ack, _ := json.Marshal(RPCReceipt{
							RequestID:    reqID,
							NodeID:       nodeID,
							StateVersion: StateVersion{Epoch: epoch, Sequence: seq},
							Accepted:     true,
						})
						_ = conn.WriteJSON(wsMessage{Event: "state.ack", Data: ack})
					case 2:
						rej, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: nodeID, Code: http.StatusConflict})
						_ = conn.WriteJSON(wsMessage{Event: "state.error", Data: rej})
					default:
						rej, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: nodeID, Code: http.StatusBadRequest})
						_ = conn.WriteJSON(wsMessage{Event: "state.error", Data: rej})
					}
				case "report.traffic":
					reportID, _ := body["report_id"].(string)
					if reportStep.Add(1) == 1 {
						rej, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: nodeID, ReportID: reportID, Code: http.StatusConflict})
						_ = conn.WriteJSON(wsMessage{Event: "traffic.error", Data: rej})
					} else {
						ack, _ := json.Marshal(RPCReceipt{RequestID: reqID, NodeID: nodeID, ReportID: reportID, Accepted: true})
						_ = conn.WriteJSON(wsMessage{Event: "traffic.ack", Data: ack})
					}
				}
			}
		case "/api/v2/server/realtime/begin":
			n := beginCalls.Add(1)
			epoch := "epoch-1"
			if n > 1 {
				epoch = "epoch-2"
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": StateVersion{Epoch: epoch}})
		case "/api/v2/server/realtime/state":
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

	client := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1, NodeID: 1, Token: "test-token"})
	client.realtime.enabled.Store(true)
	client.scopedAccounting.Store(true)
	client.SetWebSocketProvider(func() *WSClient { return ws })

	if err := client.PublishState(ctx, StatePayload{}); err != nil {
		t.Fatalf("first PublishState failed: %v", err)
	}

	// 409 over WS must clear local session version without quarantining WS or hitting HTTP /state.
	err := client.PublishState(ctx, StatePayload{})
	var remote *RemoteError
	if !errors.As(err, &remote) || remote.Code != http.StatusConflict {
		t.Fatalf("expected 409 RemoteError, got %v", err)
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

	// Next PublishState re-handshakes begin and immediately uses the same healthy WS.
	if err := client.PublishState(ctx, StatePayload{}); err != nil {
		t.Fatalf("PublishState after 409 re-handshake failed: %v", err)
	}
	if beginCalls.Load() != 2 || client.realtime.version.Epoch != "epoch-2" {
		t.Fatalf("expected second begin handshake to epoch-2, begins=%d version=%+v", beginCalls.Load(), client.realtime.version)
	}

	// Non-409 business error (400) also preserves socket health and skips HTTP resend.
	err = client.PublishState(ctx, StatePayload{})
	if !errors.As(err, &remote) || remote.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 RemoteError, got %v", err)
	}
	if httpStateCalls.Load() != 0 || client.realtimeSocket() == nil {
		t.Fatal("400 over WS quarantined socket or resent via HTTP")
	}

	// Traffic business rejection over WS also preserves socket health and skips HTTP resend.
	err = client.ReportScopedTraffic(ctx, "batch-conflict", map[int][2]int64{1: {10, 20}}, nil, nil, nil, nil)
	if !errors.As(err, &remote) || remote.Code != http.StatusConflict {
		t.Fatalf("expected traffic 409 RemoteError, got %v", err)
	}
	if httpReportCalls.Load() != 0 || client.realtimeSocket() == nil {
		t.Fatal("traffic RemoteError over WS quarantined socket or resent via HTTP")
	}
	if err := client.ReportScopedTraffic(ctx, "batch-ok", map[int][2]int64{1: {30, 40}}, nil, nil, nil, nil); err != nil {
		t.Fatalf("subsequent traffic report over same WS failed: %v", err)
	}
	if httpReportCalls.Load() != 0 {
		t.Fatalf("expected traffic report to succeed over WS without HTTP fallback, got %d HTTP calls", httpReportCalls.Load())
	}

	cancel()
	<-done
}
