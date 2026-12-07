package agentcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type upgradeOperations struct {
	localBinary string
	download    func(string, string) error
	// downloadChecksums 下载校验文件；为空时使用 download。
	downloadChecksums func(string, string) error
	// downloadSignature 下载签名文件；为空时使用 download。
	downloadSignature func(string, string) error
	publicKey         string
	run               func(string, ...string) ([]byte, error)
	beforeReplace     func() error
	afterReplace      func() error
	rollbackExtra     func() error
	restart           func() error
	rename            func(string, string) error
}

// upgradeBinaries 在目标程序目录同分区完成单二进制校验、硬链接备份、原子替换与失败回滚。
func upgradeBinaries(paths installPaths, release string, ops upgradeOperations) (string, error) {
	if err := validateUpgradeTarget(release); err != nil {
		return "", err
	}
	if err := os.MkdirAll(paths.binDir, 0o755); err != nil {
		return "", fmt.Errorf("prepare binary directory: %w", err)
	}
	stage, err := os.MkdirTemp(paths.binDir, ".yz-agent-upgrade-")
	if err != nil {
		return "", fmt.Errorf("create upgrade directory: %w", err)
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(stage)
		}
	}()

	staged := filepath.Join(stage, "yz-agent")
	if err := stageVerifiedBinary(staged, release, ops); err != nil {
		return "", err
	}

	target := paths.binary()
	backup := filepath.Join(stage, "previous-yz-agent")
	hadOld := false
	if info, statErr := os.Lstat(target); statErr == nil {
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return "", fmt.Errorf("binary path is not a regular file or symlink: %s", target)
		}
		if err := os.Link(target, backup); err != nil {
			return "", fmt.Errorf("create rollback link for %s: %w", target, err)
		}
		hadOld = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}

	if ops.beforeReplace != nil {
		if err := ops.beforeReplace(); err != nil {
			return "", err
		}
	}

	replaced := false
	rollback := func(cause error, restart bool) error {
		var restoreErrors []error
		if replaced {
			var err error
			if hadOld {
				err = ops.rename(backup, target)
			} else {
				err = os.Remove(target)
			}
			if err != nil {
				restoreErrors = append(restoreErrors, fmt.Errorf("restore %s: %w", target, err))
			}
		}
		if ops.rollbackExtra != nil {
			if err := ops.rollbackExtra(); err != nil {
				restoreErrors = append(restoreErrors, err)
			}
		}
		if len(restoreErrors) > 0 {
			keepBackup = true
			return errors.Join(cause, fmt.Errorf("rollback incomplete; recovery files retained in %s: %w", stage, errors.Join(restoreErrors...)))
		}
		if restart && ops.restart != nil {
			if err := ops.restart(); err != nil {
				return errors.Join(cause, fmt.Errorf("original binaries restored but service restart failed: %w", err))
			}
		}
		return fmt.Errorf("%w; original binaries restored", cause)
	}

	if err := ops.rename(staged, target); err != nil {
		return "", rollback(fmt.Errorf("replace %s: %w", target, err), false)
	}
	replaced = true

	if ops.afterReplace != nil {
		if err := ops.afterReplace(); err != nil {
			return "", rollback(err, hadOld)
		}
	}
	if ops.restart != nil {
		if err := ops.restart(); err != nil {
			return "", rollback(fmt.Errorf("upgrade restart failed: %w", err), true)
		}
	}
	return readInstalledUpgradeVersion(paths, release, ops)
}

func stageVerifiedBinary(staged, release string, ops upgradeOperations) error {
	if ops.localBinary != "" {
		if !fileExists(ops.localBinary) {
			return fmt.Errorf("未找到本地程序：%s", ops.localBinary)
		}
		if err := copyFileAtomic(ops.localBinary, staged, 0o755); err != nil {
			return fmt.Errorf("copy local binary: %w", err)
		}
	} else {
		pubKey := ops.publicKey
		if pubKey == "" {
			pubKey = releasePublicKeyPEM
		}
		if _, err := parseReleasePublicKey(pubKey); err != nil {
			return err
		}

		stageDir := filepath.Dir(staged)
		checksumsPath := filepath.Join(stageDir, "SHA256SUMS")
		signaturePath := filepath.Join(stageDir, "SHA256SUMS.sig")
		downloadChecksums := ops.downloadChecksums
		if downloadChecksums == nil {
			downloadChecksums = ops.download
		}
		downloadSignature := ops.downloadSignature
		if downloadSignature == nil {
			downloadSignature = ops.download
		}
		if err := downloadChecksums(resolveDownloadURL("SHA256SUMS", release), checksumsPath); err != nil {
			return fmt.Errorf("download release checksums: %w", err)
		}
		if err := downloadSignature(resolveDownloadURL("SHA256SUMS.sig", release), signaturePath); err != nil {
			return fmt.Errorf("download release signature: %w", err)
		}
		checksums, err := os.ReadFile(checksumsPath)
		if err != nil {
			return fmt.Errorf("read release checksums: %w", err)
		}
		signature, err := os.ReadFile(signaturePath)
		if err != nil {
			return fmt.Errorf("read release signature: %w", err)
		}
		if err := verifyReleaseSignature(checksums, signature, pubKey); err != nil {
			return err
		}
		artifact, err := releaseNodeArtifact(checksums, runtime.GOARCH)
		if err != nil {
			return err
		}
		if err := ops.download(resolveDownloadURL(artifact, release), staged); err != nil {
			return fmt.Errorf("download yz-agent: %w", err)
		}
		if err := verifyReleaseChecksum(staged, artifact, checksums); err != nil {
			return err
		}
		if err := os.Chmod(staged, 0o755); err != nil {
			return fmt.Errorf("chmod yz-agent: %w", err)
		}
	}

	out, err := ops.run(staged, "-v")
	if err != nil {
		return fmt.Errorf("yz-agent version check failed: %w", err)
	}
	if err := verifyUpgradeVersion(release, out); err != nil {
		return fmt.Errorf("yz-agent: %w", err)
	}
	return nil
}

