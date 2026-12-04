package config

import (
	"bytes"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

func TestPrivacyMigratesManagedStateAndRestoresIt(t *testing.T) {
	var policy atomic.Bool
	path, _, _ := privacyFixtureWithPolicy(t, &policy)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := root.Kernel.ConfigDir
	names := []string{"pending-report-test.json", "pending-report-test.json.journal/00000000000000000001.json", "auto-speed-pending-report-test.json", "renewal-pending-report-test.json", "machine-traffic-test.json"}
	data := []byte(`{"user":7,"count":123}`)
	for _, name := range names {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, enabled := range []bool{true, true, false, true, false} {
		policy.Store(enabled)
		root, err = LoadRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := PreparePrivacy(t.Context(), path, root); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			file := filepath.Join(dir, name)
			raw, err := os.ReadFile(file)
			if err != nil || privacy.IsEncrypted(raw) != enabled {
				t.Fatalf("wrong protection for %s: %v", name, err)
			}
			plain, err := privacy.ReadFile(file)
			if err != nil || !bytes.Equal(plain, data) {
				t.Fatalf("state changed for %s: %v", name, err)
			}
		}
	}
}

func TestReadPrivateLogsPreservesFilesAndRejectsTraversal(t *testing.T) {
	path, _, _ := privacyFixture(t)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := PreparePrivacy(t.Context(), path, root); err != nil {
		t.Fatal(err)
	}
	state := root.RuntimeLogState()
	name := filepath.Join(root.Kernel.ConfigDir, "runtime.log.enc")
	writer := privacy.NewLogWriter(name, state)
	if _, err := writer.Write([]byte("private diagnostic\n")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(name)
	var output bytes.Buffer
	if err := ReadPrivateLogs(t.Context(), path, "", "runtime.log.enc", &output); err != nil {
		t.Fatal(err)
	}
	if output.String() != "private diagnostic\n" {
		t.Fatal("log not decrypted")
	}
	after, _ := os.ReadFile(name)
	if !bytes.Equal(before, after) {
		t.Fatal("view modified ciphertext")
	}
	for _, file := range []string{"../credentials.env", "/etc/passwd", "pending-report.json"} {
		if err := ReadPrivateLogs(t.Context(), path, "", file, &output); err == nil {
			t.Fatal("invalid log path accepted")
		}
	}
}
