package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadRoot_ValidConfig(t *testing.T) {
	path := writeTemp(t, `
panel:
  url: "https://panel.example.com"
machine:
  token: "secret-token"
  machine_id: 5
kernel:
  type: singbox
  log_level: warn
log:
  level: debug
`)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	if len(instances) != 1 {
		t.Fatalf("instances: got %d, want 1", len(instances))
	}
	cfg := instances[0]
	if cfg.Panel.URL != "https://panel.example.com" {
		t.Errorf("url: got %q", cfg.Panel.URL)
	}
	if cfg.Machine.Token != "secret-token" {
		t.Errorf("token: got %q", cfg.Machine.Token)
	}
	if cfg.Machine.MachineID != 5 {
		t.Errorf("machine_id: got %d", cfg.Machine.MachineID)
	}
	if cfg.Kernel.Type != "singbox" {
		t.Errorf("kernel.type: got %q", cfg.Kernel.Type)
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("log.level: got %q", cfg.Log.Level)
	}
}

func TestLoadRoot_Defaults(t *testing.T) {
	path := writeTemp(t, `
panel:
  url: "https://panel.example.com"
machine:
  token: "tok"
  machine_id: 1
`)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	cfg := instances[0]
	if cfg.Kernel.Type != "xray" {
		t.Errorf("default kernel.type: got %q, want xray", cfg.Kernel.Type)
	}
	expectedDir := filepath.Dir(path)
	if cfg.Kernel.ConfigDir != expectedDir {
		t.Errorf("default config_dir: got %q, want %q", cfg.Kernel.ConfigDir, expectedDir)
	}
	if cfg.Kernel.LogLevel != "warn" {
		t.Errorf("default kernel log_level: got %q, want warn", cfg.Kernel.LogLevel)
	}
	if cfg.Log.Level != "info" {
		t.Errorf("default log.level: got %q, want info", cfg.Log.Level)
	}
	if cfg.Log.Output != "stdout" {
		t.Errorf("default log.output: got %q, want stdout", cfg.Log.Output)
	}
	if cfg.Cert.HTTPPort != 80 {
		t.Errorf("default http_port: got %d, want 80", cfg.Cert.HTTPPort)
	}
	expectedCertDir := filepath.Join(expectedDir, "certs")
	if cfg.Cert.CertDir != expectedCertDir {
		t.Errorf("default cert_dir: got %q, want %q", cfg.Cert.CertDir, expectedCertDir)
	}
}

func TestLoadRoot_ValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "missing_url",
			yaml: "panel:\nmachine:\n  token: tok\n  machine_id: 1\n",
		},
		{
			name: "missing_token",
			yaml: "panel:\n  url: https://example.com\nmachine:\n  machine_id: 1\n",
		},
		{
			name: "zero_machine_id",
			yaml: "panel:\n  url: https://example.com\nmachine:\n  token: tok\n  machine_id: 0\n",
		},
		{
			name: "negative_machine_id",
			yaml: "panel:\n  url: https://example.com\nmachine:\n  token: tok\n  machine_id: -1\n",
		},
		{
			name: "invalid_kernel_type",
			yaml: "panel:\n  url: https://example.com\nmachine:\n  token: tok\n  machine_id: 1\nkernel:\n  type: invalid\n",
		},
		{
			name: "invalid_yaml",
			yaml: "{{{{invalid yaml}}}",
		},
		{
			name: "node_only_panel_credentials",
			yaml: "panel:\n  url: https://panel.example.test\n  token: fixture\n  node_id: 1\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTemp(t, tc.yaml)
			root, err := LoadRoot(path)
			if err == nil {
				var instances []*Config
				instances, err = root.NormalizeInstances()
				if err == nil {
					err = ValidateStartupLayout(instances)
				}
			}
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
	if _, err := LoadRoot("/nonexistent/path/config.yaml"); err == nil {
		t.Fatal("expected error for missing file without env")
	}
}

