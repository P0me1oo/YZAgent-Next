package agentcli

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func kernelInitArgs(path string, extra ...string) []string {
	args := []string{
		"--mode", "machine", "--panel-url", "https://kernel.example.invalid",
		"--machine-id", "1", "--config", path, "--output", path,
		"--install-root", filepath.Join(filepath.Dir(path), "runtime"),
	}
	return append(args, extra...)
}

func loadKernelInstances(t *testing.T, path string) []*config.Config {
	t.Helper()
	raw, err := loadWritableRootConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range normalizeRootInstances(raw) {
		if inst.Panel.TokenEnv != "" {
			t.Setenv(inst.Panel.TokenEnv, rand.Text())
		}
		if inst.Machine != nil && inst.Machine.TokenEnv != "" {
			t.Setenv(inst.Machine.TokenEnv, rand.Text())
		}
	}
	root, err := config.LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		t.Fatal(err)
	}
	return instances
}

func TestConfigInitNewKernelDefaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"default", nil, "singbox"},
		{"machine", []string{"--mode", "machine", "--machine-id", "2"}, "singbox"},
		{"explicit_xray", []string{"--kernel", "xray"}, "xray"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yml")
			for range 2 {
				if err := runConfigInit(kernelInitArgs(path, tc.args...)); err != nil {
					t.Fatal(err)
				}
				instances := loadKernelInstances(t, path)
				if len(instances) != 1 || instances[0].Kernel.Type != tc.want {
					t.Fatalf("内核未按新绑定规则保存，期望 %s", tc.want)
				}
			}
		})
	}
}

func TestConfigInitPreservesExistingKernel(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"legacy_implicit", "panel:\n  url: https://kernel.example.invalid\nmachine:\n  machine_id: 1\n  token_env: KERNEL_DEFAULT_TEST_TOKEN\n"},
		{"legacy_xray", "kernel:\n  type: xray\n  log_level: debug\npanel:\n  url: https://kernel.example.invalid\nmachine:\n  machine_id: 1\n  token_env: KERNEL_DEFAULT_TEST_TOKEN\n"},
		{"legacy_singbox", "kernel:\n  type: singbox\n  log_level: debug\npanel:\n  url: https://kernel.example.invalid\nmachine:\n  machine_id: 1\n  token_env: KERNEL_DEFAULT_TEST_TOKEN\n"},
		{"inherited_xray", "kernel:\n  type: xray\ninstances:\n  - panel:\n      url: https://kernel.example.invalid\n    machine:\n      machine_id: 1\n      token_env: KERNEL_DEFAULT_TEST_TOKEN\n"},
		{"inherited_singbox", "kernel:\n  type: singbox\ninstances:\n  - panel:\n      url: https://kernel.example.invalid\n    machine:\n      machine_id: 1\n      token_env: KERNEL_DEFAULT_TEST_TOKEN\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yml")
			if err := os.WriteFile(path, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			before := loadKernelInstances(t, path)[0].Kernel
			for range 2 {
				if err := runConfigInit(kernelInitArgs(path)); err != nil {
					t.Fatal(err)
				}
				after := loadKernelInstances(t, path)[0].Kernel
				if !reflect.DeepEqual(before, after) {
					t.Fatal("重复安装改变了已有内核配置")
				}
			}
			if err := runConfigInit(kernelInitArgs(path, "--machine-id", "2")); err != nil {
				t.Fatal(err)
			}
			instances := loadKernelInstances(t, path)
			if len(instances) != 2 || instances[0].Kernel.Type != before.Type || instances[1].Kernel.Type != "singbox" {
				t.Fatal("新增绑定没有独立选择默认内核，或改变了已有绑定")
			}
		})
	}
}

func TestConfigInitExplicitKernelCanChangeExistingBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := runConfigInit(kernelInitArgs(path)); err != nil {
		t.Fatal(err)
	}
	if err := runConfigInit(kernelInitArgs(path, "--kernel", "xray")); err != nil {
		t.Fatal(err)
	}
	if got := loadKernelInstances(t, path)[0].Kernel.Type; got != "xray" {
		t.Fatalf("显式选择内核得到 %q，期望 xray", got)
	}
}

func TestConfigInitKernelErrorsDoNotOverwriteExistingFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		args []string
	}{
		{"invalid_config", "instances: [\n", nil},
		{"invalid_kernel", "kernel:\n  type: xray\n", []string{"--kernel", "unknown"}},
		{"empty_kernel", "kernel:\n  type: xray\n", []string{"--kernel", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yml")
			if err := os.WriteFile(path, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := runConfigInit(kernelInitArgs(path, tc.args...)); err == nil {
				t.Fatal("无效配置应返回错误")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != tc.yaml {
				t.Fatal("失败时覆盖了已有配置")
			}
		})
	}
}

func TestConfigInitRejectsNodeOnlyBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	for _, args := range [][]string{{"--mode", "node", "--node-id", "1"}, {"--mode", "node"}, {"--node-type", "vless"}} {
		if err := runConfigInit(kernelInitArgs(path, args...)); err == nil {
			t.Fatal("unexpected success", args)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected config file", err)
		}
	}
}
