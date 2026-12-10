package panel

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestTLSHandshakeFallsBackToHTTPAPIsForCleartextWebSocket(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true},"websocket":{"enabled":true,"ws_url":"ws://panel.example/ws"}}`))
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 12})
	client.httpClient = server.Client()
	response, err := client.HandshakeContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if response.WebSocket.Enabled || response.WebSocket.WSURL != "" {
		t.Fatal("HTTPS 面板不应启用明文 WebSocket")
	}
}

func TestHTTPConfirmationDoesNotDisableHTTPSCertificateValidation(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v3","realtime":{"version":1,"traffic_ack":true},"privacy":{"version":1,"revision":1,"enabled":false}}`))
	})
	tlsServer := httptest.NewTLSServer(handler)
	defer tlsServer.Close()
	client := NewClient(config.PanelConfig{
		URL: tlsServer.URL, HTTPConfirmedURL: tlsServer.URL, NodeID: 12,
	})
	if _, err := client.HandshakeContext(t.Context()); err == nil {
		t.Fatal("HTTP 确认不应放行不受信任的 HTTPS 证书")
	}
	client.httpClient = tlsServer.Client()
	if _, err := client.HandshakeContext(t.Context()); err != nil {
		t.Fatalf("可信 HTTPS 连接失败: %v", err)
	}
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	client = NewClient(config.PanelConfig{
		URL: httpServer.URL, HTTPConfirmedURL: httpServer.URL, NodeID: 12,
	})
	if _, err := client.HandshakeContext(t.Context()); err != nil {
		t.Fatalf("已确认的 HTTP 连接失败: %v", err)
	}
}

func TestRequestErrorsOmitAuthenticationQuery(t *testing.T) {
	ts, client := newTestServer(func(http.ResponseWriter, *http.Request) {})
	ts.Close()
	_, err := client.doRequestContext(context.Background(), http.MethodGet, "/api/v2/server/realtime/sync", nil, "")
	if err == nil || strings.Contains(err.Error(), "test-token") || strings.Contains(err.Error(), "token=") {
		t.Fatalf("请求错误应保留失败信息但不含认证参数: %v", err)
	}
	if !strings.Contains(err.Error(), "/api/v2/server/realtime/sync") {
		t.Fatalf("请求错误缺少接口路径: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.doRequestContext(ctx, http.MethodGet, "/api/v2/server/realtime/sync", nil, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("去除认证参数后仍应能识别请求取消: %v", err)
	}
}

func TestReportContextCancelsPanelRequest(t *testing.T) {
	started := make(chan struct{})
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	})
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		client.policy().scopedAccounting.Store(true)
		done <- client.ReportScopedTraffic(ctx, "test-report", "test-version", map[int][2]int64{1: {1, 2}}, nil, nil, nil, nil)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("报告请求没有到达面板")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("取消后请求应返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后报告请求仍在等待")
	}
}

func newTestServer(handler http.HandlerFunc) (*httptest.Server, *Client) {
	ts := httptest.NewServer(handler)
	client := NewClient(config.PanelConfig{
		URL:       ts.URL,
		Token:     "test-token",
		MachineID: 3, NodeID: 1,
	})
	return ts, client
}

func TestGetControlState_HeadersAndSuccess(t *testing.T) {
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/realtime/sync" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query parameters: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing token in header")
		}
		if r.Header.Get("X-YZ-Machine-ID") != "3" || r.Header.Get("X-YZ-Node-ID") != "1" {
			t.Errorf("missing machine_id or node_id in header")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"control": map[string]any{
					"node_id":  1,
					"epoch":    "sync-epoch",
					"sequence": 1,
					"config": map[string]any{
						"protocol":    "shadowsocks",
						"server_port": 111,
						"cipher":      "aes-128-gcm",
					},
					"users": []any{},
				},
			},
		})
	})
	defer ts.Close()

	state, err := client.GetControlState(t.Context())
	if err != nil {
		t.Fatalf("GetControlState: %v", err)
	}
	if state == nil || state.Control.Config.Protocol != "shadowsocks" || state.Control.Config.ServerPort != 111 {
		t.Fatalf("unexpected control state: %+v", state)
	}
}

func TestGetControlState_ServerError(t *testing.T) {
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal error"))
	})
	defer ts.Close()

	if _, err := client.GetControlState(t.Context()); err == nil {
		t.Fatal("expected error for 500 response")
	}
}

func TestGetControlStateRetriesChangedSnapshot(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    int
		conflicts int
		wantCalls int
		wantError bool
	}{
		{name: "changed once", status: http.StatusConflict, conflicts: 1, wantCalls: 2},
		{name: "keeps changing", status: http.StatusConflict, conflicts: 10, wantCalls: 3, wantError: true},
		{name: "revoked credentials", status: http.StatusForbidden, conflicts: 10, wantCalls: 1, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
				if int(calls.Add(1)) <= test.conflicts {
					w.WriteHeader(test.status)
					return
				}
				_, _ = w.Write([]byte(`{"data":{"control":{"node_id":1,"epoch":"current","sequence":2,"config":{"protocol":"vless","server_port":443},"users":[]}}}`))
			})
			defer ts.Close()
			state, err := client.GetControlState(t.Context())
			if (err != nil) != test.wantError {
				t.Fatalf("snapshot error: %v", err)
			}
			if !test.wantError && (state == nil || state.Control.Sequence != 2) {
				t.Fatal("did not return the new complete snapshot")
			}
			if got := int(calls.Load()); got != test.wantCalls {
				t.Fatalf("requests=%d, want %d", got, test.wantCalls)
			}
		})
	}
}

