package config

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

func TestPrivacyWatcherAppliesNotificationAndSkipsStableScan(t *testing.T) {
	raw := make([]byte, 32)
	raw[0] = 71
	sum := sha256.Sum256(raw)
	key := privacy.Key{ID: hex.EncodeToString(sum[:16]), Value: base64.StdEncoding.EncodeToString(raw)}
	var revision atomic.Int64
	revision.Store(1)
	var enabled atomic.Bool
	var checks atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Revision int64 `json:"privacy_revision"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		p := map[string]any{"version": 1, "revision": revision.Load(), "enabled": enabled.Load()}
		if input.Revision == revision.Load() {
			p["unchanged"] = true
			checks.Add(1)
		} else {
			p["keys"] = []privacy.Key{key}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": p})
	}))
	defer server.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	text := fmt.Sprintf("panel:\n  url: %q\nmachine:\n  machine_id: 1\n  token: test-only\nkernel:\n  type: singbox\n  config_dir: %q\n", server.URL, filepath.Join(dir, "data"))
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatal(err)
	}
	policyKey := nlog.LogPolicyKey(server.URL, 1, 0)
	nlog.ConfigureLogPolicies([]string{policyKey})
	t.Cleanup(func() { nlog.ConfigureLogPolicies(nil) })
	if err := PreparePrivacy(t.Context(), path, root); err != nil {
		t.Fatal(err)
	}
	if nlog.LogsDisabled() {
		t.Fatal("normal policy did not resume logging")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); WatchPrivacy(ctx, path, root, nil, func(*RootConfig) {}) }()
	t.Cleanup(func() { cancel(); <-done })
	b := bootstrapFor(instances[0], path)
	wait := func(test func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !test() {
			if time.Now().After(deadline) {
				t.Fatal("privacy worker timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	privacy.NotifyPolicy(b, privacy.Policy{Version: 1, Revision: 2})
	wait(func() bool { return checks.Load() > 0 })
	// Stable checks must not walk and encrypt a newly introduced historical file.
	statePath := filepath.Join(root.Kernel.ConfigDir, "pending-test.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("state"), 0600); err != nil {
		t.Fatal(err)
	}
	enabled.Store(true)
	revision.Store(2)
	privacy.NotifyPolicy(b, privacy.Policy{Version: 1, Revision: 2, Enabled: true})
	wait(func() bool {
		raw, _ := os.ReadFile(statePath)
		return privacy.IsEncrypted(raw) && !privacy.NeedsApply(b, path)
	})
	if !nlog.LogsDisabled() {
		t.Fatal("enable left plaintext logging active")
	}
	before, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	count := checks.Load()
	privacy.NotifyPolicy(b, privacy.Policy{Version: 1, Revision: 3, Enabled: true})
	wait(func() bool { return checks.Load() > count })
	after, err := os.Stat(statePath)
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("stable policy rewrote state", err)
	}
	enabled.Store(false)
	revision.Store(3)
	privacy.NotifyPolicy(b, privacy.Policy{Version: 1, Revision: 3})
	wait(func() bool {
		raw, _ := os.ReadFile(statePath)
		return string(raw) == "state" && !privacy.NeedsApply(b, path)
	})
	if nlog.LogsDisabled() {
		t.Fatal("completed restoration left output disabled")
	}
}
