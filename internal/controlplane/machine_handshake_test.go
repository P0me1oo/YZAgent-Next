package controlplane

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	panelapi "github.com/P0me1oo/YZ-Agent/internal/panel"
)

func TestMachineInitialWaitsForSharedCoordinationHandshake(t *testing.T) {
	var handshakeReady atomic.Bool
	var handshakeCalls, snapshotCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/server/handshake" {
			handshakeCalls.Add(1)
			if !handshakeReady.Load() {
				http.Error(w, "temporary handshake failure", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true,"device_handover":1,"device_lease_cache":1},"settings":{"pull_interval":45,"push_interval":15}}`))
			return
		}
		snapshotCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":{"control":{"epoch":"test","sequence":1,"node_id":1,"config":{"protocol":"shadowsocks","server_port":8388},"users":[{"id":1,"uuid":"test","device_limit":1}]}}}`))
	}))
	defer server.Close()

	machineClient := panelapi.NewClient(config.PanelConfig{URL: server.URL, MachineID: 1})
	nodeClient := machineClient.ForNode(1)
	cp := NewMachinePanelControlPlane(nodeClient, nil)

	// Without machine handshake, node initialization refuses to start uncoordinated snapshots
	// and never fires its own node-level /handshake request.
	if _, err := cp.Initial(t.Context(), nil); err == nil {
		t.Fatal("unhandshaked client started a node without global coordination")
	}
	if handshakeCalls.Load() != 0 || snapshotCalls.Load() != 0 {
		t.Fatalf("node Initial fired unexpected requests: handshakes=%d snapshots=%d", handshakeCalls.Load(), snapshotCalls.Load())
	}

	if _, err := machineClient.HandshakeContext(t.Context()); err == nil {
		t.Fatal("expected initial machine handshake failure")
	}
	if _, err := cp.Initial(t.Context(), nil); err == nil {
		t.Fatal("failed machine handshake started a node without global coordination")
	}
	if snapshotCalls.Load() != 0 {
		t.Fatal("failed handshake continued to unconfirmed user snapshots")
	}

	handshakeReady.Store(true)
	if _, err := machineClient.HandshakeContext(t.Context()); err != nil {
		t.Fatalf("machine handshake recovery failed: %v", err)
	}
	callsBeforeInitial := handshakeCalls.Load()
	snapshot, err := cp.Initial(t.Context(), nil)
	if err != nil || snapshot.Config == nil || len(snapshot.Users) != 1 {
		t.Fatalf("initialization did not recover: %v", err)
	}
	if handshakeCalls.Load() != callsBeforeInitial {
		t.Fatal("node Initial fired redundant node-level /handshake after machine handshake succeeded")
	}
	if snapshot.PullInterval != 45 || snapshot.PushInterval != 15 {
		t.Fatalf("shared intervals not propagated: pull=%d push=%d", snapshot.PullInterval, snapshot.PushInterval)
	}
	if !nodeClient.DeviceHandoverSupported() {
		t.Fatal("recovered initialization omitted the global gate")
	}
}
