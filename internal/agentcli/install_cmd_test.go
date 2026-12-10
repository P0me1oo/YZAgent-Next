package agentcli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func TestStageInstallRebindWithoutOldPanel(t *testing.T) {
	oldPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("installer contacted the retired panel")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer oldPanel.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yml")
	credsPath := filepath.Join(dir, "credentials.env")
	old := fmt.Sprintf("instances:\n  - panel:\n      url: %q\n    machine:\n      machine_id: 2\n      token_env: OLD\n    protected: retired-ciphertext\n    health_port: 65530\n", oldPanel.URL)
	oldCreds := "OLD=" + rand.Text() + "\nOTHER_SETTING=retained\n"
	if err := os.WriteFile(cfgPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credsPath, []byte(oldCreds), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := installOptions{installRoot: dir, mode: "machine", panelURL: "https://new.example", machineID: 1}
	stage := t.TempDir()
	staged := filepath.Join(stage, "config.yml")
	credentials := filepath.Join(stage, "credentials.env")
	meta := filepath.Join(stage, "install-meta.json")
	for _, input := range [][2]string{{cfgPath, credsPath}, {staged, credentials}} {
		token := rand.Text()
		args := buildInstallConfigInitArgs(opts, input[0], input[1], staged, credentials, meta)
		if err := writeBindingConfig(args, strings.NewReader(token), &opts); err != nil {
			t.Fatal(err)
		}
		root, err := config.LoadBindingEnvelopes(staged)
		if err != nil {
			t.Fatal(err)
		}
		if len(root.Instances) != 1 || root.Instances[0].Machine.MachineID != 1 || root.Instances[0].Panel.URL != opts.panelURL || root.HealthPort != 65530 || root.Instances[0].HealthPort != 0 {
			t.Fatal("expected a single new binding with a process-wide health port")
		}
		data, err := os.ReadFile(credentials)
		if err != nil || strings.Contains(string(data), "OLD=") || !strings.Contains(string(data), "OTHER_SETTING=retained") || !strings.Contains(string(data), "="+token+"\n") {
			t.Fatal("staged credentials did not match the selected binding")
		}
	}
	requireFileContents(t, cfgPath, old)
	requireFileContents(t, credsPath, oldCreds)
}

func TestInstallBindingSelection(t *testing.T) {
	instances := []config.Config{
		{InstanceID: "one", Machine: &config.MachineConfig{MachineID: 1}},
		{InstanceID: "two", Machine: &config.MachineConfig{MachineID: 2}},
	}
	for _, tc := range []struct {
		name    string
		count   int
		target  string
		install *installOptions
		index   int
		message string
	}{
		{"fresh", 0, "new", &installOptions{}, -1, ""},
		{"reinstall", 2, "two", &installOptions{}, 1, ""},
		{"replace only binding", 1, "new", &installOptions{}, 0, ""},
		{"ambiguous", 2, "new", &installOptions{}, -1, "one, two"},
		{"selected", 2, "new", &installOptions{replaceInstance: "two"}, 1, ""},
		{"unknown selection", 2, "new", &installOptions{replaceInstance: "other"}, -1, "找不到"},
		{"already bound", 2, "one", &installOptions{replaceInstance: "two"}, -1, "已有绑定"},
		{"explicit addition", 2, "new", nil, -1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index, err := bindingIndex(instances[:tc.count], tc.target, tc.install)
			if index != tc.index || (err != nil) != (tc.message != "") || err != nil && !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("index=%d, err=%v", index, err)
			}
		})
	}
}

func TestSelectedReplacementPreservesOtherEncryptedBinding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	credentials := filepath.Join(dir, "credentials.env")
	data := `panel:
  url: https://retired.example
instances:
  - machine: {machine_id: 2, token_env: SHARED}
    protected: retired-ciphertext
    health_port: 65530
  - machine: {machine_id: 3, token_env: SHARED}
    protected: untouched-ciphertext
    health_port: 65530
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := "SHARED=" + rand.Text() + "\n"
	if err := os.WriteFile(credentials, []byte(previous), 0o600); err != nil {
		t.Fatal(err)
	}
	retired := config.Config{Panel: config.PanelConfig{URL: "https://retired.example"}, Machine: &config.MachineConfig{MachineID: 2}}
	id, err := retired.AutoInstanceID()
	if err != nil {
		t.Fatal(err)
	}
	opts := installOptions{installRoot: dir, mode: "machine", panelURL: "https://new.example", machineID: 1, replaceInstance: id}
	stage := t.TempDir()
	next := filepath.Join(stage, "config.yml")
	nextCreds := filepath.Join(stage, "credentials.env")
	args := buildInstallConfigInitArgs(opts, path, credentials, next, nextCreds, filepath.Join(stage, "install-meta.json"))
	if err := writeBindingConfig(args, strings.NewReader(rand.Text()), &opts); err != nil {
		t.Fatal(err)
	}
	root, err := config.LoadBindingEnvelopes(next)
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Instances) != 2 || root.HealthPort != 65530 || root.Instances[0].Machine.MachineID != 1 || root.Instances[1].Machine.MachineID != 3 || root.Instances[1].Protected != "untouched-ciphertext" || root.Instances[1].Panel.URL != retired.Panel.URL {
		t.Fatal("selected replacement changed another binding or the process health port")
	}
	got, err := os.ReadFile(nextCreds)
	if err != nil || !strings.Contains(string(got), previous) {
		t.Fatal("removed credentials still used by the retained binding")
	}
}

func TestInstallCountsOnlyMachineBindings(t *testing.T) {
	instances := []config.Config{
		{InstanceID: "local"},
		{InstanceID: "old", Machine: &config.MachineConfig{MachineID: 2}},
	}
	for n, want := range []int{-1, 1} {
		index, err := bindingIndex(instances[:n+1], "new", &installOptions{})
		if err != nil || index != want {
			t.Fatalf("bindingIndex with %d machine bindings = %d, %v", n, index, err)
		}
	}
}

func TestOnlyRequestedIdentityCanConfirmInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	unlock, err := lockInstallation(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	target := config.Config{Panel: config.PanelConfig{URL: "https://panel.example"}, Machine: &config.MachineConfig{MachineID: 1, Token: rand.Text()}}
	pending := installHeartbeatPath(path)
	expected := heartbeatIdentity(target.Panel.URL, target.Machine.MachineID, target.Machine.Token)
	if err := os.WriteFile(pending, []byte(expected), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []config.Config{
		{Panel: config.PanelConfig{URL: "https://other.example"}, Machine: target.Machine},
		{Panel: target.Panel, Machine: &config.MachineConfig{MachineID: 2, Token: target.Machine.Token}},
		{Panel: target.Panel, Machine: &config.MachineConfig{MachineID: 1, Token: rand.Text()}},
	} {
		if err := ConfirmInstallHeartbeat(path, &wrong); err != nil {
			t.Fatal(err)
		}
		if fileExists(pending + ".confirmed") {
			t.Fatal("different identity confirmed installation")
		}
	}
	if err := ConfirmInstallHeartbeat(path, &target); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, pending+".confirmed", expected)
	if err := os.Remove(pending + ".confirmed"); err != nil {
		t.Fatal(err)
	}
}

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
