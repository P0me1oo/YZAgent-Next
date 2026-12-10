package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
)

func TestDeviceHandoverBusyRetryPreservesPayload(t *testing.T) {
	for _, action := range []string{"begin", "admit", "sync"} {
		t.Run(action, func(t *testing.T) {
			var calls atomic.Int32
			var first map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if r.Header.Get("Authorization") != "Bearer retry-test-only" || body["token"] != nil {
					t.Error("设备请求鉴权遗漏")
				}
				if calls.Add(1) == 1 {
					first = body
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if !reflect.DeepEqual(first, body) {
					t.Error("重试改变了业务序号或完整快照")
				}
				_, _ = w.Write([]byte(`{"data":{"run":"confirmed"}}`))
			}))
			defer server.Close()
			client := NewClient(config.PanelConfig{URL: server.URL, Token: "retry-test-only", NodeID: 7})
			payload := map[string]interface{}{
				"run": strings.Repeat("a", 32), "sequence": 9,
				"snapshot": map[string]interface{}{"sequence": 10, "pending": []int{9}, "sources": []any{}},
			}
			result, err := deviceRequest[devicegate.BeginReply](client, t.Context(), action, payload)
			if err != nil || result.Run != "confirmed" || calls.Load() != 2 {
				t.Fatalf("繁忙后未恢复：result=%+v calls=%d err=%v", result, calls.Load(), err)
			}
		})
	}
}

func TestDeviceBusy429RetriesWithoutChangingRenewal(t *testing.T) {
	var calls atomic.Int32
	var original map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if calls.Add(1) == 1 {
			original = payload
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if !reflect.DeepEqual(payload, original) {
			t.Error("busy retry changed renewal identity")
		}
		_, _ = w.Write([]byte(`{"data":{"run":"run","sequence":9,"base_sequence":8}}`))
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 7})
	_, err := client.SyncDeviceSession(t.Context(), devicegate.Snapshot{Run: "run", Sequence: 9, Base: 8, Mode: "renew"})
	if err != nil || calls.Load() != 2 {
		t.Fatalf("busy retry failed: %d %v", calls.Load(), err)
	}
}

func TestDeviceCompactRequestsOmitUnchangedLists(t *testing.T) {
	for _, mode := range []string{"renew", "check", "delta"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if string(body["base_sequence"]) != "8" || string(body["mode"]) != `"`+mode+`"` {
					t.Error("设备同步模式或来源名单序号不正确")
				}
				if mode != "delta" {
					if _, found := body["sources"]; found {
						t.Error("compact request sent sources")
					}
					if _, found := body["pending"]; found {
						t.Error("compact request sent pending")
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": devicegate.SyncReply{Run: "run", Sequence: 9, Base: 8, Partial: mode != "renew"}})
			}))
			defer server.Close()
			client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 7})
			_, err := client.SyncDeviceSession(t.Context(), devicegate.Snapshot{Run: "run", Sequence: 9, Mode: mode, Base: 8, Pending: []uint64{}, Sources: []devicegate.Source{}})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDeviceHandoverBusyRetryHonorsCancellationAndDoesNotRetryOtherErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		code int
	}{
		{name: "busy deadline", code: http.StatusServiceUnavailable},
		{name: "revoked", code: http.StatusForbidden},
		{name: "session changed", code: http.StatusConflict},
		{name: "snapshot required", code: http.StatusPreconditionFailed},
		{name: "server error", code: http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(test.code)
			}))
			defer server.Close()
			client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 7})
			ctx, cancel := context.WithTimeout(t.Context(), 75*time.Millisecond)
			defer cancel()
			_, err := client.BeginDeviceSession(ctx, strings.Repeat("a", 32))
			if err == nil || calls.Load() != 1 {
				t.Fatalf("不应确认请求或重复拒绝：calls=%d err=%v", calls.Load(), err)
			}
			if test.code == http.StatusServiceUnavailable && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("重试未遵守调用方截止时间：%v", err)
			}
		})
	}
}

func TestDeviceHandoverHTTPPreservesMachineNodeAuthAndEmptySnapshot(t *testing.T) {
	run, lease := strings.Repeat("a", 32), strings.Repeat("b", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Error("设备接口必须使用 POST")
		}
		var data map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		if _, exists := data["sync_version"]; exists {
			t.Error("设备请求携带了固定协议号")
		}
		if r.Header.Get("X-YZ-Machine-ID") != "3" || r.Header.Get("X-YZ-Node-ID") != "7" || r.Header.Get("Authorization") != "Bearer handover-test-only" || data["token"] != nil {
			t.Error("设备请求没有保留机器与节点鉴权")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/server/handshake":
			_, _ = w.Write([]byte(`{"traffic_accounting":"scoped-v2","realtime":{"version":1,"traffic_ack":true,"device_handover":1}}`))
		case "/api/v2/server/device-handover/begin":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": devicegate.BeginReply{Run: run}})
		case "/api/v2/server/device-handover/admit":
			if string(data["user_id"]) != "10" || string(data["sequence"]) != "1" {
				t.Error("准入账号或序号编码错误")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": devicegate.AdmissionReply{Status: "allowed", Lease: lease, Sync: &devicegate.SyncReply{Run: run, Sequence: 1}}})
		case "/api/v2/server/device-handover/sync":
			if string(data["sources"]) != "[]" || string(data["pending"]) != "[]" {
				t.Error("空快照不能编码成缺失或 null")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": devicegate.SyncReply{Run: run, Sequence: 2}})
		default:
			t.Error("请求了错误的设备接口路径")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, Token: "handover-test-only", MachineID: 3}).ForNode(7)
	if _, err := client.HandshakeContext(t.Context()); err != nil || !client.DeviceHandoverSupported() {
		t.Fatalf("能力握手失败：%v", err)
	}
	if reply, err := client.BeginDeviceSession(t.Context(), run); err != nil || reply.Run != run {
		t.Fatalf("设备会话建立失败：%v", err)
	}
	if reply, err := client.AdmitDeviceSource(t.Context(), devicegate.AdmissionRequest{Run: run, Sequence: 1, UserID: 10, IP: "8.8.8.8", Snapshot: &devicegate.Snapshot{Run: run, Sequence: 1, Pending: []uint64{1}, Sources: []devicegate.Source{}}}); err != nil || reply.Lease != lease {
		t.Fatalf("来源准入失败：%v", err)
	}
	if reply, err := client.SyncDeviceSession(t.Context(), devicegate.Snapshot{Run: run, Sequence: 2, Sources: []devicegate.Source{}, Pending: []uint64{}}); err != nil || reply.Sequence != 2 {
		t.Fatalf("空快照确认失败：%v", err)
	}
}

func TestDeviceHandoverHTTPConflictIsNotTreatedAsAnAdmission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusConflict) }))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, Token: "handover-test-only", NodeID: 7})
	_, err := client.SyncDeviceSession(t.Context(), devicegate.Snapshot{Sources: []devicegate.Source{}, Pending: []uint64{}})
	if !errors.Is(err, devicegate.ErrSessionLost) {
		t.Fatalf("会话冲突未要求重新确认来源：%v", err)
	}
}