func TestStringOrArrayUnmarshal_Array(t *testing.T) {
	raw := []byte(`{"padding_scheme":["stop=8","0=30-30","1=100-400"]}`)
	var cfg model.NodeSpec
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	want := "stop=8\n0=30-30\n1=100-400"
	if cfg.PaddingScheme != want {
		t.Errorf("got %q, want %q", cfg.PaddingScheme, want)
	}
}

func TestStringOrArrayUnmarshal_String(t *testing.T) {
	raw := []byte(`{"padding_scheme":"stop=8\n0=30-30"}`)
	var cfg model.NodeSpec
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	want := "stop=8\n0=30-30"
	if cfg.PaddingScheme != want {
		t.Errorf("got %q, want %q", cfg.PaddingScheme, want)
	}
}

func TestClientPooledGzipResponseAndRequestCompression(t *testing.T) {
	sawGzipRequest := false
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Encoding", "gzip")
		if r.URL.Path == "/api/v2/server/handshake" {
			if r.Header.Get("Accept-Encoding") != "gzip" {
				t.Errorf("expected Accept-Encoding: gzip, got %q", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Encoding", "gzip")
			gw := gzip.NewWriter(w)
			_ = json.NewEncoder(gw).Encode(map[string]any{
				"traffic_accounting": "scoped-v3",
				"realtime":           map[string]any{"version": 1, "traffic_ack": true},
			})
			_ = gw.Close()
			return
		}
		if r.Header.Get("Content-Encoding") == "gzip" {
			sawGzipRequest = true
			gr, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Fatalf("gzip request read failed: %v", err)
			}
			_, _ = io.ReadAll(gr)
			_ = gr.Close()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"receipt": map[string]any{"accepted": true, "report_id": "gzip-batch"},
		})
	})
	defer ts.Close()

	if _, err := client.HandshakeContext(t.Context()); err != nil {
		t.Fatalf("Handshake over gzip failed: %v", err)
	}
	if !client.requestGzipEnabled() {
		t.Fatal("expected RFC 7694 Accept-Encoding: gzip discovery to enable request compression")
	}
	subClient := client.ForNode(2)
	if !subClient.requestGzipEnabled() {
		t.Fatal("expected node client to inherit requestGzipEnabled from parent machine client")
	}
	largeTraffic := make(map[int][2]int64, 200)
	for i := 1; i <= 200; i++ {
		largeTraffic[i] = [2]int64{int64(i * 100), int64(i * 200)}
	}
	if err := client.ReportScopedTraffic(t.Context(), "gzip-batch", "test-version", largeTraffic, nil, nil, nil, nil); err != nil {
		t.Fatalf("compressed ReportScopedTraffic failed: %v", err)
	}
	if !sawGzipRequest {
		t.Fatal("expected large POST body to be gzip-compressed")
	}
}

func TestForNodeSharesHandshakePolicyAndSnapshotSlots(t *testing.T) {
	ts, machineClient := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"traffic_accounting": "scoped-v3",
			"realtime":           map[string]any{"version": 1, "traffic_ack": true, "device_handover": 1, "device_handover_ws": 1},
			"block_log":          map[string]any{"version": 1},
			"agent_log":          map[string]any{"version": 1, "min_level": "warn", "events": []string{"xray.crash"}},
			"settings":           map[string]any{"pull_interval": 45, "push_interval": 15},
		})
	})
	defer ts.Close()
	machineClient.nodeID = 0
	nodeClient := machineClient.ForNode(9)
	if cap(machineClient.snapshotSlots) != 4 || nodeClient.snapshotSlots != machineClient.snapshotSlots {
		t.Fatalf("expected 4 shared snapshot slots, got cap=%d", cap(machineClient.snapshotSlots))
	}
	policyCh, unsub := nodeClient.SubscribePolicyChanges()
	defer unsub()

	if _, err := machineClient.HandshakeContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-policyCh:
	case <-time.After(time.Second):
		t.Fatal("child node client did not receive shared policy update")
	}
	if !nodeClient.HandshakeReady() || nodeClient.LastHandshakeAt().IsZero() {
		t.Fatal("child node client missing shared handshake timestamp")
	}
	if nodeClient.PullInterval() != 45 || nodeClient.PushInterval() != 15 {
		t.Fatalf("intervals = %d/%d, want 45/15", nodeClient.PullInterval(), nodeClient.PushInterval())
	}
	if !nodeClient.UsesScopedTraffic() || !nodeClient.RealtimeEnabled() || !nodeClient.BlockLogEnabled() || !nodeClient.DeviceHandoverSupported() {
		t.Fatal("child node client missing shared capabilities")
	}
	if nodeClient.AgentLogLevelAllowed("info") || !nodeClient.AgentLogLevelAllowed("warn") {
		t.Fatal("child node client missing shared agent log level")
	}
}
