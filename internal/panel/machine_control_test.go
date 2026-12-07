package panel

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/realityscan"
	"github.com/gofrs/uuid/v5"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMachineControlExchangesRealityWithoutChangingOperations(t *testing.T) {
	id, _ := uuid.NewV4()
	server, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Supported bool               `json:"reality_scan_supported"`
			Scan      realityscan.Report `json:"reality_scan"`
			Operation MachineOperation   `json:"operation"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Supported || body.Scan.ID != id.String() || body.Scan.Status != "running" || body.Operation.Action != "restart" {
			t.Errorf("错误的控制报告：%+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"command":      MachineOperation{ID: id.String(), Action: "restart", Status: "pending"},
			"reality_scan": realityscan.Task{ID: id.String(), Targets: []string{"example.com"}, ExpiresAt: 1, Diagnostics: true},
		})
	})
	defer server.Close()
	manageableCaps := ManagementCapabilities{Restart: ManagementCapability{Supported: true}, Upgrade: ManagementCapability{Supported: true}}
	operation, scan, err := client.ExchangeMachineControlCapabilities(t.Context(), "v2.12.0", "test-process", manageableCaps,
		&MachineOperation{Action: "restart"}, &realityscan.Report{ID: id.String(), Status: "running"})
	if err != nil || operation.Action != "restart" || scan.ID != id.String() || !scan.Diagnostics {
		t.Fatalf("控制与检测必须同时保留：%+v %+v %v", operation, scan, err)
	}
}

func TestMachineControlAuthenticationAndRuntime(t *testing.T) {
	credential, _ := uuid.NewV4()
	id, _ := uuid.NewV4()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v2/server/machine/control" || r.URL.RawQuery != "" {
			t.Error("unexpected request path")
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Header.Get("Authorization") != "Bearer "+credential.String() || r.Header.Get("X-YZ-Machine-ID") != "7" || body["token"] != nil {
			t.Error("missing machine auth")
		}
		if body["version"] != "v1.16.0" || body["boot_id"] != "process-start" || body["manageable"] != true {
			t.Error("incorrect runtime report")
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"command": MachineOperation{ID: id.String(), Action: "restart", Status: "pending"}})
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, Token: credential.String(), MachineID: 7})
	manageableCaps := ManagementCapabilities{Restart: ManagementCapability{Supported: true}, Upgrade: ManagementCapability{Supported: true}}
	command, _, err := client.ExchangeMachineControlCapabilities(t.Context(), "v1.16.0", "process-start", manageableCaps, nil, nil)
	if err != nil || command == nil || command.ID != id.String() || command.Action != "restart" {
		t.Fatalf("unexpected command: %+v, %v", command, err)
	}
}

func TestMachineControlRejectsErrors(t *testing.T) {
	for _, code := range []int{404, 403, 500} {
		server, client := newTestServer(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) })
		command, _, err := client.ExchangeMachineControlCapabilities(t.Context(), "v1.16.0", "process-start", ManagementCapabilities{}, nil, nil)
		server.Close()
		if command != nil || err == nil {
			t.Fatalf("status %d: %v", code, err)
		}
	}
}

func TestMachineControlReportsUpgradeResultWithoutChangingProcess(t *testing.T) {
	for _, result := range []string{"updated", "up_to_date", "current_newer"} {
		t.Run(result, func(t *testing.T) {
			server, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					BootID    string           `json:"boot_id"`
					Operation MachineOperation `json:"operation"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.BootID != "same-process" || body.Operation.Status != "succeeded" || body.Operation.Result != result {
					t.Errorf("unexpected report: %+v", body)
				}
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"command": nil})
			})
			defer server.Close()
			id, _ := uuid.NewV4()
			manageableCaps := ManagementCapabilities{Restart: ManagementCapability{Supported: true}, Upgrade: ManagementCapability{Supported: true}}
			command, _, err := client.ExchangeMachineControlCapabilities(t.Context(), "v1.16.1", "same-process", manageableCaps, &MachineOperation{ID: id.String(), Action: "upgrade", Status: "succeeded", Result: result}, nil)
			if err != nil || command != nil {
				t.Fatalf("command=%+v err=%v", command, err)
			}
		})
	}
}

