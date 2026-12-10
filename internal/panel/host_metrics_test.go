package panel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func TestMachineHostMetricsAcknowledgementAndRetryViaMachineReport(t *testing.T) {
	type reportRequest struct {
		Host    json.RawMessage `json:"host_metrics"`
		BootID  string          `json:"boot_id"`
		Version string          `json:"version"`
	}
	var reports []reportRequest
	var controlHosts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/server/machine/control":
			var body map[string]json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body["host_metrics"]) > 0 {
				controlHosts++
			}
			_, _ = io.WriteString(w, `{"host_metrics_version":1,"command":{"id":"control","action":"restart"}}`)
		case "/api/v2/server/machine/report":
			raw, err := io.ReadAll(r.Body)
			var req reportRequest
			if err != nil || json.Unmarshal(raw, &req) != nil {
				t.Error("invalid machine report request")
				return
			}
			reports = append(reports, req)
			if len(reports) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, `{"accepted":true,"host_metrics_version":1,"report_interval_seconds":3}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewClient(config.PanelConfig{URL: server.URL, MachineID: 1})
	confirmed := 0
	client.SetFirstMachineReportHandler(func() { confirmed++ })
	client.policy().realtimeEnabled.Store(true)
	operation := &MachineOperation{ID: "heartbeat", Action: "upgrade", Status: "succeeded"}
	manageableCaps := ManagementCapabilities{Restart: ManagementCapability{Supported: true}, Upgrade: ManagementCapability{Supported: true}}
	command, _, err := client.ExchangeMachineControlCapabilities(context.Background(), "v6.0.0", "boot", manageableCaps, operation, nil)
	if err != nil || command == nil || command.Action != "restart" {
		t.Fatalf("control exchange failed: err=%v cmd=%+v", err, command)
	}
	if controlHosts != 0 {
		t.Fatalf("machine.control must not piggyback legacy host_metrics, got %d", controlHosts)
	}

	// First machine/report fails -> retry must resend the exact same cached host sample; third report within 3s omits duplicate sample.
	if err := client.FlushMachineReport(context.Background(), "v6.0.0", "boot"); err == nil {
		t.Fatal("expected first report to fail with 503")
	}
	if confirmed != 0 {
		t.Fatal("failed report confirmed installation")
	}
	client.aggregator.lastFallback = client.aggregator.lastFallback.Add(-11 * time.Second)
	if err := client.FlushMachineReport(context.Background(), "v6.0.0", "boot"); err != nil {
		t.Fatalf("second report failed: %v", err)
	}
	client.aggregator.lastFallback = client.aggregator.lastFallback.Add(-11 * time.Second)
	if err := client.FlushMachineReport(context.Background(), "v6.0.0", "boot"); err != nil {
		t.Fatalf("third report failed: %v", err)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d machine reports, want 3", len(reports))
	}
	if confirmed != 1 {
		t.Fatalf("first heartbeat confirmed %d times", confirmed)
	}
	if len(reports[0].Host) == 0 || string(reports[0].Host) != string(reports[1].Host) {
		t.Fatal("failed report did not retry the same cached host sample")
	}
	if len(reports[2].Host) != 0 {
		t.Fatalf("acknowledged host sample should not be resent before next interval: %s", string(reports[2].Host))
	}
	var fields map[string]*float64
	if err := json.Unmarshal(reports[1].Host, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"sampled_at", "cpu_percent", "memory_used_bytes", "memory_total_bytes", "disk_used_bytes", "disk_total_bytes", "upload_bytes_per_second", "download_bytes_per_second"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("wire field %s missing", key)
		}
	}
	if fields["sampled_at"] == nil || *fields["sampled_at"] <= 0 {
		t.Fatal("sample time missing")
	}
}
