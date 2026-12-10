package panel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

func TestLogPolicyIsAppliedBeforeReturningPanelResponses(t *testing.T) {
	for _, endpoint := range []string{"handshake", "nodes", "control"} {
		t.Run(endpoint, func(t *testing.T) {
			var disabled atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true},"privacy":{"version":1,"revision":1,"enabled":%t},"nodes":[],"settings":{},"command":null}`, disabled.Load())
			}))
			defer server.Close()
			key := nlog.LogPolicyKey(server.URL, 2, 0)
			nlog.ConfigureLogPolicies([]string{key})
			defer nlog.ConfigureLogPolicies(nil)
			client := NewClient(config.PanelConfig{URL: server.URL, MachineID: 2, Token: "test-only"})
			call := func() {
				var err error
				switch endpoint {
				case "handshake":
					_, err = client.HandshakeContext(t.Context())
				case "nodes":
					_, err = client.GetMachineNodesContext(t.Context())
				case "control":
					_, _, err = client.ExchangeMachineControlCapabilities(t.Context(), "v2.26.0", "test-only", ManagementCapabilities{}, nil, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			call()
			if !nlog.LogsDisabled() {
				t.Fatal("unapplied policy must remain silent")
			}
			disabled.Store(true)
			call()
			if !nlog.LogsDisabled() || client.AgentLogEnabled() {
				t.Fatal("panel privacy must disable all runtime logs")
			}
			disabled.Store(false)
			call()
			if !nlog.LogsDisabled() {
				t.Fatal("disabling must wait for file restoration")
			}
		})
	}
}

func TestMissingOrUnknownLogPolicyKeepsStartupSilent(t *testing.T) {
	for _, response := range []string{`{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true}}`, `{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true},"privacy":{"version":2,"revision":1,"enabled":false}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, response) }))
		key := nlog.LogPolicyKey(server.URL, 0, 1)
		nlog.ConfigureLogPolicies([]string{key})
		client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 1})
		_, err := client.HandshakeContext(t.Context())
		if err != nil || !nlog.LogsDisabled() {
			t.Fatal("missing or unsupported policy must remain silent")
		}
		server.Close()
	}
	nlog.ConfigureLogPolicies(nil)
}
