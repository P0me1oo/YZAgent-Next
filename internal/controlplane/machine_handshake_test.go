package controlplane

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	panelapi "github.com/P0me1oo/YZ-Agent/internal/panel"
)

func TestMachineInitialWaitsForCoordinationHandshake(t *testing.T) {
	var handshakeReady atomic.Bool
	var snapshotCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/server/handshake" {
			if !handshakeReady.Load() {
				http.Error(w, "temporary handshake failure", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true,"device_handover":1,"device_lease_cache":1}}`))
			return
		}
		snapshotCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":{"control":{"epoch":"test","sequence":1,"node_id":1,"config":{"protocol":"shadowsocks","server_port":8388},"users":[{"id":1,"uuid":"test","device_limit":1}]}}}`))
	}))
	defer server.Close()
	client := panelapi.NewClient(config.PanelConfig{URL: server.URL, MachineID: 1, NodeID: 1})
	cp := NewMachinePanelControlPlane(client, nil, nil)
	if _, err := cp.Initial(t.Context(), nil, nil); err == nil {
		t.Fatal("failed handshake started a node without global coordination")
	}
	if snapshotCalls.Load() != 0 {
		t.Fatal("failed handshake continued to unconfirmed user snapshots")
	}
	handshakeReady.Store(true)
	snapshot, err := cp.Initial(t.Context(), nil, nil)
	if err != nil || snapshot.Config == nil || len(snapshot.Users) != 1 {
		t.Fatalf("initialization did not recover: %v", err)
	}
	if !client.DeviceHandoverSupported() {
		t.Fatal("recovered initialization omitted the global gate")
	}
}
