package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/service"
	"github.com/gorilla/websocket"
)

func TestOrchestratorAggregatesFailureRecoveryAndRemoval(t *testing.T) {
	orchestrator := &Orchestrator{
		nodeStatuses: make(map[int]service.RuntimeStatus),
	}
	var statuses []service.RuntimeStatus
	orchestrator.SetStatusHandler(func(status service.RuntimeStatus) {
		statuses = append(statuses, status)
	})

	orchestrator.setNodeStatus(1, service.RuntimeStarting)
	orchestrator.setNodeStatus(2, service.RuntimeStarting)
	orchestrator.setNodeStatus(1, service.RuntimeRunning)
	if got := statuses[len(statuses)-1]; got != service.RuntimeStarting {
		t.Fatalf("aggregate while node 2 starts = %q, want starting", got)
	}

	orchestrator.setNodeStatus(2, service.RuntimeFailed)
	if got := statuses[len(statuses)-1]; got != service.RuntimeFailed {
		t.Fatalf("aggregate after node failure = %q, want failed", got)
	}

	orchestrator.setNodeStatus(2, service.RuntimeStarting)
	orchestrator.setNodeStatus(2, service.RuntimeRunning)
	if got := statuses[len(statuses)-1]; got != service.RuntimeRunning {
		t.Fatalf("aggregate after recovery = %q, want running", got)
	}

	orchestrator.setNodeStatus(2, service.RuntimeFailed)
	orchestrator.reconcileNodeStatuses(map[int]panel.MachineNode{
		1: {ID: 1},
	})
	if got := statuses[len(statuses)-1]; got != service.RuntimeRunning {
		t.Fatalf("aggregate after failed node removal = %q, want running", got)
	}
}

func TestFinishNodeRemovesFailedHandleForRetry(t *testing.T) {
	done := make(chan struct{})
	orchestrator := &Orchestrator{
		nodes:        make(map[int]*nodeHandle),
		nodeStatuses: make(map[int]service.RuntimeStatus),
	}
	orchestrator.nodes[7] = &nodeHandle{done: done}

	orchestrator.finishNode(7, done, errors.New("start failed"))

	if _, ok := orchestrator.nodes[7]; ok {
		t.Fatal("failed node handle remained registered and would block rediscovery retry")
	}
	if got := orchestrator.nodeStatuses[7]; got != service.RuntimeFailed {
		t.Fatalf("failed node status = %q, want failed", got)
	}
}

func TestWSHandshakeDelayExponentialSchedule(t *testing.T) {
	want := []time.Duration{10 * time.Second, 20 * time.Second, 60 * time.Second, 60 * time.Second}
	for i, expected := range want {
		if got := wsHandshakeDelay(i); got != expected {
			t.Fatalf("wsHandshakeDelay(%d) = %v, want %v", i, got, expected)
		}
	}
}