func TestMachineControlDeletionRequiresProofForThisHeartbeat(t *testing.T) {
	key := rand.Text()
	var mode atomic.Value
	var mu sync.Mutex
	var previous string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		scenario := mode.Load().(string)
		var heartbeat struct{ Nonce string }
		if err := json.NewDecoder(r.Body).Decode(&heartbeat); err != nil || len(heartbeat.Nonce) != 64 || heartbeat.Nonce == previous {
			t.Error("missing fresh challenge")
			return
		}
		nonce := heartbeat.Nonce
		defer func() { previous = heartbeat.Nonce }()
		switch scenario {
		case "403", "404":
			code, _ := strconv.Atoi(scenario)
			w.WriteHeader(code)
			return
		case "old-panel":
			fmt.Fprint(w, `{"command":null}`)
			return
		case "replay":
			nonce = previous
		}
		credential := key
		if scenario == "rotated" {
			credential = rand.Text()
		}
		id := 17
		if scenario == "other-machine" {
			id++
		}
		hash := sha256.Sum256([]byte(credential))
		mac := hmac.New(sha256.New, hash[:])
		fmt.Fprintf(mac, "yz-agent-machine-deleted-v1\n%d\n%s", id, nonce)
		json.NewEncoder(w).Encode(map[string]any{"binding_deletion": binding.Proof{Version: 1, MachineID: id, State: "deleted", Nonce: nonce, MAC: hex.EncodeToString(mac.Sum(nil))}})
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, MachineID: 17, Token: key})
	var proof binding.Confirmation
	client.SetBindingDeletionHandler(func(confirmed binding.Confirmation) { proof = confirmed })
	for _, name := range []string{"valid", "replay", "rotated", "other-machine", "old-panel", "403", "404"} {
		t.Run(name, func(t *testing.T) {
			mode.Store(name)
			proof = binding.Confirmation{}
			cmd, _, _ := client.ExchangeMachineControlCapabilities(t.Context(), "test", "boot", ManagementCapabilities{}, nil, nil)
			if cmd != nil || proof.Matches(server.URL, 17, key) != (name == "valid") {
				t.Fatal("incorrect deletion decision")
			}
			if proof.Matches(server.URL, 18, key) || proof.Matches(server.URL, 17, "replacement") || proof.Matches(server.URL+"/other", 17, key) {
				t.Fatal("confirmation matched another binding")
			}
		})
	}
}

func TestCheckBindingDeletedRequiresFreshIdentityProof(t *testing.T) {
	for _, name := range []string{"deleted", "disabled", "active", "wrong_id", "replayed", "wrong_token", "wrong_version", "malformed", "oversized", "401", "403", "404", "410", "500"} {
		t.Run(name, func(t *testing.T) {
			token := rand.Text()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Nonce string `json:"nonce"`
				}
				if r.Method != "POST" || r.URL.Path != "/api/v2/server/machine/nodes" || r.URL.RawQuery != "" {
					t.Error("invalid binding request")
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-YZ-Machine-ID") != "117" || len(req.Nonce) != 64 {
					t.Error("invalid binding authentication")
				}
				var status int
				if _, err := fmt.Sscanf(name, "%d", &status); err == nil {
					w.WriteHeader(status)
					return
				}
				if name == "malformed" {
					fmt.Fprint(w, "not-json")
					return
				}
				if name == "oversized" {
					w.Write(make([]byte, 4097))
					return
				}
				state, id, nonce, version, signingToken := "deleted", 117, req.Nonce, 1, token
				switch name {
				case "disabled", "active":
					state = name
				case "wrong_id":
					id++
				case "replayed":
					nonce = "previous-request"
				case "wrong_token":
					signingToken = rand.Text()
				case "wrong_version":
					version++
				}
				key := sha256.Sum256([]byte(signingToken))
				mac := hmac.New(sha256.New, key[:])
				fmt.Fprintf(mac, "yz-agent-machine-deleted-v1\n%d\n%s", id, nonce)
				json.NewEncoder(w).Encode(map[string]any{"binding_deletion": map[string]any{"version": version, "state": state, "machine_id": id, "nonce": nonce, "proof": hex.EncodeToString(mac.Sum(nil))}})
			}))
			defer server.Close()
			deleted, err := CheckBindingDeleted(context.Background(), server.URL, 117, token)
			if err != nil || deleted != (name == "deleted") {
				t.Fatalf("deleted=%v, err=%v", deleted, err)
			}
		})
	}
}

func TestCheckBindingDeletedRefusesRedirectsAndHonorsCancellation(t *testing.T) {
	var forwarded atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer server.Close()
	if deleted, err := CheckBindingDeleted(context.Background(), server.URL, 117, rand.Text()); deleted || err != nil || forwarded.Load() {
		t.Fatal("redirect followed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if deleted, err := CheckBindingDeleted(ctx, server.URL, 117, rand.Text()); deleted || err == nil || time.Since(start) > time.Second {
		t.Fatal("cancellation not honored")
	}
}
