package agentcli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func testReleaseKeypair(t *testing.T, seedByte byte) (string, ed25519.PrivateKey) {
	t.Helper()
	seed := bytes.Repeat([]byte{seedByte}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	der, err := x509.MarshalPKIXPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	return pubPEM, priv
}

func signTestChecksums(priv ed25519.PrivateKey, checksums string) []byte {
	sig := ed25519.Sign(priv, []byte(checksums))
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n")
}

func upgradeFixture(t *testing.T) (installPaths, upgradeOperations) {
	t.Helper()
	paths := installPaths{binDir: t.TempDir()}
	if err := os.WriteFile(paths.binary(), []byte("old-yz-agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	pubPEM, priv := testReleaseKeypair(t, 0x42)
	artifact := "yz-agent-linux-" + runtime.GOARCH
	checksums := fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("new-yz-agent")), artifact)
	signature := signTestChecksums(priv, checksums)
	ops := upgradeOperations{
		publicKey: pubPEM,
		download: func(url, destination string) error {
			var data []byte
			switch path.Base(url) {
			case "SHA256SUMS":
				data = []byte(checksums)
			case "SHA256SUMS.sig":
				data = signature
			case artifact:
				data = []byte("new-yz-agent")
			default:
				return fmt.Errorf("unexpected artifact: %s", path.Base(url))
			}
			return os.WriteFile(destination, data, 0o600)
		},
		run: func(string, ...string) ([]byte, error) {
			return []byte("yz-agent v1.14.0 (test build)"), nil
		},
		restart: func() error { return nil },
		rename:  os.Rename,
	}
	return paths, ops
}

func requireFileContents(t *testing.T, file, expected string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil || string(data) != expected {
		t.Fatalf("%s 内容 = %q, 错误 = %v; 预期 %q", file, data, err, expected)
	}
}

func requireOriginalUpgradeFiles(t *testing.T, paths installPaths) {
	t.Helper()
	requireFileContents(t, paths.binary(), "old-yz-agent")
	requireNoUpgradeStage(t, paths)
}

func requireNoUpgradeStage(t *testing.T, paths installPaths) {
	t.Helper()
	entries, err := os.ReadDir(paths.binDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".yz-agent-upgrade-") {
			t.Fatalf("升级留下临时目录: %s", entry.Name())
		}
	}
}

func TestUpgradeDownloadsSingleCanonicalArtifactAndReplacesInPlace(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	downloads := 0
	download := ops.download
	ops.download = func(url, destination string) error {
		base := path.Base(url)
		if base != "SHA256SUMS" && base != "SHA256SUMS.sig" {
			downloads++
		}
		return download(url, destination)
	}
	for attempt := 0; attempt < 2; attempt++ {
		linksChecked := 0
		ops.rename = func(source, destination string) error {
			if filepath.Base(source) == "yz-agent" {
				original, err := os.Stat(destination)
				if err != nil {
					t.Fatal(err)
				}
				backup, err := os.Stat(filepath.Join(filepath.Dir(source), "previous-yz-agent"))
				if err != nil || !os.SameFile(original, backup) {
					t.Fatalf("备份必须硬链接复用原文件: %v", err)
				}
				linksChecked++
			}
			return os.Rename(source, destination)
		}
		ops.restart = func() error {
			stages, err := filepath.Glob(filepath.Join(paths.binDir, ".yz-agent-upgrade-*"))
			if err != nil || len(stages) != 1 {
				t.Fatalf("升级临时目录 = %v, 错误 = %v", stages, err)
			}
			if linksChecked != 1 {
				t.Fatalf("未确认备份硬链接身份: %d", linksChecked)
			}
			expectedOld := "old-yz-agent"
			if attempt > 0 {
				expectedOld = "new-yz-agent"
			}
			requireFileContents(t, filepath.Join(stages[0], "previous-yz-agent"), expectedOld)
			requireFileContents(t, paths.binary(), "new-yz-agent")
			return nil
		}
		ver, err := upgradeBinaries(paths, "v1.14.0", ops)
		if err != nil || ver != "v1.14.0" {
			t.Fatalf("升级结果 = %q, %v", ver, err)
		}
		requireNoUpgradeStage(t, paths)
	}
	if downloads != 2 {
		t.Fatalf("两次升级共应下载 2 次二进制，实际 = %d", downloads)
	}
}