func TestLoadRoot_CustomCertAndIntervals(t *testing.T) {
	path := writeTemp(t, `
panel:
  url: "https://example.com"
machine:
  token: "tok"
  machine_id: 1
cert:
  cert_mode: "file"
  domain: "node.example.com"
  cert_file: "/custom/cert.pem"
  key_file: "/custom/key.pem"
node:
  push_interval: 30
  pull_interval: 60
`)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	cfg := instances[0]
	if cfg.Cert.CertMode != "file" || cfg.Cert.Domain != "node.example.com" {
		t.Errorf("cert mode/domain: got %q / %q", cfg.Cert.CertMode, cfg.Cert.Domain)
	}
	if cfg.Cert.CertFile != "/custom/cert.pem" || cfg.Cert.KeyFile != "/custom/key.pem" {
		t.Errorf("cert/key file: got %q / %q", cfg.Cert.CertFile, cfg.Cert.KeyFile)
	}
	if cfg.Node.PushInterval != 30 || cfg.Node.PullInterval != 60 {
		t.Errorf("intervals: got %d / %d", cfg.Node.PushInterval, cfg.Node.PullInterval)
	}
}

func TestLoadRoot_StandaloneConfig(t *testing.T) {
	path := writeTemp(t, `
standalone:
  enabled: true
  node:
    protocol: "vless"
    server_port: 8443
    network: "ws"
    tls: 1
    network_settings:
      path: "/ws"
  users:
    - id: 1
      uuid: "11111111-1111-1111-1111-111111111111"
kernel:
  type: xray
cert:
  cert_mode: none
`)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	cfg := instances[0]
	if !cfg.IsStandalone() {
		t.Fatal("expected standalone mode to be enabled")
	}
	if cfg.Standalone.Node.Protocol != "vless" || cfg.Standalone.Node.ServerPort != 8443 {
		t.Errorf("standalone node: got %+v", cfg.Standalone.Node)
	}
	if len(cfg.Standalone.Users) != 1 || cfg.Standalone.Users[0].UUID != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("standalone users: got %+v", cfg.Standalone.Users)
	}

	missingUsers := writeTemp(t, `
standalone:
  enabled: true
  node:
    protocol: "trojan"
    server_port: 443
kernel:
  type: singbox
`)
	if _, err := LoadRoot(missingUsers); err == nil {
		t.Fatal("expected error for standalone mode without users")
	}

	untrustedProxy := writeTemp(t, `
standalone:
  enabled: true
  node:
    protocol: "trojan"
    server_port: 443
    accept_proxy_protocol: true
  users:
    - id: 1
      uuid: "11111111-1111-1111-1111-111111111111"
kernel:
  type: singbox
`)
	if _, err := LoadRoot(untrustedProxy); err == nil {
		t.Fatal("expected error for standalone accept_proxy_protocol without trusted_proxy_ips")
	}
}

func TestLoadRoot_TopLevelAndMultiInstances(t *testing.T) {
	path := writeTemp(t, `
instances:
  - panel:
      url: "https://panel-a.example.com"
    machine:
      token_env: "PANEL_A_TOKEN"
      machine_id: 1
    kernel:
      type: singbox
  - panel:
      url: "https://panel-b.example.com"
    machine:
      machine_id: 2
      token_env: "PANEL_B_MACHINE_TOKEN"
    kernel:
      type: singbox
`)
	t.Setenv("PANEL_A_TOKEN", "token-a")
	t.Setenv("PANEL_B_MACHINE_TOKEN", "token-b")
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	if len(instances) != 2 {
		t.Fatalf("instances: got %d, want 2", len(instances))
	}
	if instances[0].Machine.Token != "token-a" || instances[1].Machine.Token != "token-b" {
		t.Fatalf("unexpected machine tokens: %q / %q", instances[0].Machine.Token, instances[1].Machine.Token)
	}
	if instances[0].InstanceID == instances[1].InstanceID {
		t.Fatal("expected unique instance ids")
	}
}

