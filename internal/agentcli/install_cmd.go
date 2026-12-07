package agentcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

const (
	defaultInstallHealthPort = 65530
	defaultHealthWaitTimeout = 180 * time.Second
)

type installOptions struct {
	mode               string
	panelURL           string
	token              string
	tokenExplicit      bool
	tokenFromStdin     bool
	machineID          int
	kernelType         string
	kernelExplicit     bool
	releaseVersion     string
	githubProxy        string
	localBinary        string
	binDir             string
	healthPort         int
	healthPortExplicit bool
	gomemlimit         string
	gogc               int
	httpConfirmed      bool

	// 供隔离集成测试定制路径与临时 systemd 属性，默认使用正式系统路径。
	installRoot    string
	serviceName    string
	serviceFile    string
	cliSymlinkPath string
	systemdRuntime bool
	systemdOptions []string
}

func parseInstallOptions(args []string, input io.Reader) (installOptions, error) {
	opts := installOptions{
		mode:           "machine",
		kernelType:     "singbox",
		releaseVersion: "latest",
		healthPort:     defaultInstallHealthPort,
		installRoot:    defaultInstallRoot,
		serviceName:    serviceName,
		cliSymlinkPath: defaultSymlinkPath,
	}

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--token-stdin":
			opts.tokenFromStdin = true
			continue
		case "--http-confirmed":
			opts.httpConfirmed = true
			continue
		case "--force-reconfigure", "--yes", "-y":
			continue
		case "--systemd-runtime":
			opts.systemdRuntime = true
			continue
		}
		if i+1 >= len(args) || args[i+1] == "" {
			return installOptions{}, fmt.Errorf("参数 %s 缺少值", args[i])
		}
		flagName, val := args[i], args[i+1]
		i++
		switch flagName {
		case "--mode":
			opts.mode = val
		case "--panel", "--panel-url", "-a", "--api":
			opts.panelURL = val
		case "--token", "-t":
			opts.token = val
			opts.tokenExplicit = true
		case "--machine-id":
			id, err := parsePositiveInt(val, "machine-id")
			if err != nil {
				return installOptions{}, errors.New("机器编号（--machine-id）必须是正整数")
			}
			opts.machineID = id
		case "--kernel", "-k":
			opts.kernelType = strings.ToLower(strings.TrimSpace(val))
			if opts.kernelType == "sing-box" {
				opts.kernelType = "singbox"
			}
			opts.kernelExplicit = true
		case "--version":
			if err := validateUpgradeTarget(val); err != nil {
				return installOptions{}, err
			}
			opts.releaseVersion = val
		case "--github-proxy":
			proxy, err := normalizeGitHubProxy(val)
			if err != nil {
				return installOptions{}, err
			}
			opts.githubProxy = proxy
		case "--binary":
			opts.localBinary = val
		case "--bin-dir":
			opts.binDir = val
		case "--health-port":
			port, err := strconv.Atoi(val)
			if err != nil || port < 0 || port > 65535 {
				return installOptions{}, errors.New("健康检查端口（--health-port）必须是 0 到 65535 的整数")
			}
			opts.healthPort = port
			opts.healthPortExplicit = true
		case "--gomemlimit":
			opts.gomemlimit = val
		case "--gogc":
			v, err := strconv.Atoi(val)
			if err != nil || v < 0 {
				return installOptions{}, fmt.Errorf("invalid --gogc: %s", val)
			}
			opts.gogc = v
		case "--install-root":
			opts.installRoot = val
		case "--service-name":
			opts.serviceName = val
		case "--service-file":
			opts.serviceFile = val
		case "--cli-symlink":
			opts.cliSymlinkPath = val
		case "--systemd-option":
			opts.systemdOptions = append(opts.systemdOptions, val)
		default:
			return installOptions{}, fmt.Errorf("未知安装参数：%s", flagName)
		}
	}

	if opts.tokenFromStdin {
		if opts.tokenExplicit {
			return installOptions{}, errors.New("--token 与 --token-stdin 不能同时指定")
		}
		tok, err := readInstallToken(input)
		if err != nil {
			return installOptions{}, err
		}
		opts.token = tok
	}

	if opts.mode != "machine" {
		return installOptions{}, fmt.Errorf("不支持的部署模式：%s", opts.mode)
	}
	if strings.TrimSpace(opts.panelURL) == "" {
		return installOptions{}, errors.New("请提供面板地址（--panel）")
	}
	if strings.TrimSpace(opts.token) == "" {
		return installOptions{}, errors.New("请提供认证令牌（--token）")
	}
	if opts.machineID <= 0 {
		return installOptions{}, errors.New("机器编号（--machine-id）必须是正整数")
	}
	switch opts.kernelType {
	case "singbox", "xray":
	default:
		return installOptions{}, errors.New("核心（--kernel）必须是 singbox 或 xray")
	}

	return opts, nil
}