func TestUpgradeSupportsLocalPreStagedBinary(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	local := filepath.Join(t.TempDir(), "local-yz-agent")
	if err := os.WriteFile(local, []byte("local-yz-agent-payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	ops.localBinary = local
	ops.download = func(string, string) error {
		t.Fatal("本地二进制模式不应发起远程下载")
		return nil
	}
	ver, err := upgradeBinaries(paths, "v1.14.0", ops)
	if err != nil || ver != "v1.14.0" {
		t.Fatalf("本地升级失败: %q, %v", ver, err)
	}
	requireFileContents(t, paths.binary(), "local-yz-agent-payload")
	requireNoUpgradeStage(t, paths)
}

func TestUpgradeRejectsLegacyOnlyChecksums(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	pubPEM, priv := testReleaseKeypair(t, 0x42)
	ops.publicKey = pubPEM
	checksums := fmt.Sprintf("%x  xboard-node-linux-%s\n", sha256.Sum256([]byte("legacy")), runtime.GOARCH)
	sig := signTestChecksums(priv, checksums)
	ops.download = func(url, destination string) error {
		switch path.Base(url) {
		case "SHA256SUMS":
			return os.WriteFile(destination, []byte(checksums), 0o600)
		case "SHA256SUMS.sig":
			return os.WriteFile(destination, sig, 0o600)
		default:
			t.Fatalf("不应回退下载旧版附件: %s", url)
			return nil
		}
	}
	if _, err := upgradeBinaries(paths, "v1.14.0", ops); err == nil {
		t.Fatal("仅含旧名称产物的校验清单应被拒绝")
	}
	requireOriginalUpgradeFiles(t, paths)
}

func TestUpgradeCleansInterruptedDownloads(t *testing.T) {
	t.Parallel()
	for _, artifact := range []string{"SHA256SUMS", "SHA256SUMS.sig", "yz-agent-linux-" + runtime.GOARCH} {
		t.Run(artifact, func(t *testing.T) {
			paths, ops := upgradeFixture(t)
			unrelated := filepath.Join(paths.binDir, "unrelated-file")
			if err := os.WriteFile(unrelated, []byte("existing-user-file"), 0o600); err != nil {
				t.Fatal(err)
			}
			download := ops.download
			ops.download = func(url, destination string) error {
				if path.Base(url) == artifact {
					if err := os.WriteFile(destination, []byte("partial"), 0o600); err != nil {
						return err
					}
					return syscall.ENOSPC
				}
				return download(url, destination)
			}
			ops.restart = func() error { t.Fatal("下载失败不能重启服务"); return nil }
			if _, err := upgradeBinaries(paths, "latest", ops); !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("升级错误 = %v", err)
			}
			requireOriginalUpgradeFiles(t, paths)
			requireFileContents(t, unrelated, "existing-user-file")
		})
	}
}

func TestUpgradeRejectsInvalidReleaseBeforeReplacement(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"checksum", "version"} {
		t.Run(failure, func(t *testing.T) {
			paths, ops := upgradeFixture(t)
			download := ops.download
			ops.download = func(url, destination string) error {
				if failure == "checksum" && strings.HasPrefix(path.Base(url), "yz-agent-linux-") {
					return os.WriteFile(destination, []byte("corrupt"), 0o600)
				}
				return download(url, destination)
			}
			ops.run = func(string, ...string) ([]byte, error) {
				if failure == "version" {
					return nil, errors.New("unsupported executable")
				}
				return []byte("yz-agent v1.14.0"), nil
			}
			ops.restart = func() error { t.Fatal("校验失败不能重启服务"); return nil }
			if _, err := upgradeBinaries(paths, "latest", ops); err == nil {
				t.Fatal("无效发布应被拒绝")
			}
			requireOriginalUpgradeFiles(t, paths)
		})
	}
}

