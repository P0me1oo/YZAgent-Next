package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	panelapi "github.com/P0me1oo/YZ-Agent/internal/panel"
)

func TestControlPlaneInitialPreservesInvalidCustomOutbounds(t *testing.T) {
	server := newPanelTestServer(`{"protocol":"shadowsocks","server_port":8388,"custom_outbounds":[{"tag":"proxy","protocol":"socks","proxy_tag":"missing","settings":{"server":"2.2.2.2","server_port":1080}}]}`)
	defer server.Close()

	for name, cp := range snapshotControlPlanes(t, server.URL, true) {
		t.Run(name, func(t *testing.T) {
			snapshot, err := cp.Initial(context.Background(), nil)
			if err != nil {
				t.Fatalf("无效配置应交给节点处理，不能结束控制通道: %v", err)
			}
			assertInvalidOutboundSnapshot(t, snapshot.Config, "singbox", `proxy_tag references unknown outbound "missing"`)
			if snapshot.Users == nil {
				t.Fatal("初始用户快照丢失")
			}
		})
	}
}

func TestControlPlanePollPreservesInvalidCustomOutbounds(t *testing.T) {
	server := newPanelTestServer(`{"protocol":"shadowsocks","server_port":8388,"custom_outbounds":[{"tag":"proxy","protocol":"socks","proxy_tag":"missing","settings":{"server":"2.2.2.2","server_port":1080}}]}`)
	defer server.Close()

	for name, cp := range snapshotControlPlanes(t, server.URL, false) {
		t.Run(name, func(t *testing.T) {
			snapshot, err := cp.Poll(context.Background())
			if err != nil {
				t.Fatalf("已获取的无效配置不能伪装成网络错误: %v", err)
			}
			assertInvalidOutboundSnapshot(t, snapshot.Config, "singbox", `proxy_tag references unknown outbound "missing"`)
			if snapshot.Users == nil {
				t.Fatal("轮询用户快照丢失")
			}
		})
	}
}

func snapshotControlPlanes(t *testing.T, url string, handshake bool) map[string]ControlPlane {
	t.Helper()
	machineClient := panelapi.NewClient(config.PanelConfig{URL: url, MachineID: 1})
	if handshake {
		if _, err := machineClient.HandshakeContext(t.Context()); err != nil {
			t.Fatalf("handshake: %v", err)
		}
	}
	return map[string]ControlPlane{
		"machine": NewMachinePanelControlPlane(machineClient.ForNode(1), nil),
	}
}

func assertInvalidOutboundSnapshot(t *testing.T, spec *model.NodeSpec, kernelType, reason string) {
	t.Helper()
	if spec == nil || len(spec.CustomOutbounds) != 1 {
		t.Fatal("控制通道丢失了待修正出站配置")
	}
	err := model.ValidateNodeSpec(spec, config.KernelConfig{Type: kernelType})
	if err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("节点仍应拒绝该快照，实际校验结果: %v", err)
	}
}

func TestTranslateWSEventPreservesInvalidCustomOutbounds(t *testing.T) {
	event := TranslateWSEvent(panelapi.WSEvent{
		Type: panelapi.WSEventSyncSnapshot,
		Config: &model.NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []model.OutboundConfig{
				{Tag: "proxy", Protocol: "socks", ProxyTag: "missing", Settings: map[string]any{"server": "2.2.2.2", "server_port": 1080}},
			},
		},
	})
	assertInvalidOutboundSnapshot(t, event.Config, "singbox", `proxy_tag references unknown outbound "missing"`)
}

func newPanelTestServer(configBody string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/server/handshake", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true},"websocket":{"enabled":false},"settings":{"push_interval":60,"pull_interval":60}}`))
	})
	mux.HandleFunc("/api/v2/server/realtime/sync", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":{"control":{"epoch":"test","sequence":1,"node_id":1,"config":%s,"users":[]}}}`, configBody)
	})
	return httptest.NewServer(mux)
}

func TestTranslateWSEventPreservesUnsupportedProtocolForRuntimeValidation(t *testing.T) {
	event := TranslateWSEvent(panelapi.WSEvent{
		Type: panelapi.WSEventSyncSnapshot,
		Config: &model.NodeSpec{
			Protocol:   "shadowsocks",
			ServerPort: 8388,
			CustomOutbounds: []model.OutboundConfig{
				{Tag: "hy2", Protocol: "hysteria2", Settings: map[string]any{"server": "2.2.2.2", "server_port": 8443}},
			},
		},
	})
	assertInvalidOutboundSnapshot(t, event.Config, "xray", `protocol "hysteria2" is not supported by kernel "xray"`)
}

func TestSnapshotPollingHonorsCancellationBeforeAndDuringRequest(t *testing.T) {
	for _, phase := range []string{"before", "during"} {
		t.Run(phase, func(t *testing.T) {
			var calls atomic.Int32
			entered, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v2/server/realtime/sync" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				calls.Add(1)
				entered <- struct{}{}
				<-r.Context().Done()
				canceled <- struct{}{}
			}))
			defer server.Close()
			for name, cp := range snapshotControlPlanes(t, server.URL, false) {
				t.Run(name, func(t *testing.T) {
					calls.Store(0)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					if phase == "before" {
						cancel()
					}
					done := make(chan error, 1)
					go func() { _, err := cp.Poll(ctx); done <- err }()
					if phase == "during" {
						<-entered
						cancel()
					}
					select {
					case err := <-done:
						if !errors.Is(err, context.Canceled) {
							t.Fatal(err)
						}
					case <-time.After(time.Second):
						t.Fatal("对账请求忽略取消")
					}
					if phase == "before" && calls.Load() != 0 {
						t.Fatal("已取消仍发送 HTTP")
					}
					if phase == "during" {
						select {
						case <-canceled:
						case <-time.After(time.Second):
							t.Fatal("在途请求未取消")
						}
						if calls.Load() != 1 {
							t.Fatal("取消后不应继续发送请求")
						}
					}
				})
			}
		})
	}
}