func confirmHTTPPanelInteractive(panelURL string) (bool, error) {
	trimmed := strings.TrimSpace(panelURL)
	if !strings.HasPrefix(strings.ToLower(trimmed), "http://") {
		return false, nil
	}

	const warning = "[警告] 面板使用 HTTP，连接不会加密，也无法校验面板身份；认证令牌、配置和文件加密密钥可能被截获或篡改。"
	fmt.Fprintln(os.Stderr, warning)

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false, errors.New("HTTP 面板需要在交互终端手动确认，请在终端重新运行安装命令")
	}
	defer tty.Close()

	if !term.IsTerminal(int(tty.Fd())) {
		return false, errors.New("无法读取交互终端，已取消 HTTP 面板安装")
	}
	if !term.IsTerminal(int(os.Stderr.Fd())) {
		fmt.Fprintln(tty, warning)
	}
	fmt.Fprint(tty, "确认继续使用 HTTP 面板？[y/N]：")

	reader := bufio.NewReader(tty)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, errors.New("未收到确认，已取消 HTTP 面板安装")
	}
	switch strings.TrimSpace(line) {
	case "y", "Y", "yes", "YES", "Yes":
		fmt.Println("[信息] 已确认使用 HTTP 面板，继续安装")
		return true, nil
	default:
		return false, errors.New("已取消 HTTP 面板安装")
	}
}

func runInstall(args []string) error {
	return runInstallWithInput(args, os.Stdin)
}

func runInstallWithInput(args []string, input io.Reader) error {
	opts, err := parseInstallOptions(args, input)
	if err != nil {
		return err
	}
	if err := ensureRoot("install"); err != nil {
		return err
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return fmt.Errorf("unsupported architecture: %s", runtime.GOARCH)
	}
	if !opts.httpConfirmed {
		confirmed, err := confirmHTTPPanelInteractive(opts.panelURL)
		if err != nil {
			return err
		}
		opts.httpConfirmed = confirmed
	}

	manager, err := detectServiceManager()
	if err != nil {
		return err
	}

	return executeInstall(opts, manager)
}