func TestUpgradeRestoresFilesAfterReplacementError(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	ops.rename = func(source, destination string) error {
		if filepath.Base(source) == "yz-agent" {
			return errors.New("replace failed")
		}
		return os.Rename(source, destination)
	}
	ops.restart = func() error { t.Fatal("替换失败不能重启服务"); return nil }
	if _, err := upgradeBinaries(paths, "latest", ops); err == nil {
		t.Fatal("应报告替换失败")
	}
	requireOriginalUpgradeFiles(t, paths)
}

func TestUpgradeRestartsOriginalFilesOnFailure(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	restarts := 0
	ops.restart = func() error {
		restarts++
		if restarts == 1 {
			return errors.New("new service failed")
		}
		requireFileContents(t, paths.binary(), "old-yz-agent")
		return nil
	}
	if _, err := upgradeBinaries(paths, "latest", ops); err == nil || !strings.Contains(err.Error(), "original binaries restored") {
		t.Fatalf("升级错误 = %v", err)
	}
	if restarts != 2 {
		t.Fatalf("重启次数 = %d", restarts)
	}
	requireOriginalUpgradeFiles(t, paths)
}

func TestUpgradePreservesBackupWhenRollbackFails(t *testing.T) {
	t.Parallel()
	paths, ops := upgradeFixture(t)
	ops.restart = func() error { return errors.New("restart failed") }
	ops.rename = func(source, destination string) error {
		if filepath.Base(source) == "previous-yz-agent" {
			return errors.New("restore failed")
		}
		return os.Rename(source, destination)
	}
	_, err := upgradeBinaries(paths, "latest", ops)
	if err == nil || !strings.Contains(err.Error(), "recovery files retained") {
		t.Fatalf("应指出恢复文件位置: %v", err)
	}
	stages, err := filepath.Glob(filepath.Join(paths.binDir, ".yz-agent-upgrade-*"))
	if err != nil || len(stages) != 1 {
		t.Fatalf("恢复目录 = %v, 错误 = %v", stages, err)
	}
	requireFileContents(t, filepath.Join(stages[0], "previous-yz-agent"), "old-yz-agent")
}

func TestUpgradeDownloadsChecksumsAndSignatureBeforeBinary(t *testing.T) {
	paths, ops := upgradeFixture(t)
	ops.run = func(string, ...string) ([]byte, error) { return []byte("yz-agent v1.20.0"), nil }
	download := ops.download
	var requested []string
	ops.downloadChecksums = func(url, destination string) error {
		requested = append(requested, path.Base(url))
		return download(url, destination)
	}
	ops.downloadSignature = func(url, destination string) error {
		requested = append(requested, path.Base(url))
		return download(url, destination)
	}
	ops.download = func(url, destination string) error {
		if len(requested) < 2 || requested[0] != "SHA256SUMS" || requested[1] != "SHA256SUMS.sig" {
			t.Fatalf("程序下载前必须先取得校验清单与数字签名，实际顺序=%v", requested)
		}
		requested = append(requested, path.Base(url))
		return download(url, destination)
	}
	if _, err := upgradeBinaries(paths, "v1.20.0", ops); err != nil {
		t.Fatal(err)
	}
	if len(requested) != 3 || requested[0] != "SHA256SUMS" || requested[1] != "SHA256SUMS.sig" {
		t.Fatalf("下载顺序=%v", requested)
	}
}

