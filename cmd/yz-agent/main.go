package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/agentcli"
	"github.com/P0me1oo/YZ-Agent/internal/agentlog"
	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/buildinfo"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/machine"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/service"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
)

var (
	version       = "v7.0.0"
	buildTime     = "unknown"
	commit        = "unknown"
	processBootID = fmt.Sprintf("%x", randomBootID())
)

func randomBootID() []byte {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		panic(err)
	}
	return id
}

// 退出最多需要等待在途报告、失败重试和最终报告各 30 秒，以及内核排空。
const shutdownGracePeriod = 2 * time.Minute

func main() {
	args := os.Args[1:]
	// 显式 run 启动节点；保留旧服务及 Docker 使用的 -c 参数入口。
	if len(args) > 0 && args[0] == "run" {
		os.Args = append([]string{os.Args[0]}, args[1:]...)
	} else if len(args) == 0 || !strings.HasPrefix(args[0], "-") || args[0] == "-h" || args[0] == "--help" || args[0] == "--version" {
		if err := agentcli.Run(args, version, buildTime, commit); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	configPath := flag.String("c", "config.yml", "config file path")
	showVersion := flag.Bool("v", false, "show version")
	flag.Parse()

	if *showVersion {
		fmt.Println(buildinfo.Report("yz-agent", version, buildTime, commit))
		os.Exit(0)
	}
	nlog.ConfigureLogPolicies([]string{"startup"})
	defer nlog.CloseRuntimeLogs()

	pruneCtx, stopPrune := context.WithTimeout(context.Background(), 10*time.Second)
	_, pruneErr := config.PruneDeletedMachines(pruneCtx, *configPath, panel.CheckBindingDeleted)
	stopPrune()
	rootCfg, err := config.LoadRoot(*configPath)
	if err != nil {
		// 配置不可读时无法认证领取密钥，只返回固定启动失败阶段。
		fmt.Fprintln(os.Stderr, "failed to load config: configuration unavailable")
		os.Exit(1)
	}
	privacyCtx, stopPrivacy := context.WithTimeout(context.Background(), 45*time.Second)
	if err := config.PreparePrivacy(privacyCtx, *configPath, rootCfg); err != nil && !rootCfg.CanRetryMachinePrivacy() {
		stopPrivacy()
		startupFailure(rootCfg, "failed to prepare file protection", err)
		os.Exit(1)
	}
	stopPrivacy()

	instances, err := rootCfg.NormalizeInstances()
	if err != nil {
		startupFailure(rootCfg, "failed to normalize config", err)
		os.Exit(1)
	}
	configureLogPolicies(instances)
	profile := runtimeProfile(rootCfg, instances)
	config.InitLogger(profile.Log)
	if pruneErr != nil {
		nlog.Core().Warn("绑定清理未完成，稍后重试", "error", pruneErr)
	}
	// 输出写入普通文件时（OpenRC 日志或配置指定的日志文件）按大小轮转，避免占满磁盘。
	rotator := nlog.StartRotator(context.Background(), logRotationPaths(profile.Log.Output)...)

	// Apply runtime memory tuning before anything else allocates.
	applyRuntimeConfig(profile.Runtime)

	runWithReload(rootCfg, *configPath, rotator)
}

func logRotationPaths(output string) []string {
	files := nlog.StdoutFiles()
	if output != "" && output != "stdout" && output != "stderr" {
		files = append(files, output)
	}
	return files
}

func configureLogPolicies(instances []*config.Config) {
	var keys []string
	for _, instance := range instances {
		if instance.IsMachineMode() {
			keys = append(keys, nlog.LogPolicyKey(instance.Panel.URL, instance.Machine.MachineID, 0))
		}
	}
	nlog.ConfigureLogPolicies(keys)
	registerRuntimeLogs(instances)
}

func registerRuntimeLogs(instances []*config.Config) {
	for _, instance := range instances {
		instance.RegisterRuntimeLogs()
	}
}

// runWithReload restarts all node services when the config file changes.
func runWithReload(initialRoot *config.RootConfig, configPath string, rotator *nlog.Rotator) {
	var healthSrv *http.Server
	var healthPort int
	health := newHealthTracker()
	startHealth := func(port int, root *config.RootConfig) {
		healthPort = port
		if port <= 0 {
			return
		}
		address := fmt.Sprintf("127.0.0.1:%d", port)
		ln, err := net.Listen("tcp", address)
		if err != nil {
			startupFailure(root, "failed to start health check listener", err)
			os.Exit(1)
		}
		mux := http.NewServeMux()
		mux.Handle("/healthz", health)
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		healthSrv = srv
		go func() {
			nlog.Core().Debug("health check listening", "address", address)
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				nlog.Core().Warn("health check server stopped", "error", err)
			}
		}()
	}

	defer func() {
		if healthSrv != nil {
			healthSrv.Close()
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	cleanupWake := make(chan struct{}, 1)
	go resumeBindingCleanup(watchCtx, configPath, cleanupWake)
	reloadCh := make(chan *config.RootConfig, 1)
	var reloadMu sync.Mutex
	enqueueReload := func(cfg *config.RootConfig) {
		select {
		case cleanupWake <- struct{}{}:
		default:
		}
		instances, err := cfg.NormalizeInstances()
		if err == nil {
			err = config.ValidateStartupLayout(instances)
		}
		if err != nil {
			nlog.Core().Warn("invalid reload layout, keeping current config", "error", err)
			return
		}
		reloadMu.Lock()
		defer reloadMu.Unlock()
		select {
		case <-reloadCh:
		default:
		}
		reloadCh <- cfg
	}
	watcher, err := config.WatchConfigRoot(watchCtx, configPath, enqueueReload)
	if err != nil {
		nlog.Core().Warn("config watcher unavailable", "error", err)
	}
	if watcher != nil {
		defer watcher.Stop()
	}
	var pruneMu sync.Mutex
	pruneBinding := func(confirmed binding.Confirmation) {
		pruneMu.Lock()
		defer pruneMu.Unlock()
		changed, err := config.PruneConfirmedMachine(watchCtx, configPath, confirmed)
		if err != nil {
			nlog.Core().Warn("绑定清理未完成，稍后重试", "error", err)
		}
		if changed {
			if current, err := config.LoadRoot(configPath); err == nil {
				enqueueReload(current)
			}
		}
	}

	for root := initialRoot; ; {
		if port := root.EffectiveHealthPort(); port != healthPort {
			if healthSrv != nil {
				_ = healthSrv.Close()
				healthSrv = nil
			}
			startHealth(port, root)
		}
		if root.IsBindingIdle() {
			health.waitForBinding()
			select {
			case root = <-reloadCh:
				instances, err := root.NormalizeInstances()
				if err != nil {
					return
				}
				configureLogPolicies(instances)
				profile := runtimeProfile(root, instances)
				config.InitLogger(profile.Log)
				rotator.Update(logRotationPaths(profile.Log.Output)...)
				applyRuntimeConfig(profile.Runtime)
				continue
			case <-sigCh:
				return
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		if !root.PrivacyReady {
			privacy.ResetOwner(configPath)
			prepare, stop := context.WithTimeout(ctx, 45*time.Second)
			err := config.PreparePrivacy(prepare, configPath, root)
			stop()
			if err != nil && !root.CanRetryMachinePrivacy() {
				cancel()
				startupFailure(root, "failed to prepare file protection during reload", err)
				os.Exit(1)
			}
		}
		go config.WatchPrivacy(ctx, configPath, root, panel.CheckBindingDeleted, enqueueReload)

		instances, err := root.NormalizeInstances()
		if err != nil {
			startupFailure(root, "failed to normalize config", err)
			os.Exit(1)
		}
		if err := config.ValidateStartupLayout(instances); err != nil {
			startupFailure(root, "startup layout validation failed", err)
			os.Exit(1)
		}
		registerRuntimeLogs(instances)
		timeManager := timesync.New(instances[0].TimeSync)
		firewallManager, err := firewall.New(instances[0].Firewall, configPath)
		if err != nil {
			startupFailure(root, "防火墙管理器初始化失败", err)
			os.Exit(1)
		}
		var firewallInstances []string
		for _, instance := range instances {
			firewallInstances = append(firewallInstances, instance.InstanceID)
		}
		firewallManager.BeginDiscovery(firewallInstances)
		for _, instance := range instances {
			if instance.IsStandalone() {
				firewall.ExpectNodes(firewallManager, instance.InstanceID, []int{instance.Panel.NodeID})
			}
		}
		firewallManager.Start(ctx)
		stopShared := func() {
			timeManager.Stop()
			if err := firewallManager.Close(); err != nil {
				nlog.Core().Error("防火墙规则未完全清理，已保留恢复记录", "error", err)
			}
		}
		timesync.SetDefault(timeManager)
		health.setClock(timeManager)
		timeManager.Start(ctx)

		instanceHealthIDs, allHealthIDs := healthComponentIDs(instances)
		for _, instance := range instances {
			if instance.PrivacyError != nil {
				startupFailure(root, "instance file protection initialization failed", instance.PrivacyError)
				break
			}
		}
		// 多个面板或独立身份共享进程时，全局日志不能可靠归属，保留本地输出。
		nlog.SetGlobalScope("")
		if len(instances) == 1 && instances[0].IsMachineMode() {
			nlog.SetGlobalScope(instances[0].LogScope())
		}
		health.reset(allHealthIDs)

		errCh := make(chan error, 1)
		reportError := func(err error) {
			select {
			case errCh <- err:
			default:
			}
			// 单个节点或实例初始化失败不取消其他节点的共享上下文。
		}
		doneCh := make(chan struct{})
		var wg sync.WaitGroup
		for instanceIndex, instanceCfg := range instances {
			instanceCfg := instanceCfg
			healthIDs := instanceHealthIDs[instanceIndex]
			wg.Add(1)
			go func() {
				defer wg.Done()
				if instanceCfg.PrivacyError != nil {
					for _, id := range healthIDs {
						health.set(id, service.RuntimeFailed)
					}
					reportError(instanceCfg.PrivacyError)
					if instanceCfg.IsMachineMode() {
						// WatchPrivacy retries this identity even when it is the last binding.
						<-ctx.Done()
					}
					return
				}
				if instanceCfg.IsMachineMode() {
					nlog.Core().Info("starting machine instance", "instance", instanceCfg.InstanceID, "machine_id", instanceCfg.Machine.MachineID, "panel_url", instanceCfg.Panel.URL)
					orch := machine.New(instanceCfg)
					stopLogs := agentlog.StartWithClient(ctx, instanceCfg, orch.Client())
					defer stopLogs()
					orch.SetAgentRuntime(version, processBootID)
					orch.SetBindingDeletionHandler(pruneBinding)
					orch.SetFirewallController(firewallManager)
					orch.SetStatusHandler(func(status service.RuntimeStatus) {
						health.set(healthIDs[0], status)
					})
					if err := orch.Run(ctx); err != nil {
						nlog.Core().Error("machine instance exited with error", "instance", instanceCfg.InstanceID, "error", err)
						reportError(err)
					}
					return
				}
				svc := service.NewStandalone(instanceCfg)
				svc.SetFirewallController(firewallManager)
				svc.SetStatusHandler(func(status service.RuntimeStatus) {
					health.set(healthIDs[0], status)
				})
				if err := svc.Run(ctx); err != nil {
					nlog.Core().Error("standalone service exited with error", "instance", instanceCfg.InstanceID, "error", err)
					reportError(err)
				}
			}()
		}
		go func() { wg.Wait(); close(doneCh) }()

		var newRoot *config.RootConfig
		select {
		case newRoot = <-reloadCh:
			nlog.Core().Info("config changed, restarting all services...")
			cancel()
			if sig, shuttingDown := waitForReloadStop(doneCh, sigCh); shuttingDown {
				nlog.Core().Info(fmt.Sprintf("received %v during reload, shutting down...", sig))
				forceExitIfNeeded(waitForShutdown(doneCh, sigCh, shutdownGracePeriod), firewallManager.Close)
				stopShared()
				return
			}
		case sig := <-sigCh:
			nlog.Core().Info(fmt.Sprintf("received %v, shutting down...", sig))
			cancel()
			forceExitIfNeeded(waitForShutdown(doneCh, sigCh, shutdownGracePeriod), firewallManager.Close)
			stopShared()
			return
		case <-doneCh:
		}

		cancel()
		stopShared()

		if newRoot == nil {
			close(errCh)
			if err := <-errCh; err != nil {
				os.Exit(1)
			}
			nlog.Core().Info("stopped")
			return
		}

		// 退出期间文件可能连续变化。先排空旧通知，再读取最终文件；
		// 读取后到达的通知留给下一轮，避免启动窗口遗漏更新。
		reloadMu.Lock()
		select {
		case latest := <-reloadCh:
			newRoot = latest
		default:
		}
		reloadMu.Unlock()
		newRoot = readFinalReloadConfig(configPath, newRoot)
		newInstances, err := newRoot.NormalizeInstances()
		if err != nil {
			nlog.Core().Error("failed to normalize reloaded config", "error", err)
			os.Exit(1)
		}
		configureLogPolicies(newInstances)
		profile := runtimeProfile(newRoot, newInstances)
		config.InitLogger(profile.Log)
		rotator.Update(logRotationPaths(profile.Log.Output)...)
		applyRuntimeConfig(profile.Runtime)
		root = newRoot
		nlog.Core().Info("reload complete, services restarting with new config")
	}
}

func readFinalReloadConfig(path string, notified *config.RootConfig) *config.RootConfig {
	latest, err := config.LoadRoot(path)
	if err == nil {
		var instances []*config.Config
		instances, err = latest.NormalizeInstances()
		if err == nil {
			err = config.ValidateStartupLayout(instances)
		}
	}
	if err != nil {
		nlog.Core().Warn("final reload read failed, using last valid config", "error", err)
		return notified
	}
	return latest
}

type shutdownResult int

const (
	shutdownComplete shutdownResult = iota
	shutdownSecondSignal
	shutdownTimedOut
)

func waitForReloadStop(done <-chan struct{}, signals <-chan os.Signal) (os.Signal, bool) {
	select {
	case <-done:
		return nil, false
	case sig := <-signals:
		return sig, true
	}
}

func waitForShutdown(done <-chan struct{}, signals <-chan os.Signal, timeout time.Duration) shutdownResult {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return shutdownComplete
	case <-signals:
		return shutdownSecondSignal
	case <-timer.C:
		return shutdownTimedOut
	}
}

func forceExitIfNeeded(result shutdownResult, cleanup func() error) {
	var code int
	switch result {
	case shutdownSecondSignal:
		nlog.Core().Warn("received second signal, forcing exit")
		code = 1
	case shutdownTimedOut:
		nlog.Core().Error("shutdown timed out, forcing exit", "timeout", shutdownGracePeriod)
		code = 2
	default:
		return
	}
	if cleanup != nil {
		done := make(chan error, 1)
		go func() { done <- cleanup() }()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case err := <-done:
			if err != nil {
				nlog.Core().Warn("防火墙规则未完全清理，已保留恢复记录", "error", err)
			}
		case <-timer.C:
			nlog.Core().Warn("防火墙清理未在退出前完成，下次启动会检查遗留规则")
		}
	}
	os.Exit(code)
}

func healthComponentIDs(instances []*config.Config) ([][]string, []string) {
	perInstance := make([][]string, len(instances))
	var all []string
	for instanceIndex, instanceCfg := range instances {
		if instanceCfg.IsMachineMode() {
			id := fmt.Sprintf("instance/%d/machine", instanceIndex)
			perInstance[instanceIndex] = []string{id}
			all = append(all, id)
			continue
		}
		id := fmt.Sprintf("instance/%d/node/0", instanceIndex)
		perInstance[instanceIndex] = []string{id}
		all = append(all, id)
	}
	return perInstance, all
}

// applyRuntimeConfig wires up Go runtime memory limits from the config file.
// Both settings can also be overridden by environment variables (GOMEMLIMIT /
// GOGC) — the env vars take precedence because Go's runtime reads them before
// we can call these functions, but we set them here for completeness and so
// the values are logged.
func applyRuntimeConfig(rt config.RuntimeConfig) {
	// GOGC
	if rt.GoGCPercent > 0 {
		prev := debug.SetGCPercent(rt.GoGCPercent)
		nlog.Core().Info("runtime: GOGC set", "gogc", rt.GoGCPercent, "prev", prev)
	}

	// GOMEMLIMIT — parse human-readable size string (e.g. "30MiB")
	if rt.GoMemLimit != "" {
		limit, err := parseMemLimit(rt.GoMemLimit)
		if err != nil {
			nlog.Core().Warn("runtime: invalid gomemlimit, ignoring", "value", rt.GoMemLimit, "error", err)
		} else {
			prev := debug.SetMemoryLimit(limit)
			nlog.Core().Info("runtime: GOMEMLIMIT set",
				"limit", rt.GoMemLimit,
				"bytes", limit,
				"prev_bytes", prev,
			)
		}
	}
}

// parseMemLimit converts a human-readable size string to bytes.
// Supported suffixes: B, KB, MB, GB, TB, KiB, MiB, GiB, TiB (case-insensitive).
func parseMemLimit(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty memory limit")
	}
	suffixes := []struct {
		suffix string
		mult   int64
	}{
		{"TiB", 1 << 40},
		{"GiB", 1 << 30},
		{"MiB", 1 << 20},
		{"KiB", 1 << 10},
		{"TB", 1_000_000_000_000},
		{"GB", 1_000_000_000},
		{"MB", 1_000_000},
		{"KB", 1_000},
		{"B", 1},
	}
	mult := int64(1)
	numStr := s
	upper := strings.ToUpper(s)
	for _, sf := range suffixes {
		if strings.HasSuffix(upper, strings.ToUpper(sf.suffix)) {
			mult = sf.mult
			numStr = strings.TrimSpace(s[:len(s)-len(sf.suffix)])
			break
		}
	}
	if numStr == "" {
		return 0, fmt.Errorf("invalid memory limit %q", s)
	}
	digits := numStr
	if digits[0] == '-' {
		digits = digits[1:]
	}
	if digits == "" {
		return 0, fmt.Errorf("invalid memory limit %q", s)
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, fmt.Errorf("invalid memory limit %q", s)
		}
	}
	n, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse memory limit %q: %w", s, err)
	}
	if n <= 0 {
		return 0, fmt.Errorf("memory limit must be positive: %q", s)
	}
	if n > math.MaxInt64/mult {
		return 0, fmt.Errorf("memory limit %q overflows int64", s)
	}
	return n * mult, nil
}
