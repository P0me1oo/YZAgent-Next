package machine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

func TestEmptyMachinePublishesCoalescedMachineReport(t *testing.T) {
	reports := make(chan map[string]interface{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/handshake":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"traffic_accounting": "scoped-v3",
				"realtime":           map[string]interface{}{"version": 1, "traffic_ack": true},
			})
		case "/api/v2/server/machine/report":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			reports <- body
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"accepted":             true,
				"host_metrics_version": 1,
			})
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 7})
	if _, err := c.HandshakeContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{client: c, agentVersion: "v2.60.0", bootID: "boot-7"}
	o.publishRuntimeState(context.Background())
	select {
	case report := <-reports:
		if report["boot_id"] != "boot-7" || report["version"] != "v2.60.0" {
			t.Fatalf("整机上报缺少运行标识: %v", report)
		}
		if report["host_metrics"] == nil {
			t.Fatalf("整机上报缺少主机负载采样: %v", report)
		}
		if _, hasNodes := report["nodes"]; hasNodes {
			t.Fatalf("空机器不应包含节点数组: %v", report)
		}
	case <-time.After(time.Second):
		t.Fatal("空机器没有发送整机上报")
	}
	deadline := time.Now().Add(time.Second)
	for o.stateActive.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if o.stateActive.Load() {
		t.Fatal("整机上报没有完成")
	}
}
