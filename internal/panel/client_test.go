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
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func TestTLSHandshakeFallsBackToHTTPAPIsForCleartextWebSocket(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true},"websocket":{"enabled":true,"ws_url":"ws://panel.example/ws"}}`))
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
		_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true},"privacy":{"version":1,"revision":1,"enabled":false}}`))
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
		client.scopedAccounting.Store(true)
		done <- client.ReportScopedTraffic(ctx, "test-report", map[int][2]int64{1: {1, 2}}, nil, nil, nil, nil)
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

func TestGetConfig_Success(t *testing.T) {
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/server/config" {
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
		w.Header().Set("ETag", `"etag-1"`)
		json.NewEncoder(w).Encode(NodeConfig{
			Protocol:   "shadowsocks",
			ServerPort: 111,
			Cipher:     "aes-128-gcm",
		})
	})
	defer ts.Close()

	cfg, err := client.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil config")
	}
	if cfg.Protocol != "shadowsocks" {
		t.Errorf("protocol: got %q", cfg.Protocol)
	}
	if cfg.ServerPort != 111 {
		t.Errorf("server_port: got %d", cfg.ServerPort)
	}
}

func TestGetConfig_NotModified(t *testing.T) {
	callCount := 0
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("ETag", `"etag-1"`)
			json.NewEncoder(w).Encode(NodeConfig{Protocol: "shadowsocks"})
			return
		}
		if r.Header.Get("If-None-Match") != `"etag-1"` {
			t.Errorf("expected If-None-Match header, got %q", r.Header.Get("If-None-Match"))
		}
		w.WriteHeader(http.StatusNotModified)
	})
	defer ts.Close()

	// First call — get config
	cfg, err := client.GetConfig()
	if err != nil || cfg == nil {
		t.Fatalf("first GetConfig: err=%v cfg=%v", err, cfg)
	}

	// Second call — should be 304
	cfg, err = client.GetConfig()
	if err != nil {
		t.Fatalf("second GetConfig: %v", err)
	}
	if cfg != nil {
		t.Error("expected nil config for 304")
	}
}

func TestGetConfig_ServerError(t *testing.T) {
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("internal error"))
	})
	defer ts.Close()

	_, err := client.GetConfig()
	if err == nil {
		t.Fatal("expected error for 500 response")
	}
}

func TestStringOrArrayUnmarshal_Array(t *testing.T) {
	raw := []byte(`{"padding_scheme":["stop=8","0=30-30","1=100-400"]}`)
	var cfg struct {
		PaddingScheme StringOrArray `json:"padding_scheme"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	want := "stop=8\n0=30-30\n1=100-400"
	if string(cfg.PaddingScheme) != want {
		t.Errorf("got %q, want %q", cfg.PaddingScheme, want)
	}
}

func TestStringOrArrayUnmarshal_String(t *testing.T) {
	raw := []byte(`{"padding_scheme":"stop=8\n0=30-30"}`)
	var cfg struct {
		PaddingScheme StringOrArray `json:"padding_scheme"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	want := "stop=8\n0=30-30"
	if string(cfg.PaddingScheme) != want {
		t.Errorf("got %q, want %q", cfg.PaddingScheme, want)
	}
}

func TestClientPooledGzipResponseAndRequestCompression(t *testing.T) {
	sawGzipRequest := false
	ts, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Encoding", "gzip")
		if r.URL.Path == "/api/v2/server/config" {
			if r.Header.Get("Accept-Encoding") != "gzip" {
				t.Errorf("expected Accept-Encoding: gzip, got %q", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Encoding", "gzip")
			gw := gzip.NewWriter(w)
			_ = json.NewEncoder(gw).Encode(NodeConfig{
				Protocol:   "vless",
				ServerPort: 443,
				ServerKey:  strings.Repeat("k", 2048),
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
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	defer ts.Close()

	cfg, err := client.GetConfig()
	if err != nil || cfg == nil || cfg.ServerPort != 443 {
		t.Fatalf("GetConfig over gzip failed: cfg=%v err=%v", cfg, err)
	}
	if !client.requestGzipEnabled() {
		t.Fatal("expected RFC 7694 Accept-Encoding: gzip discovery to enable request compression")
	}
	if err := client.postJSONContext(t.Context(), "/api/v2/server/machine/status", map[string]any{
		"blob": strings.Repeat("compressible-payload-", 120),
	}); err != nil {
		t.Fatalf("compressed postJSONContext failed: %v", err)
	}
	if !sawGzipRequest {
		t.Fatal("expected large POST body to be gzip-compressed")
	}
}
