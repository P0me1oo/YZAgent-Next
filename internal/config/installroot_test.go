package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveInstallRootUsesDefaultAndRejectsFileTarget(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "yz-agent")
	if got, err := resolveInstallRoot(root); err != nil || got != root {
		t.Fatalf("未创建目录时应返回目标根目录: %s, %v", got, err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveInstallRoot(root); err != nil || got != root {
		t.Fatalf("已存在目录时应返回目标根目录: %s, %v", got, err)
	}
	fileTarget := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(fileTarget, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveInstallRoot(fileTarget); err == nil {
		t.Fatal("安装根目录为普通文件时必须拒绝")
	}
}

func TestInstallRootPathAndCanonicalConfigPath(t *testing.T) {
	if InstallRootPath() != DefaultInstallRoot {
		t.Fatalf("默认安装根目录错误: %s", InstallRootPath())
	}
	cfg := filepath.FromSlash("/etc/yz-agent/../yz-agent/config.yml")
	want := filepath.FromSlash("/etc/yz-agent/config.yml")
	if got := CanonicalConfigPath(cfg); got != want {
		t.Fatalf("CanonicalConfigPath 应收敛为规范化路径 %q, 实际 %q", want, got)
	}
}
