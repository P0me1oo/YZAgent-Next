package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

// 一次成功的请求只计一次成功，失败只计一次失败。
func TestClientCountsEachRequestOnce(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		reportID, _ := body["report_id"].(string)
		w.WriteHeader(status)
		if status == http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"receipt": map[string]any{"accepted": true, "report_id": reportID},
			})
		}
	}))
	defer server.Close()
	c := NewClient(config.PanelConfig{URL: server.URL, Token: "test", MachineID: 1, NodeID: 1})
	c.policy().scopedAccounting.Store(true)

	if err := c.ReportScopedTraffic(t.Context(), "report-1", "test-version", map[int][2]int64{1: {10, 20}}, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m := c.SnapshotMetrics(); m.Success != 1 || m.Failure != 0 {
		t.Fatalf("成功请求计数 = %+v，应为 1 次成功", m)
	}
	status = http.StatusInternalServerError
	if err := c.ReportScopedTraffic(t.Context(), "report-2", "test-version", map[int][2]int64{1: {10, 20}}, nil, nil, nil, nil); err == nil {
		t.Fatal("面板返回 500 时应报错")
	}
	if m := c.SnapshotMetrics(); m.Success != 1 || m.Failure != 1 {
		t.Fatalf("失败请求计数 = %+v，应为 1 次失败", m)
	}
}