func TestSlowNodeSyncDoesNotDelayOtherNodes(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var mu sync.Mutex
	requests := make(map[int]int)
	legacyConfigCalls := 0
	handshakeCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/config":
			mu.Lock()
			legacyConfigCalls++
			mu.Unlock()
			http.Error(w, "legacy config endpoint removed", http.StatusGone)
		case "/api/v2/server/handshake":
			mu.Lock()
			handshakeCalls++
			mu.Unlock()
			fmt.Fprint(w, `{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true},"settings":{"push_interval":60,"pull_interval":60},"websocket":{"enabled":false}}`)
		case "/api/v2/server/realtime/sync":
			id, _ := strconv.Atoi(r.Header.Get("X-YZ-Node-ID"))
			mu.Lock()
			requests[id]++
			first := requests[id] == 1
			mu.Unlock()
			if id == 1 && first {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			fmt.Fprintf(w, `{"data":{"control":{"epoch":"test","sequence":1,"node_id":%d,"config":{"protocol":"vless","server_port":%d},"users":[]}}}`, id, 10000+id)
		case "/api/v2/server/machine/report":
			fmt.Fprint(w, `{"accepted":true,"host_metrics_version":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := &config.Config{InstanceID: "startup-test", Panel: config.PanelConfig{URL: server.URL}, Machine: &config.MachineConfig{MachineID: 1, Token: "test"}, Kernel: config.KernelConfig{Type: "xray", ConfigDir: t.TempDir()}, Node: config.NodeConfig{TrackInterval: 60}, WS: config.WSConfig{DiscoveryInterval: 60}}
	o := New(cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := o.client.HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		o.startNodes(ctx, []panel.MachineNode{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}})
		close(done)
	}()
	<-entered
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		o.statusMu.Lock()
		ready := o.nodeStatuses[2] == service.RuntimeRunning && o.nodeStatuses[5] == service.RuntimeRunning
		o.statusMu.Unlock()
		if ready {
			break
		}
		select {
		case <-deadline.C:
			cancel()
			unblock()
			<-done
			o.stopAll()
			t.Fatal("慢节点串行阻塞其他节点")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	unblock()
	<-done
	node1Timer := time.NewTimer(5 * time.Second)
	defer node1Timer.Stop()
	for {
		o.statusMu.Lock()
		node1Ready := o.nodeStatuses[1] == service.RuntimeRunning
		o.statusMu.Unlock()
		if node1Ready {
			break
		}
		select {
		case <-node1Timer.C:
			cancel()
			o.stopAll()
			t.Fatal("释放阻塞后节点 1 未进入运行状态")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	o.stopAll()
	mu.Lock()
	defer mu.Unlock()
	if legacyConfigCalls != 0 {
		t.Fatalf("不应再调用旧 /api/v2/server/config 接口，实际调用 %d 次", legacyConfigCalls)
	}
	if handshakeCalls != 1 {
		t.Fatalf("机器与 5 个节点应共享单次握手，实际 /handshake 调用 %d 次", handshakeCalls)
	}
	for id := 1; id <= 5; id++ {
		if requests[id] != 1 {
			t.Fatalf("节点 %d 初始同步次数 = %d，预期 1", id, requests[id])
		}
	}
}

func TestColdStartWithSharedWSAvoidsDuplicateHandshakeNodesAndSync(t *testing.T) {
	var handshakes, machineNodes, nodeSyncs atomic.Int32
	upgrader := websocket.Upgrader{}
	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/machine/nodes":
			machineNodes.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"base_config": map[string]any{"pull_interval": 60, "push_interval": 60},
				"nodes":       []map[string]any{{"id": 1, "name": "n1", "type": "vless"}},
			})
		case "/api/v2/server/handshake":
			handshakes.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"traffic_accounting": "scoped-v2",
				"realtime":           map[string]any{"version": 1, "traffic_ack": true},
				"settings":           map[string]any{"pull_interval": 60, "push_interval": 60},
				"websocket":          map[string]any{"enabled": true, "ws_url": strings.Replace(serverURL, "http", "ws", 1) + "/ws"},
			})
		case "/api/v2/server/realtime/sync":
			nodeSyncs.Add(1)
			fmt.Fprint(w, `{"data":{"control":{"epoch":"e1","sequence":1,"node_id":1,"config":{"protocol":"vless","server_port":19001},"users":[]}}}`)
		case "/api/v2/server/machine/forwarding":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": 1}})
		case "/api/v2/server/machine/report":
			fmt.Fprint(w, `{"accepted":true,"host_metrics_version":1}`)
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"event": "auth.success"})
			_ = conn.WriteJSON(map[string]any{
				"event": "sync.snapshot",
				"data": map[string]any{
					"epoch":    "e1",
					"sequence": 1,
					"node_id":  1,
					"config":   map[string]any{"protocol": "vless", "server_port": 19001},
					"users":    []any{},
				},
			})
			_ = conn.WriteJSON(map[string]any{"event": "sync.ready"})
			for {
				var msg struct {
					Event string          `json:"event"`
					Data  json.RawMessage `json:"data"`
				}
				if err := conn.ReadJSON(&msg); err != nil {
					return
				}
				switch msg.Event {
				case "machine.report":
					var req struct {
						RequestID string `json:"request_id"`
						Nodes     []struct {
							NodeID   int    `json:"node_id"`
							Epoch    string `json:"epoch"`
							Sequence uint64 `json:"sequence"`
						} `json:"nodes"`
					}
					_ = json.Unmarshal(msg.Data, &req)
					nodeAcks := make(map[string]any, len(req.Nodes))
					for _, item := range req.Nodes {
						ep := item.Epoch
						if ep == "" {
							ep = "rt"
						}
						nodeAcks[strconv.Itoa(item.NodeID)] = map[string]any{
							"accepted": true,
							"epoch":    ep,
							"sequence": item.Sequence,
						}
					}
					_ = conn.WriteJSON(map[string]any{
						"event": "machine.report.ack",
						"data": map[string]any{
							"request_id":           req.RequestID,
							"node_id":              0,
							"accepted":             true,
							"host_metrics_version": 1,
							"nodes":                nodeAcks,
						},
					})
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	serverURL = server.URL

	cfg := &config.Config{
		InstanceID: "coldstart-test",
		Panel:      config.PanelConfig{URL: server.URL},
		Machine:    &config.MachineConfig{MachineID: 1, Token: "test"},
		Kernel:     config.KernelConfig{Type: "xray", ConfigDir: t.TempDir()},
		Node:       config.NodeConfig{TrackInterval: 60},
		WS:         config.WSConfig{HandshakeTimeout: 5, BackoffInitial: 1, BackoffMax: 5},
	}
	o := New(cfg)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- o.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ws := o.currentWebSocket()
		o.statusMu.Lock()
		running := o.nodeStatuses[1] == service.RuntimeRunning
		o.statusMu.Unlock()
		if ws != nil && ws.IsConnected() && running {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Give async WS status notifications a brief settle window to verify no trailing duplicate requests fire.
	time.Sleep(80 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if got := handshakes.Load(); got != 1 {
		t.Fatalf("cold start /handshake calls = %d, want 1", got)
	}
	if got := machineNodes.Load(); got != 1 {
		t.Fatalf("cold start /machine/nodes calls = %d, want 1", got)
	}
	if got := nodeSyncs.Load(); got > 1 {
		t.Fatalf("cold start /realtime/sync calls = %d, want <= 1", got)
	}
}
