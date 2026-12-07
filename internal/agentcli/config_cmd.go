package agentcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"gopkg.in/yaml.v3"
)

func runConfig(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yz-agent config <init|health-port|kernel|refresh-meta|bin-dir|cleanup-firewall>")
	}
	switch args[0] {
	case "init":
		return runConfigInit(args[1:])
	case "health-port":
		return runConfigHealthPort(args[1:])
	case "kernel":
		return runConfigKernel(args[1:])
	case "refresh-meta":
		return runConfigRefreshMeta(args[1:])
	case "bin-dir":
		return runConfigBinDir(args[1:])
	case "cleanup-firewall":
		if len(args) != 3 || args[1] != "--config" {
			return errors.New("cleanup-firewall requires --config PATH")
		}
		return cleanupInstallationFirewall(args[2])
	default:
		return fmt.Errorf("unknown config command: %s", args[0])
	}
}

func cleanupInstallationFirewall(cfgPath string) error {
	if !fileExists(cfgPath) {
		return nil
	}
	cfg, err := config.LoadFirewall(cfgPath)
	if err != nil {
		return err
	}
	manager, err := firewall.New(cfg, cfgPath)
	if err != nil {
		return err
	}
	return manager.Close()
}

func loadWritableRootConfig(path string) (*config.RootConfig, error) {
	return config.LoadWritableRoot(path)
}

func normalizeRootInstances(root *config.RootConfig) []config.Config {
	if len(root.Instances) > 0 {
		return append([]config.Config(nil), root.Instances...)
	}
	if root.Config.Panel.URL != "" || root.Config.Machine != nil || root.Config.IsStandalone() {
		return []config.Config{root.Config}
	}
	return nil
}

// promoteRootToInstances 提取可编辑的实例切片；当单实例根配置转为多实例时清理根级身份与私有字段，防止泄漏给新实例。
func promoteRootToInstances(root *config.RootConfig) []config.Config {
	if len(root.Instances) > 0 {
		if root.Config.Panel.URL != "" || root.Config.Machine != nil || root.Config.IsStandalone() {
			root.Config = config.Config{
				HealthPort: root.HealthPort,
				Runtime:    root.Runtime,
				TimeSync:   root.TimeSync,
				Firewall:   root.Firewall,
				Forwarding: root.Forwarding,
			}
		}
		return append([]config.Config(nil), root.Instances...)
	}
	if root.Config.Panel.URL != "" || root.Config.Machine != nil || root.Config.IsStandalone() {
		inst := root.Config
		root.Config = config.Config{
			HealthPort: root.HealthPort,
			Runtime:    root.Runtime,
			TimeSync:   root.TimeSync,
			Firewall:   root.Firewall,
			Forwarding: root.Forwarding,
		}
		return []config.Config{inst}
	}
	return nil
}

// xrayUnsupportedInbounds 列出仅 sing-box 支持的独立入站协议。
var xrayUnsupportedInbounds = map[string]bool{
	"tuic":   true,
	"naive":  true,
	"anytls": true,
	"mieru":  true,
	"socks":  true,
	"http":   true,
}

func runConfigKernel(args []string) error {
	cfgPath := defaultConfigPath
	target := ""
	instanceID := ""
	force := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config":
			if i+1 >= len(args) {
				return errors.New("--config requires a path")
			}
			i++
			cfgPath = args[i]
		case "--instance":
			if i+1 >= len(args) {
				return errors.New("--instance requires an instance id")
			}
			i++
			instanceID = args[i]
		case "--force":
			force = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			if target != "" {
				return errors.New("kernel type given more than once")
			}
			target = args[i]
		}
	}

	switch strings.ToLower(strings.TrimSpace(target)) {
	case "xray":
		target = "xray"
	case "singbox", "sing-box":
		target = "singbox"
	case "":
		return errors.New("usage: yz-agent config kernel <xray|singbox> [--instance ID] [--config PATH] [--force]")
	default:
		return fmt.Errorf("kernel must be xray or singbox, got %q", target)
	}

	root, err := loadWritableRootConfig(cfgPath)
	if err != nil {
		return err
	}
	instances := promoteRootToInstances(root)
	if len(instances) == 0 {
		return fmt.Errorf("no instance found in %s", cfgPath)
	}

	for i := range instances {
		if instances[i].InstanceID == "" {
			if autoID, idErr := instances[i].AutoInstanceID(); idErr == nil {
				instances[i].InstanceID = autoID
			}
		}
	}

	matched := 0
	changed := 0
	for i := range instances {
		if instanceID != "" && instances[i].InstanceID != instanceID {
			continue
		}
		matched++

		protocol := ""
		if instances[i].Standalone != nil {
			protocol = strings.ToLower(strings.TrimSpace(instances[i].Standalone.Node.Protocol))
		}
		if target == "xray" && protocol != "" && xrayUnsupportedInbounds[protocol] && !force {
			return fmt.Errorf(
				"instance %s serves %q, which the xray kernel cannot host; pass --force to switch anyway",
				instances[i].InstanceID, protocol,
			)
		}

		from := instances[i].Kernel.Type
		if from == "" {
			from = "xray"
		}
		if from == target {
			fmt.Printf("%s: already %s\n", instances[i].InstanceID, target)
			continue
		}
		instances[i].Kernel.Type = target
		changed++
		fmt.Printf("%s: %s -> %s\n", instances[i].InstanceID, from, target)
	}

	if matched == 0 {
		return fmt.Errorf("instance %q not found in %s", instanceID, cfgPath)
	}
	if changed == 0 {
		return nil
	}

	root.Instances = instances
	if err := config.SaveRoot(cfgPath, root); err != nil {
		return err
	}
	fmt.Printf("updated %d instance(s) in %s\n", changed, cfgPath)
	fmt.Println("restart the service to apply: yz-agent service restart")
	return nil
}