func executeInstall(opts installOptions, manager serviceManager) error {
	configPath := filepath.Join(opts.installRoot, "config.yml")
	credentialsPath := filepath.Join(opts.installRoot, "credentials.env")
	metaPath := filepath.Join(opts.installRoot, "install-meta.json")
	binDirFile := filepath.Join(opts.installRoot, "bin-dir")

	unlock, err := lockInstallation(opts.installRoot)
	if err != nil {
		return err
	}
	defer unlock()

	prevPaths, err := loadInstallPaths(binDirFile)
	if err != nil {
		return err
	}
	targetPaths := prevPaths
	if opts.binDir != "" {
		if err := os.MkdirAll(opts.binDir, 0o755); err != nil {
			return fmt.Errorf("create binary directory: %w", err)
		}
		resolved, err := resolveCanonicalBinDir(opts.binDir)
		if err != nil {
			return err
		}
		targetPaths = installPaths{binDir: resolved}
	} else if !fileExists(binDirFile) {
		if err := os.MkdirAll(targetPaths.binDir, 0o755); err != nil {
			return fmt.Errorf("create binary directory: %w", err)
		}
		if resolved, resolveErr := resolveCanonicalBinDir(targetPaths.binDir); resolveErr == nil {
			targetPaths = installPaths{binDir: resolved}
			prevPaths = targetPaths
		}
	}

	if lstatExists(targetPaths.binary()) && !fileExists(configPath) && !fileExists(metaPath) {
		return fmt.Errorf("已有 yz-agent 程序缺少安装记录：%s", targetPaths.binary())
	}
	if err := checkTargetBinaryConflict(prevPaths, targetPaths, opts.cliSymlinkPath, false); err != nil {
		return err
	}

	spec, err := defaultServiceRenderSpec(manager)
	if err != nil {
		return err
	}
	spec.installRoot = opts.installRoot
	spec.configPath = configPath
	spec.credentialsPath = credentialsPath
	spec.unitBaseName = opts.serviceName
	if opts.serviceFile != "" {
		spec.serviceFilePath = opts.serviceFile
	} else if opts.serviceName != serviceName {
		if manager == serviceManagerSystemd {
			spec.serviceFilePath = "/etc/systemd/system/" + opts.serviceName + ".service"
		} else {
			spec.serviceFilePath = "/etc/init.d/" + opts.serviceName
		}
	}
	spec.extraSystemd = opts.systemdOptions
	servicePath, serviceContent, serviceMode, err := serviceDefinitionWithSpec(manager, targetPaths, spec)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "yz-agent-install-tx-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	downloader := newReleaseDownloader(opts.githubProxy)
	stagedConfig := filepath.Join(tmpDir, "config.yml")
	stagedCreds := filepath.Join(tmpDir, "credentials.env")
	stagedMeta := filepath.Join(tmpDir, "install-meta.json")

	snapshot, err := captureRollbackSnapshotWithPaths(opts.installRoot, configPath, credentialsPath, metaPath, binDirFile, servicePath, opts.cliSymlinkPath)
	if err != nil {
		return err
	}

	runSvc := func(action string) error {
		if opts.systemdRuntime && manager == serviceManagerSystemd && (action == "enable" || action == "disable") {
			return runCommand("systemctl", action, "--runtime", spec.unitBaseName+".service")
		}
		cmdSpec, err := serviceCommandForUnit(manager, spec.unitBaseName, spec.openRCLogPath, action, false, nil)
		if err != nil {
			return err
		}
		return runCommand(cmdSpec.name, cmdSpec.args...)
	}

	effectiveHealthPort := opts.healthPort
	replacementStarted := false
	restartingRollback := false

	installedVer, err := upgradeBinaries(targetPaths, opts.releaseVersion, upgradeOperations{
		localBinary: opts.localBinary,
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
			// 在替换正式文件前先生成合并配置与元数据到临时目录，确保配置错误不会破坏现场。
			initArgs := buildInstallConfigInitArgs(opts, configPath, credentialsPath, stagedConfig, stagedCreds, stagedMeta)
			if err := runConfigInitWithInput(initArgs, strings.NewReader(opts.token+"\n")); err != nil {
				return fmt.Errorf("生成安装配置失败：%w", err)
			}
			effectiveHealthPort = readConfiguredHealthPort(stagedConfig)
			if fileExists(servicePath) || serviceStateForUnit(manager, spec.unitBaseName) == "active" {
				_ = runSvc("stop")
			}
			if err := cleanupInstallationFirewall(configPath); err != nil {
				return fmt.Errorf("清理旧防火墙规则失败：%w", err)
			}
			return nil
		},
		afterReplace: func() error {
			if err := updateCLISymlink(opts.cliSymlinkPath, targetPaths.binary()); err != nil {
				return err
			}
			if err := writeBinDirRecord(binDirFile, targetPaths.binDir); err != nil {
				return err
			}
			if err := copyFileAtomic(stagedConfig, configPath, 0o600); err != nil {
				return err
			}
			if err := copyFileAtomic(stagedCreds, credentialsPath, 0o600); err != nil {
				return err
			}
			if err := copyFileAtomic(stagedMeta, metaPath, 0o600); err != nil {
				return err
			}
			if err := writeFileAtomic(servicePath, serviceContent, serviceMode); err != nil {
				return err
			}
			if err := reloadServiceManager(manager); err != nil {
				return err
			}
			return runSvc("enable")
		},
		rollbackExtra: func() error {
			restartingRollback = true
			if fileExists(servicePath) || serviceStateForUnit(manager, spec.unitBaseName) == "active" {
				_ = runSvc("stop")
			}
			if replacementStarted {
				_ = cleanupInstallationFirewall(configPath)
			}
			if err := snapshot.restore(); err != nil {
				return err
			}
			effectiveHealthPort = readConfiguredHealthPort(configPath)
			return reloadServiceManager(manager)
		},
		restart: func() error {
			if restartingRollback && !snapshot.serviceExisted {
				_ = runSvc("disable")
				return nil
			}
			if restartingRollback {
				resetFailedService(manager, spec.unitBaseName)
			} else {
				replacementStarted = true
			}
			action := "start"
			if restartingRollback || serviceStateForUnit(manager, spec.unitBaseName) == "active" {
				action = "restart"
			}
			if err := runSvc(action); err != nil {
				return err
			}
			if err := waitForServiceHealth(manager, spec.unitBaseName, effectiveHealthPort, defaultHealthWaitTimeout); err != nil {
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

	// 用实际安装得到的版本号刷新 install-meta.json（如指定 latest 时写入真实版本标签）。
	if root, loadErr := loadWritableRootConfig(configPath); loadErr == nil {
		instances, _ := root.NormalizeInstances()
		_ = writeInstallMetaVersioned(metaPath, root, installedVer, latestInstanceID(instances))
	}

	if targetPaths.binDir != prevPaths.binDir && prevPaths.binary() != opts.cliSymlinkPath {
		if err := os.Remove(prevPaths.binary()); err != nil && !os.IsNotExist(err) {
			fmt.Printf("[警告] 新安装已运行，但无法移除旧程序 %s：%v\n", prevPaths.binary(), err)
		}
	}

	printInstallCompletion(installedVer, spec.unitBaseName, string(manager), targetPaths.binary(), configPath, effectiveHealthPort)
	return nil
}

func buildInstallConfigInitArgs(opts installOptions, configIn, credsIn, configOut, credsOut, metaOut string) []string {
	initArgs := []string{
		"--mode", opts.mode,
		"--panel-url", opts.panelURL,
		"--machine-id", strconv.Itoa(opts.machineID),
		"--health-port", strconv.Itoa(opts.healthPort),
		"--version", opts.releaseVersion,
		"--output", configOut,
		"--credentials-out", credsOut,
		"--meta", metaOut,
		"--install-root", opts.installRoot,
		"--token-stdin",
	}
	if opts.kernelExplicit {
		initArgs = append(initArgs, "--kernel", opts.kernelType)
	}
	if fileExists(configIn) {
		initArgs = append(initArgs, "--config", configIn)
	}
	if fileExists(credsIn) {
		initArgs = append(initArgs, "--credentials-in", credsIn)
	}
	if opts.gomemlimit != "" {
		initArgs = append(initArgs, "--gomemlimit", opts.gomemlimit)
	}
	if opts.gogc > 0 {
		initArgs = append(initArgs, "--gogc", strconv.Itoa(opts.gogc))
	}
	if opts.httpConfirmed {
		initArgs = append(initArgs, "--http-confirmed")
	}
	return initArgs
}

func printInstallCompletion(ver, svcName, svcManager, binPath, cfgPath string, healthPort int) {
	fmt.Println("\n===========================================")
	fmt.Println("    YZ-Agent 安装完成")
	fmt.Println("===========================================")
	fmt.Printf("[配置] 版本：%s\n", ver)
	fmt.Printf("[配置] 服务：%s（%s，已运行）\n", svcName, svcManager)
	fmt.Printf("[配置] 程序：%s\n", binPath)
	fmt.Printf("[配置] 配置：%s\n", cfgPath)
	if healthPort > 0 {
		fmt.Printf("[配置] 健康检查：http://127.0.0.1:%d/healthz（已通过）\n", healthPort)
	} else {
		fmt.Println("[配置] 健康检查：已禁用，仅确认服务运行")
	}
	fmt.Printf("[配置] 管理命令：%s\n", binPath)
}

func checkTargetBinaryConflict(prevPaths, targetPaths installPaths, symlinkPath string, isUpgrade bool) error {
	target := targetPaths.binary()
	if targetPaths.binDir != prevPaths.binDir && lstatExists(target) {
		// 迁移到 /usr/bin 时仅允许替换指向旧 yz-agent 的符号链接。
		if filepath.Clean(target) == filepath.Clean(symlinkPath) {
			if linkTarget, err := os.Readlink(target); err == nil && filepath.Clean(linkTarget) == filepath.Clean(prevPaths.binary()) {
				return nil
			}
		}
		return fmt.Errorf("目标文件已存在：%s", target)
	}
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("程序路径不是普通文件或符号链接：%s", target)
		}
	}
	if !isUpgrade && symlinkPath != "" && filepath.Clean(symlinkPath) != filepath.Clean(target) && lstatExists(symlinkPath) {
		if linkTarget, err := os.Readlink(symlinkPath); err != nil || filepath.Clean(linkTarget) != filepath.Clean(prevPaths.binary()) {
			if !lstatExists(prevPaths.binary()) {
				return fmt.Errorf("命令入口已存在：%s", symlinkPath)
			}
		}
	}
	return nil
}

func updateCLISymlink(symlinkPath, binaryPath string) error {
	if symlinkPath == "" || filepath.Clean(symlinkPath) == filepath.Clean(binaryPath) {
		return nil
	}
	dir := filepath.Dir(symlinkPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpLink := filepath.Join(dir, fmt.Sprintf(".yz-agent-link-%d", time.Now().UnixNano()))
	_ = os.Remove(tmpLink)
	if err := os.Symlink(binaryPath, tmpLink); err != nil {
		return fmt.Errorf("create symlink %s -> %s: %w", symlinkPath, binaryPath, err)
	}
	if err := os.Rename(tmpLink, symlinkPath); err != nil {
		_ = os.Remove(tmpLink)
		return fmt.Errorf("replace symlink %s: %w", symlinkPath, err)
	}
	return nil
}

type fileBackupEntry struct {
	livePath   string
	backupName string
	mode       os.FileMode
	existed    bool
}

type rollbackSnapshot struct {
	backupDir      string
	files          []fileBackupEntry
	symlinkPath    string
	symlinkExisted bool
	symlinkTarget  string
	symlinkBackup  string
	serviceExisted bool
}

func captureRollbackSnapshot(installRoot, servicePath, symlinkPath string) (*rollbackSnapshot, error) {
	return captureRollbackSnapshotWithPaths(
		installRoot,
		filepath.Join(installRoot, "config.yml"),
		filepath.Join(installRoot, "credentials.env"),
		filepath.Join(installRoot, "install-meta.json"),
		filepath.Join(installRoot, "bin-dir"),
		servicePath,
		symlinkPath,
	)
}

func captureRollbackSnapshotWithPaths(installRoot, configPath, credsPath, metaPath, binDirFile, servicePath, symlinkPath string) (*rollbackSnapshot, error) {
	backupsRoot := filepath.Join(installRoot, "backups")
	if err := os.MkdirAll(backupsRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create backups directory: %w", err)
	}
	backupDir, err := os.MkdirTemp(backupsRoot, "install-")
	if err != nil {
		return nil, fmt.Errorf("create backup snapshot: %w", err)
	}

	serviceMode := os.FileMode(0o644)
	if info, err := os.Stat(servicePath); err == nil {
		serviceMode = info.Mode().Perm()
	}

	snap := &rollbackSnapshot{
		backupDir:      backupDir,
		symlinkPath:    symlinkPath,
		serviceExisted: fileExists(servicePath),
		files: []fileBackupEntry{
			{livePath: configPath, backupName: "config.yml", mode: 0o600},
			{livePath: credsPath, backupName: "credentials.env", mode: 0o600},
			{livePath: metaPath, backupName: "install-meta.json", mode: 0o600},
			{livePath: binDirFile, backupName: "bin-dir", mode: 0o644},
			{livePath: servicePath, backupName: "service", mode: serviceMode},
		},
	}

	for i := range snap.files {
		entry := &snap.files[i]
		if !fileExists(entry.livePath) {
			continue
		}
		if err := copyFileAtomic(entry.livePath, filepath.Join(backupDir, entry.backupName), entry.mode); err != nil {
			_ = os.RemoveAll(backupDir)
			return nil, fmt.Errorf("backup %s: %w", entry.livePath, err)
		}
		entry.existed = true
	}

	if symlinkPath != "" {
		if info, err := os.Lstat(symlinkPath); err == nil {
			snap.symlinkExisted = true
			if info.Mode()&os.ModeSymlink != 0 {
				target, readErr := os.Readlink(symlinkPath)
				if readErr != nil {
					_ = os.RemoveAll(backupDir)
					return nil, readErr
				}
				snap.symlinkTarget = target
			} else if info.Mode().IsRegular() {
				snap.symlinkBackup = filepath.Join(backupDir, "cli-entry")
				if err := copyFileAtomic(symlinkPath, snap.symlinkBackup, info.Mode().Perm()); err != nil {
					_ = os.RemoveAll(backupDir)
					return nil, err
				}
			}
		}
	}

	return snap, nil
}

func (s *rollbackSnapshot) restore() error {
	var errs []error
	for _, entry := range s.files {
		if entry.existed {
			if err := copyFileAtomic(filepath.Join(s.backupDir, entry.backupName), entry.livePath, entry.mode); err != nil {
				errs = append(errs, fmt.Errorf("restore %s: %w", entry.livePath, err))
			}
		} else {
			if err := os.Remove(entry.livePath); err != nil && !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("remove %s: %w", entry.livePath, err))
			}
		}
	}

	if s.symlinkPath != "" {
		if !s.symlinkExisted {
			if err := os.Remove(s.symlinkPath); err != nil && !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("remove symlink %s: %w", s.symlinkPath, err))
			}
		} else if s.symlinkTarget != "" {
			if err := updateCLISymlink(s.symlinkPath, s.symlinkTarget); err != nil {
				errs = append(errs, err)
			}
		} else if s.symlinkBackup != "" {
			if err := copyFileAtomic(s.symlinkBackup, s.symlinkPath, 0o755); err != nil {
				errs = append(errs, fmt.Errorf("restore %s: %w", s.symlinkPath, err))
			}
		}
	}

	return errors.Join(errs...)
}

