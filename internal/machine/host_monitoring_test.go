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

func TestEmptyMachinePublishesEmptyRealtimeHeartbeat(t *testing.T) {
	states := make(chan map[string]interface{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/handshake":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"traffic_accounting": "scoped-v2",
				"realtime":           map[string]interface{}{"version": 1, "traffic_ack": true},
			})
		case "/api/v2/server/machine/realtime/begin":
			_, _ = w.Write([]byte(`{"data":{"epoch":"machine-test"}}`))
		case "/api/v2/server/machine/realtime/state":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			states <- body["state"].(map[string]interface{})
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data": map[string]interface{}{"epoch": body["epoch"], "sequence": body["sequence"]},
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
	o := &Orchestrator{client: c}
	o.publishRuntimeState(context.Background())
	select {
	case state := <-states:
		if len(state) != 0 {
			t.Fatalf("机器心跳载荷应为空对象，实际: %v", state)
		}
	case <-time.After(time.Second):
		t.Fatal("空机器没有心跳")
	}
	deadline := time.Now().Add(time.Second)
	for o.stateActive.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if o.stateActive.Load() {
		t.Fatal("心跳没有完成")
	}
}