func TestConfig_AutoInstanceIDStable(t *testing.T) {
	cfg := &Config{
		Panel:   PanelConfig{URL: "https://Panel.Example.com/"},
		Machine: &MachineConfig{MachineID: 1, Token: "tok"},
	}
	cfg.setDefaultsFrom("/etc/yz-agent")
	id1, err := cfg.AutoInstanceID()
	if err != nil {
		t.Fatalf("AutoInstanceID: %v", err)
	}
	id2, err := cfg.AutoInstanceID()
	if err != nil {
		t.Fatalf("AutoInstanceID second: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("ids differ: %q vs %q", id1, id2)
	}
}

func TestLoadRoot_InheritanceAndInstanceOrder(t *testing.T) {
	path := writeTemp(t, `
log:
  level: "debug"
  output: "stderr"
kernel:
  type: xray
  log_level: "error"
node:
  push_interval: 42
  pull_interval: 99
instances:
  - panel:
      url: "https://panel.example.com"
    machine:
      token: "tok-a"
      machine_id: 1
  - panel:
      url: "https://panel.example.com"
    machine:
      token: "tok-b"
      machine_id: 2
    log:
      level: "warn"
`)
	root, err := LoadRoot(path)
	if err != nil {
		t.Fatalf("LoadRoot: %v", err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatalf("NormalizeInstances: %v", err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatalf("ValidateStartupLayout: %v", err)
	}
	inst0, inst1 := instances[0], instances[1]
	if inst0.Log.Level != "debug" || inst0.Log.Output != "stderr" || inst0.Kernel.Type != "xray" || inst0.Kernel.LogLevel != "error" {
		t.Fatalf("inst0 inheritance mismatch: %+v", inst0)
	}
	if inst0.Node.PushInterval != 42 || inst0.Node.PullInterval != 99 {
		t.Fatalf("inst0 interval mismatch: %+v", inst0.Node)
	}
	if inst1.Log.Level != "warn" || inst1.Log.Output != "stderr" {
		t.Fatalf("inst1 log override mismatch: %+v", inst1.Log)
	}

	yamlTmpl := func(first, second int) string {
		return fmt.Sprintf(`
instances:
  - panel:
      url: "https://panel.example.com"
    machine:
      token: "tok-a"
      machine_id: %d
  - panel:
      url: "https://panel.example.com"
    machine:
      token: "tok-b"
      machine_id: %d
`, first, second)
	}
	root1, err := LoadRoot(writeTemp(t, yamlTmpl(1, 2)))
	if err != nil {
		t.Fatal(err)
	}
	insts1, err := root1.NormalizeInstances()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStartupLayout(insts1); err != nil {
		t.Fatal(err)
	}
	root2, err := LoadRoot(writeTemp(t, yamlTmpl(2, 1)))
	if err != nil {
		t.Fatal(err)
	}
	insts2, err := root2.NormalizeInstances()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStartupLayout(insts2); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{}
	for _, inst := range insts1 {
		dirs[inst.InstanceID] = filepath.Base(inst.Kernel.ConfigDir)
	}
	for _, inst := range insts2 {
		if dirs[inst.InstanceID] != filepath.Base(inst.Kernel.ConfigDir) {
			t.Fatalf("instance %q config_dir suffix changed on reorder", inst.InstanceID)
		}
	}
}

func TestRealityMinClientVerAndTimeSync(t *testing.T) {
	valid := []string{"0.0.0", "1.8.4", "26.3.27", "255.255.255"}
	for _, v := range valid {
		if err := ValidateRealityMinClientVer(v); err != nil {
			t.Errorf("ValidateRealityMinClientVer(%q) = %v, want nil", v, err)
		}
	}
	invalid := []string{"", "1", "1.2", "1.2.3.4", "1.2.x", "1.2.256", "-1.0.0", "v1.2.3", "1.2.3 "}
	for _, v := range invalid {
		if err := ValidateRealityMinClientVer(v); err == nil {
			t.Errorf("ValidateRealityMinClientVer(%q) = nil, want error", v)
		}
	}

	root, err := LoadRoot(writeTemp(t, `
panel:
  url: "https://panel.example.com"
machine:
  token: "secret-token"
  machine_id: 1
kernel:
  type: xray
  reality_min_client_ver: "26.3.27"
`))
	if err != nil {
		t.Fatal(err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStartupLayout(instances); err != nil {
		t.Fatal(err)
	}
	cfg := instances[0]
	if cfg.Kernel.RealityMinClientVersion() != "26.3.27" || !cfg.TimeSync.IsEnabled() {
		t.Fatalf("unexpected reality/timesync: %+v / %+v", cfg.Kernel, cfg.TimeSync)
	}

	if _, err := LoadRoot(writeTemp(t, `
panel:
  url: "https://panel.example.com"
machine:
  token: "secret-token"
  machine_id: 1
time_sync:
  warn_offset: 20
  error_offset: 10
  critical_offset: 25
`)); err == nil {
		t.Fatal("expected invalid time_sync threshold error")
	}

	enabled := true
	a := &Config{
		InstanceID: "a",
		TimeSync: TimeSyncConfig{
			Enabled:        &enabled,
			Servers:        []string{"time-a.example"},
			Interval:       600,
			Timeout:        3,
			WarnOffset:     5,
			ErrorOffset:    15,
			CriticalOffset: 25,
		},
	}
	b := *a
	b.InstanceID = "b"
	b.TimeSync.Servers = []string{"time-b.example"}
	if err := ValidateStartupLayout([]*Config{a, &b}); err == nil {
		t.Fatal("ValidateStartupLayout() error = nil, want time_sync conflict")
	}
}

func TestEveryIntervalRejectsNegativeAndOverflowValues(t *testing.T) {
	for _, section := range []string{"node", "ws"} {
		var fields reflect.Type
		if section == "node" {
			fields = reflect.TypeOf(NodeConfig{})
		} else {
			fields = reflect.TypeOf(WSConfig{})
		}
		for index := 0; index < fields.NumField(); index++ {
			field := fields.Field(index)
			t.Run(section+"."+field.Name, func(t *testing.T) {
				for _, invalid := range []int64{-1, 1 << 62} {
					node, ws := NodeConfig{}, WSConfig{}
					if section == "node" {
						reflect.ValueOf(&node).Elem().Field(index).SetInt(invalid)
					} else {
						reflect.ValueOf(&ws).Elem().Field(index).SetInt(invalid)
					}
					if err := ValidateIntervals(node, ws); err == nil {
						t.Fatalf("%s 允许 %d", field.Name, invalid)
					}
				}
			})
		}
	}
	if err := ValidateIntervals(NodeConfig{}, WSConfig{}); err != nil {
		t.Fatal("零值未保留默认语义")
	}
	if err := ValidateIntervals(NodeConfig{TrackInterval: 86400}, WSConfig{HandshakeTimeout: 300, BackoffInitial: 3600, BackoffMax: 3600}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateIntervals(NodeConfig{}, WSConfig{BackoffInitial: 61}); err == nil {
		t.Fatal("未校验默认最大退避与初始值关系")
	}
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("panel:\n  url: https://panel.example.test\nmachine:\n  token: test\n  machine_id: 1\nnode:\n  track_interval: -1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRoot(path); err == nil {
		t.Fatal("无效采样周期通过配置加载")
	}
}

func TestStandaloneLayoutUsesInstanceIdentity(t *testing.T) {
	a := &Config{InstanceID: "local-a", Kernel: KernelConfig{ConfigDir: filepath.Join(t.TempDir(), "a")}, Standalone: &StandaloneConfig{Enabled: true}}
	b := &Config{InstanceID: "local-b", Kernel: KernelConfig{ConfigDir: filepath.Join(t.TempDir(), "b")}, Standalone: &StandaloneConfig{Enabled: true}}
	if err := ValidateStartupLayout([]*Config{a, b}); err != nil {
		t.Fatal(err)
	}
	autoA, err := a.AutoInstanceID()
	if err != nil {
		t.Fatal(err)
	}
	autoB, err := b.AutoInstanceID()
	if err != nil || autoA == autoB {
		t.Fatal("目录独立的本地实例生成相同身份")
	}
	b.InstanceID = a.InstanceID
	if err := ValidateStartupLayout([]*Config{a, b}); err == nil {
		t.Fatal("重复实例身份未拒绝")
	}
	b.InstanceID = "local-b"
	b.Kernel.ConfigDir = a.Kernel.ConfigDir
	if err := ValidateStartupLayout([]*Config{a, b}); err == nil {
		t.Fatal("独立运行绕过目录冲突")
	}
	b.Kernel.ConfigDir = "other"
	a.Standalone, b.Standalone = nil, nil
	a.Panel, b.Panel = PanelConfig{URL: "https://panel.test"}, PanelConfig{URL: "https://panel.test"}
	a.Machine, b.Machine = &MachineConfig{MachineID: 1, Token: "tok"}, &MachineConfig{MachineID: 1, Token: "tok"}
	if err := ValidateStartupLayout([]*Config{a, b}); err == nil {
		t.Fatal("真实面板重复绑定未拒绝")
	}
}