func runConfigRefreshMeta(args []string) error {
	configPath := defaultConfigPath
	metaPath := defaultMetaPath
	releaseVersion := ""
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			break
		}
		switch args[i] {
		case "--config":
			i++
			configPath = args[i]
		case "--meta":
			i++
			metaPath = args[i]
		case "--version":
			i++
			releaseVersion = args[i]
		}
	}
	if strings.TrimSpace(releaseVersion) == "" {
		return errors.New("--version is required")
	}
	root, err := loadWritableRootConfig(configPath)
	if err != nil {
		return err
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		return err
	}
	return writeInstallMetaVersioned(metaPath, root, releaseVersion, latestInstanceID(instances))
}

func runConfigInit(args []string) error {
	return runConfigInitWithInput(args, os.Stdin)
}

func runConfigInitWithInput(args []string, input io.Reader) error {
	var (
		httpConfirmed  bool
		configIn       string
		configOut      string
		credentialsIn  string
		credentialsOut string
		metaPath       string
		mode           string
		panelURL       string
		machineID      int
		kernelType     string
		kernelExplicit bool
		healthPort     int
		gomemlimit     string
		gogc           int
		installRoot    string
		token          string
		tokenExplicit  bool
		tokenFromStdin bool
		releaseVersion string
	)

	for i := 0; i < len(args); i++ {
		if args[i] == "--http-confirmed" {
			httpConfirmed = true
			continue
		}
		if args[i] == "--token-stdin" {
			tokenFromStdin = true
			continue
		}
		if i+1 >= len(args) {
			return fmt.Errorf("missing value for %s", args[i])
		}
		switch args[i] {
		case "--config":
			i++
			configIn = args[i]
		case "--output":
			i++
			configOut = args[i]
		case "--credentials-in":
			i++
			credentialsIn = args[i]
		case "--credentials-out":
			i++
			credentialsOut = args[i]
		case "--meta":
			i++
			metaPath = args[i]
		case "--mode":
			i++
			mode = args[i]
		case "--panel-url", "--panel", "-a", "--api":
			i++
			panelURL = args[i]
		case "--machine-id":
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid --machine-id: %w", err)
			}
			machineID = v
		case "--kernel", "-k":
			i++
			kernelType = args[i]
			kernelExplicit = true
		case "--health-port":
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid --health-port: %w", err)
			}
			healthPort = v
		case "--gomemlimit":
			i++
			gomemlimit = args[i]
		case "--gogc":
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid --gogc: %w", err)
			}
			gogc = v
		case "--install-root":
			i++
			installRoot = args[i]
		case "--token", "-t":
			i++
			token = args[i]
			tokenExplicit = true
		case "--version":
			i++
			releaseVersion = args[i]
		default:
			return fmt.Errorf("unknown config init argument: %s", args[i])
		}
	}

	if tokenFromStdin {
		if tokenExplicit {
			return errors.New("--token and --token-stdin cannot be combined")
		}
		var err error
		token, err = readInstallToken(input)
		if err != nil {
			return err
		}
	}
	if mode != "machine" {
		return errors.New("YZboard-Next requires --mode machine")
	}
	if panelURL == "" {
		return errors.New("--panel-url is required")
	}
	if machineID <= 0 {
		return errors.New("--machine-id is required for machine mode")
	}

	if !kernelExplicit {
		kernelType = "singbox"
	} else {
		switch strings.ToLower(strings.TrimSpace(kernelType)) {
		case "xray":
			kernelType = "xray"
		case "singbox", "sing-box":
			kernelType = "singbox"
		default:
			return fmt.Errorf("kernel must be xray or singbox, got %q", kernelType)
		}
	}

	inst := config.Config{
		Panel: config.PanelConfig{URL: panelURL},
		Kernel: config.KernelConfig{
			Type:     kernelType,
			LogLevel: "warn",
		},
		Log:        config.LogConfig{Level: "info", Output: "stdout"},
		HealthPort: healthPort,
		Machine:    &config.MachineConfig{MachineID: machineID},
	}
	if httpConfirmed {
		confirmedURL := privacy.NormalizePanelURL(panelURL)
		if !strings.HasPrefix(confirmedURL, "http://") {
			return errors.New("HTTP 确认仅适用于有效的 http:// 面板入口")
		}
		inst.Panel.HTTPConfirmedURL = confirmedURL
	}

	instanceID, err := inst.AutoInstanceID()
	if err != nil {
		return fmt.Errorf("generate instance ID: %w", err)
	}
	inst.InstanceID = instanceID

	if installRoot == "" {
		installRoot = defaultInstallRoot
	}
	inst.Kernel.ConfigDir = filepath.Join(installRoot, "instances", instanceID)

	envKey := "INSTANCE_" + strings.ToUpper(strings.ReplaceAll(instanceID, "-", "_")) + "_MACHINE_TOKEN"
	inst.Machine.TokenEnv = envKey
	inst.Machine.Token = token

	if gomemlimit != "" {
		inst.Runtime.GoMemLimit = gomemlimit
	}
	if gogc > 0 {
		inst.Runtime.GoGCPercent = gogc
	}

	root := &config.RootConfig{}
	var instances []config.Config
	if configIn != "" {
		probeCtx, stopProbe := context.WithTimeout(context.Background(), 10*time.Second)
		loaded, loadErr := config.LoadWritableBindingRoot(probeCtx, configIn, panel.CheckBindingDeleted)
		stopProbe()
		if loadErr == nil {
			root = loaded
			rawInstances := promoteRootToInstances(root)
			seen := make(map[string]bool, len(rawInstances))
			for _, existing := range rawInstances {
				if autoID, idErr := existing.AutoInstanceID(); idErr == nil && autoID != "" {
					existing.InstanceID = autoID
				}
				id := existing.InstanceID
				if id != "" && seen[id] {
					continue
				}
				if id != "" {
					seen[id] = true
				}
				instances = append(instances, existing)
			}
		} else if !errors.Is(loadErr, os.ErrNotExist) {
			return loadErr
		}
	}

	replaced := false
	for i, existing := range instances {
		if existing.InstanceID == instanceID {
			if !httpConfirmed && privacy.NormalizePanelURL(existing.Panel.HTTPConfirmedURL) == privacy.NormalizePanelURL(panelURL) {
				inst.Panel.HTTPConfirmedURL = existing.Panel.HTTPConfirmedURL
			}
			updated := existing
			updated.Panel, updated.Machine = inst.Panel, inst.Machine
			if kernelExplicit {
				updated.Kernel.Type = inst.Kernel.Type
			}
			if healthPort != 0 {
				updated.HealthPort = healthPort
			}
			if gomemlimit != "" {
				updated.Runtime.GoMemLimit = gomemlimit
			}
			if gogc > 0 {
				updated.Runtime.GoGCPercent = gogc
			}
			inst = updated
			if !kernelExplicit {
				inst.Kernel = existing.Kernel
			}
			instances[i] = inst
			replaced = true
			break
		}
	}
	if !replaced {
		instances = append(instances, inst)
	}
	root.Instances = instances
	root.BindingIdle = false

	if configOut == "" {
		configOut = configIn
	}
	if configOut == "" {
		return errors.New("--output (or --config) is required")
	}
	if err := config.SaveRoot(configOut, root); err != nil {
		return err
	}

	if token != "" && credentialsOut != "" {
		if err := mergeCredentials(credentialsIn, credentialsOut, envKey, token); err != nil {
			return err
		}
		if err := root.PruneDeletedCredentials(credentialsOut, configOut); err != nil {
			return err
		}
	}

	if metaPath != "" {
		if err := writeInstallMetaVersioned(metaPath, root, releaseVersion, instanceID); err != nil {
			return err
		}
	}

	fmt.Printf("INSTANCE_ID=%s\n", instanceID)
	fmt.Printf("ENV_KEY=%s\n", envKey)
	return nil
}

func mergeCredentials(srcPath, dstPath, key, value string) error {
	entries := make(map[string]string)
	var order []string
	if srcPath != "" {
		data, err := os.ReadFile(srcPath)
		if err == nil {
			for _, raw := range strings.Split(string(data), "\n") {
				line := strings.TrimSpace(raw)
				if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
					continue
				}
				k, v, _ := strings.Cut(line, "=")
				if _, exists := entries[k]; !exists {
					order = append(order, k)
				}
				entries[k] = v
			}
		}
	}
	if _, exists := entries[key]; !exists {
		order = append(order, key)
	}
	entries[key] = value

	var buf strings.Builder
	for _, k := range order {
		fmt.Fprintf(&buf, "%s=%s\n", k, entries[k])
	}
	return writePrivateFile(dstPath, []byte(buf.String()))
}

func runConfigHealthPort(args []string) error {
	cfgPath := defaultConfigPath
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			i++
			cfgPath = args[i]
		}
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil
	}
	root := &config.RootConfig{}
	if err := yaml.Unmarshal(data, root); err != nil {
		return nil
	}
	if port := root.EffectiveHealthPort(); port > 0 {
		fmt.Println(port)
	}
	return nil
}