func releaseNodeArtifact(checksums []byte, arch string) (string, error) {
	artifact := "yz-agent-linux-" + arch
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == artifact {
			return artifact, nil
		}
	}
	return "", errors.New("release checksums contain no yz-agent artifact for " + arch)
}

func verifyUpgradeVersion(target string, report []byte) error {
	actual := installedVersion("", report)
	if actual == "unknown" {
		return errors.New("invalid binary version output")
	}
	if target == "" || target == "latest" {
		return nil
	}
	cmp, err := compareReleaseVersions(actual, target)
	if err != nil {
		return err
	}
	if cmp != 0 {
		return fmt.Errorf("binary version %s does not match requested %s", actual, target)
	}
	return nil
}

func readInstalledUpgradeVersion(paths installPaths, target string, ops upgradeOperations) (string, error) {
	report, err := ops.run(paths.binary(), "-v")
	if err != nil {
		return "", fmt.Errorf("read installed version: %w", err)
	}
	if err := verifyUpgradeVersion(target, report); err != nil {
		return "", err
	}
	return installedVersion("", report), nil
}

func runUpgrade(args []string) error {
	return runUpgradeWithResult(args, func(string) {})
}

func runUpgradeWithResult(args []string, result func(string)) error {
	release := "latest"
	proxy := ""
	localBinary := ""
	binDirOverride := ""

	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) || args[i+1] == "" {
			return errors.New("用法：yz-agent upgrade [--version VERSION] [--github-proxy URL] [--binary PATH] [--bin-dir DIR]")
		}
		option, value := args[i], args[i+1]
		i++
		switch option {
		case "--version":
			if err := validateUpgradeTarget(value); err != nil {
				return err
			}
			release = value
		case "--github-proxy":
			var err error
			proxy, err = normalizeGitHubProxy(value)
			if err != nil {
				return err
			}
		case "--binary":
			localBinary = value
		case "--bin-dir":
			binDirOverride = value
		default:
			return errors.New("用法：yz-agent upgrade [--version VERSION] [--github-proxy URL] [--binary PATH] [--bin-dir DIR]")
		}
	}

	if err := ensureRoot("upgrade"); err != nil {
		return err
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return fmt.Errorf("unsupported architecture: %s", runtime.GOARCH)
	}

	unlock, err := lockInstallation(defaultInstallRoot)
	if err != nil {
		return err
	}
	defer unlock()

	prevPaths, err := loadInstallPaths(defaultBinDirFile)
	if err != nil {
		return err
	}
	if !fileExists(prevPaths.binary()) && !fileExists(defaultConfigPath) {
		return errors.New("未找到已安装程序，无法读取当前版本，已停止升级；首次安装请使用 install")
	}

	targetPaths := prevPaths
	if binDirOverride != "" {
		if err := os.MkdirAll(binDirOverride, 0o755); err != nil {
			return fmt.Errorf("create binary directory: %w", err)
		}
		resolved, err := resolveCanonicalBinDir(binDirOverride)
		if err != nil {
			return err
		}
		targetPaths = installPaths{binDir: resolved}
	}
	if err := checkTargetBinaryConflict(prevPaths, targetPaths, defaultSymlinkPath, true); err != nil {
		return err
	}

	downloader := newReleaseDownloader(proxy)
	if localBinary == "" {
		fmt.Printf("下载来源：%s\n", downloader.source())
		if release == "latest" {
			report, err := exec.Command(prevPaths.binary(), "-v").Output()
			if err != nil {
				return upgradeCheckFailure("current_version_failed", fmt.Errorf("读取当前版本失败，已停止升级：%w", err))
			}
			var message string
			release, message, err = planLatestUpgrade(context.Background(), installedVersion("", report), downloader.latestStableRelease)
			if err != nil {
				return err
			}
			if message != "" {
				if message == "up_to_date" {
					fmt.Println("已是最新版本")
				} else {
					fmt.Println("当前版本高于最新正式版，不自动降级")
				}
				result(message)
				return nil
			}
		}
	}

	manager, err := detectServiceManager()
	if err != nil {
		return err
	}
	spec, err := defaultServiceRenderSpec(manager)
	if err != nil {
		return err
	}
	servicePath, serviceContent, serviceMode, err := serviceDefinitionWithSpec(manager, targetPaths, spec)
	if err != nil {
		return err
	}

	snapshot, err := captureRollbackSnapshot(defaultInstallRoot, servicePath, defaultSymlinkPath)
	if err != nil {
		return err
	}

	healthPort := readConfiguredHealthPort(defaultConfigPath)
	replacementStarted := false
	restartingRollback := false

	fmt.Printf("Starting upgrade in %s...\n", targetPaths.binDir)
	newVer, err := upgradeBinaries(targetPaths, release, upgradeOperations{
		localBinary: localBinary,
		download: func(url, destination string) error {
			fmt.Printf("Downloading %s...\n", url)
			return downloader.download(url, destination)
		},
		downloadChecksums: func(url, destination string) error {
			fmt.Printf("Downloading %s...\n", url)
			return downloader.downloadChecksums(url, destination)
		},
		downloadSignature: func(url, destination string) error {
			fmt.Printf("Downloading %s...\n", url)
			return downloader.downloadSignature(url, destination)
		},
		run: func(file string, args ...string) ([]byte, error) {
			return exec.Command(file, args...).CombinedOutput()
		},
		beforeReplace: func() error {
			if fileExists(servicePath) || serviceStateForUnit(manager, spec.unitBaseName) == "active" {
				_ = runManagedService(manager, "stop", false)
			}
			if err := cleanupInstallationFirewall(defaultConfigPath); err != nil {
				return fmt.Errorf("清理旧防火墙规则失败：%w", err)
			}
			return nil
		},
		afterReplace: func() error {
			if err := updateCLISymlink(defaultSymlinkPath, targetPaths.binary()); err != nil {
				return err
			}
			if err := writeBinDirRecord(defaultBinDirFile, targetPaths.binDir); err != nil {
				return err
			}
			if err := writeFileAtomic(servicePath, serviceContent, serviceMode); err != nil {
				return err
			}
			if err := reloadServiceManager(manager); err != nil {
				return err
			}
			if targetPaths.binDir != prevPaths.binDir {
				_ = runManagedService(manager, "enable", false)
			}
			return nil
		},
		rollbackExtra: func() error {
			restartingRollback = true
			if fileExists(servicePath) || serviceStateForUnit(manager, spec.unitBaseName) == "active" {
				_ = runManagedService(manager, "stop", false)
			}
			if replacementStarted {
				_ = cleanupInstallationFirewall(defaultConfigPath)
			}
			if err := snapshot.restore(); err != nil {
				return err
			}
			healthPort = readConfiguredHealthPort(defaultConfigPath)
			return reloadServiceManager(manager)
		},
		restart: func() error {
			if restartingRollback && !snapshot.serviceExisted {
				_ = runManagedService(manager, "disable", false)
				return nil
			}
			if restartingRollback {
				resetFailedService(manager, spec.unitBaseName)
			} else {
				replacementStarted = true
			}
			fmt.Println("Restarting service...")
			if err := reloadServiceManager(manager); err != nil {
				return err
			}
			if err := runManagedService(manager, "restart", false); err != nil {
				return err
			}
			if err := waitForServiceHealth(manager, spec.unitBaseName, healthPort, defaultHealthWaitTimeout); err != nil {
				showRecentServiceLogs(manager, spec.unitBaseName, spec.openRCLogPath)
				return err
			}
			return nil
		},
		rename: os.Rename,
	})
	if err != nil {
		return err
	}

	if targetPaths.binDir != prevPaths.binDir && prevPaths.binary() != defaultSymlinkPath {
		if err := os.Remove(prevPaths.binary()); err != nil && !os.IsNotExist(err) {
			fmt.Printf("Warning: remove previous binary %s: %v\n", prevPaths.binary(), err)
		}
	}

	if root, err := loadWritableRootConfig(defaultConfigPath); err == nil {
		instances, _ := root.NormalizeInstances()
		if err := writeInstallMetaVersioned(defaultMetaPath, root, newVer, latestInstanceID(instances)); err != nil {
			fmt.Printf("Warning: update install metadata failed: %v\n", err)
		}
	}
	fmt.Printf("Upgrade complete (version: %s)\n", newVer)
	result("updated")
	return nil
}
