//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTransparentHugePagesDisabledAtInit(t *testing.T) {
	got, err := transparentHugePagesDisabledFlag()
	if err != nil {
		t.Fatalf("PR_GET_THP_DISABLE: %v", err)
	}
	if got != 1 {
		t.Fatalf("PR_GET_THP_DISABLE = %d, want 1", got)
	}
}

func TestConvergeGOMAXPROCSSupportsCgroupV1AndV2AndEnvOverride(t *testing.T) {
	// cgroup v2 子路径配额 + cpuset
	v2Root := t.TempDir()
	subDir := filepath.Join(v2Root, "system.slice", "yz-agent.service")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "cpu.max"), []byte("150000 100000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2Root, "cpuset.cpus.effective"), []byte("0-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	procV2 := filepath.Join(v2Root, "proc.cgroup")
	if err := os.WriteFile(procV2, []byte("0::/system.slice/yz-agent.service\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cur := 16
	mockMaxProcs := func(n int) int {
		prev := cur
		if n > 0 {
			cur = n
		}
		return prev
	}
	convergeGOMAXPROCS(func(string) string { return "" }, 16, v2Root, procV2, mockMaxProcs)
	if cur != 2 {
		t.Fatalf("cgroup v2 1.5 核配额应向上收敛为 2，实际 %d", cur)
	}

	// 显式设置 GOMAXPROCS 环境变量时不覆盖。
	cur = 16
	convergeGOMAXPROCS(func(k string) string {
		if k == "GOMAXPROCS" {
			return "8"
		}
		return ""
	}, 16, v2Root, procV2, mockMaxProcs)
	if cur != 16 {
		t.Fatalf("显式 GOMAXPROCS 不应被覆盖，实际 %d", cur)
	}

	// cgroup v1 cpu,cpuacct + cpuset
	v1Root := t.TempDir()
	v1CPU := filepath.Join(v1Root, "cpu,cpuacct", "docker", "abc")
	v1Set := filepath.Join(v1Root, "cpuset", "docker", "abc")
	if err := os.MkdirAll(v1CPU, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v1Set, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1CPU, "cpu.cfs_quota_us"), []byte("300000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1CPU, "cpu.cfs_period_us"), []byte("100000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1Set, "cpuset.cpus"), []byte("0,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	procV1 := filepath.Join(v1Root, "proc.cgroup")
	if err := os.WriteFile(procV1, []byte("5:cpu,cpuacct:/docker/abc\n4:cpuset:/docker/abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cur = 32
	convergeGOMAXPROCS(func(string) string { return "" }, 32, v1Root, procV1, mockMaxProcs)
	if cur != 2 {
		t.Fatalf("cgroup v1 配额 3 核与绑核 2 核应取更小值 2，实际 %d", cur)
	}
}