func readConfiguredHealthPort(cfgPath string) int {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return 0
	}
	var root config.RootConfig
	if err := yaml.Unmarshal(data, &root); err != nil {
		return 0
	}
	return root.EffectiveHealthPort()
}

func waitForServiceHealth(manager serviceManager, unitBaseName string, healthPort int, maxWait time.Duration) error {
	return waitForHealthWith(
		func() bool { return serviceStateForUnit(manager, unitBaseName) == "active" },
		func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/healthz", healthPort), nil)
			if err != nil {
				return err
			}
			client := &http.Client{Transport: &http.Transport{Proxy: nil}}
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("healthz status %d", resp.StatusCode)
			}
			return nil
		},
		healthPort > 0,
		maxWait,
		time.Second,
	)
}

func waitForHealthWith(
	isActive func() bool,
	probe func(context.Context) error,
	healthEnabled bool,
	maxWait time.Duration,
	pollInterval time.Duration,
) error {
	if !isActive() {
		return errors.New("服务未处于运行状态")
	}
	if !healthEnabled {
		return nil
	}
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if !isActive() {
			return errors.New("服务在健康检查期间退出")
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		reqTimeout := 2 * time.Second
		if remaining < reqTimeout {
			reqTimeout = remaining
		}
		ctx, cancel := context.WithTimeout(context.Background(), reqTimeout)
		err := probe(ctx)
		cancel()
		if err == nil {
			return nil
		}
		if sleepDur := min(pollInterval, time.Until(deadline)); sleepDur > 0 {
			time.Sleep(sleepDur)
		}
	}
	return fmt.Errorf("等待健康检查超时（%s）", maxWait)
}

func showRecentServiceLogs(manager serviceManager, unitBaseName, logPath string) {
	switch manager {
	case serviceManagerSystemd:
		if _, err := exec.LookPath("journalctl"); err == nil {
			_ = runCommand("journalctl", "-u", unitBaseName+".service", "-n", "30", "--no-pager")
		}
	case serviceManagerOpenRC:
		if fileExists(logPath) {
			_ = runCommand("tail", "-n", "30", logPath)
		}
	}
}