func TestUpgradeAbortsWhenChecksumsOrSignatureInvalid(t *testing.T) {
	wrongPub, _ := testReleaseKeypair(t, 0x99)
	for _, tc := range []string{"missing-checksums", "missing-signature", "tampered-signature", "wrong-public-key", "empty-public-key"} {
		t.Run(tc, func(t *testing.T) {
			paths, ops := upgradeFixture(t)
			download := ops.download
			switch tc {
			case "missing-checksums":
				ops.downloadChecksums = func(string, string) error { return errors.New("HTTP 404") }
			case "missing-signature":
				ops.downloadSignature = func(string, string) error { return errors.New("HTTP 404") }
			case "tampered-signature":
				ops.downloadSignature = func(_, destination string) error {
					return os.WriteFile(destination, []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 64))+"\n"), 0o600)
				}
			case "wrong-public-key":
				ops.publicKey = wrongPub
			case "empty-public-key":
				if strings.TrimSpace(releasePublicKeyPEM) != "" {
					t.Skip("releasePublicKeyPEM already embedded")
				}
				ops.publicKey = ""
			}
			ops.download = func(url, destination string) error {
				if base := path.Base(url); base != "SHA256SUMS" && base != "SHA256SUMS.sig" {
					t.Fatalf("清单或签名未通过校验时不能下载或执行二进制: %s", base)
				}
				return download(url, destination)
			}
			ops.run = func(string, ...string) ([]byte, error) {
				t.Fatal("未通过验签时绝不能执行下载文件")
				return nil, nil
			}
			if _, err := upgradeBinaries(paths, "v2.18.0", ops); err == nil {
				t.Fatalf("预期 %s 失败并中止升级", tc)
			}
			requireOriginalUpgradeFiles(t, paths)
		})
	}
}

func TestChecksumSaveFailureDoesNotSkipVerification(t *testing.T) {
	paths, ops := upgradeFixture(t)
	ops.downloadChecksums = func(string, string) error {
		return &os.PathError{Op: "write", Path: "test-checksums", Err: syscall.ENOSPC}
	}
	ops.download = func(string, string) error { t.Fatal("清单写盘失败不能继续下载程序"); return nil }
	if _, err := upgradeBinaries(paths, "v2.18.0", ops); err == nil {
		t.Fatal("本地写盘失败不能当作远程清单缺失")
	}
	requireOriginalUpgradeFiles(t, paths)
}

func TestBase64InjectedReleasePublicKeyVerifiesUpgrade(t *testing.T) {
	paths, ops := upgradeFixture(t)
	ops.publicKey = base64.StdEncoding.EncodeToString([]byte(ops.publicKey))
	if _, err := upgradeBinaries(paths, "v1.14.0", ops); err != nil {
		t.Fatalf("单行 Base64 注入公钥应通过升级签名校验: %v", err)
	}
}

func TestUpgradeRejectsMalformedTargetBeforeDownload(t *testing.T) {
	for _, version := range []string{"dev", "v01.13.0", "v2.40.1-beta.1"} {
		t.Run(version, func(t *testing.T) {
			paths, ops := upgradeFixture(t)
			ops.download = func(string, string) error {
				t.Fatal("目标版本无效时仍尝试下载")
				return nil
			}
			if _, err := upgradeBinaries(paths, version, ops); upgradeErrorCode(err) != "latest_version_invalid" {
				t.Fatalf("未在升级入口拒绝无效目标版本: %v", err)
			}
			requireNoUpgradeStage(t, paths)
		})
	}
}

func TestWrongReleaseVersionCannotReplaceInstallation(t *testing.T) {
	for _, output := range []string{"yz-agent v0.0.1", "xboard-node v2.29.0", "invalid", "yz-agent dev"} {
		t.Run(output, func(t *testing.T) {
			paths, ops := upgradeFixture(t)
			ops.run = func(string, ...string) ([]byte, error) { return []byte(output), nil }
			ops.restart = func() error { t.Fatal("版本不匹配仍重启"); return nil }
			if _, err := upgradeBinaries(paths, "v2.29.0", ops); err == nil {
				t.Fatal("错版本升级报成功")
			}
			requireOriginalUpgradeFiles(t, paths)
		})
	}
	for _, actual := range []string{"yz-agent v1.13", "yz-agent 1.13.0", "yz-agent v1.13.0"} {
		if err := verifyUpgradeVersion("v1.13.0", []byte(actual)); err != nil {
			t.Fatal("合法版本号比较失败", err)
		}
	}
}
