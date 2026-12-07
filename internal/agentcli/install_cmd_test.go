package agentcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseInstallOptionsValidation(t *testing.T) {
	opts, err := parseInstallOptions([]string{
		"--mode", "machine",
		"--panel", "https://panel.example.test",
		"--machine-id", "12",
		"--kernel", "xray",
		"--health-port", "0",
		"--bin-dir", "/opt/yz-agent",
		"--token-stdin",
	}, strings.NewReader("test-install-token\n"))
	if err != nil {
		t.Fatalf("parseInstallOptions() error = %v", err)
	}
	if opts.panelURL != "https://panel.example.test" || opts.machineID != 12 || opts.kernelType != "xray" || !opts.kernelExplicit || opts.healthPort != 0 || opts.token != "test-install-token" {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}

	for _, bad := range [][]string{
		{"--mode", "node", "--panel", "https://p.test", "--token", "t", "--machine-id", "1"},
		{"--panel", "https://p.test", "--machine-id", "1"},
		{"--token", "t", "--machine-id", "1"},
		{"--panel", "https://p.test", "--token", "t", "--machine-id", "0"},
		{"--panel", "https://p.test", "--token", "t", "--machine-id", "1", "--kernel", "clash"},
		{"--panel", "https://p.test", "--token", "t", "--machine-id", "1", "--xbctl-binary", "/tmp/xbctl"},
	} {
		if _, err := parseInstallOptions(bad, strings.NewReader("")); err == nil {
			t.Fatalf("expected error for invalid args %v", bad)
		}
	}
}

func TestWaitForHealthWithRespectsActiveStateAndDeadline(t *testing.T) {
	calls := 0
	err := waitForHealthWith(
		func() bool { return true },
		func(context.Context) error {
			calls++
			if calls < 3 {
				return errors.New("not ready")
			}
			return nil
		},
		true,
		2*time.Second,
		5*time.Millisecond,
	)
	if err != nil || calls != 3 {
		t.Fatalf("waitForHealthWith() = %v, calls = %d", err, calls)
	}

	calls = 0
	if err := waitForHealthWith(func() bool { return true }, func(context.Context) error { calls++; return nil }, false, time.Second, time.Millisecond); err != nil || calls != 0 {
		t.Fatalf("disabled health should not probe: err=%v calls=%d", err, calls)
	}

	calls = 0
	if err := waitForHealthWith(func() bool { return false }, func(context.Context) error { calls++; return nil }, true, time.Second, time.Millisecond); err == nil || calls != 0 {
		t.Fatalf("inactive service must fail immediately: err=%v calls=%d", err, calls)
	}
}

func TestRollbackSnapshotRestoresFilesAndSymlink(t *testing.T) {
	dir := t.TempDir()
	installRoot := filepath.Join(dir, "etc")
	configPath := filepath.Join(installRoot, "config.yml")
	credsPath := filepath.Join(installRoot, "credentials.env")
	metaPath := filepath.Join(installRoot, "install-meta.json")
	binDirFile := filepath.Join(installRoot, "bin-dir")
	servicePath := filepath.Join(dir, "yz-agent.service")
	symlinkPath := filepath.Join(dir, "entry", "yz-agent")

	if err := os.MkdirAll(installRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(symlinkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("original-config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(servicePath, []byte("original-service\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/local/bin/yz-agent", symlinkPath); err != nil {
		t.Fatal(err)
	}

	snap, err := captureRollbackSnapshotWithPaths(installRoot, configPath, credsPath, metaPath, binDirFile, servicePath, symlinkPath)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate failed install modifications.
	_ = os.WriteFile(configPath, []byte("broken-config\n"), 0o600)
	_ = os.WriteFile(credsPath, []byte("NEW_CRED=1\n"), 0o600)
	_ = os.WriteFile(binDirFile, []byte("/opt/yz-agent\n"), 0o644)
	_ = os.WriteFile(servicePath, []byte("broken-service\n"), 0o644)
	_ = updateCLISymlink(symlinkPath, "/opt/yz-agent/yz-agent")

	if err := snap.restore(); err != nil {
		t.Fatalf("restore() error = %v", err)
	}
	requireFileContents(t, configPath, "original-config\n")
	requireFileContents(t, servicePath, "original-service\n")
	if fileExists(credsPath) || fileExists(binDirFile) {
		t.Fatal("newly created files were not removed on rollback")
	}
	gotTarget, err := os.Readlink(symlinkPath)
	if err != nil || gotTarget != "/usr/local/bin/yz-agent" {
		t.Fatalf("symlink target = %q, %v", gotTarget, err)
	}
}
