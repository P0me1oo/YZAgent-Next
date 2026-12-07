package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func (c *TimeSyncConfig) inheritFrom(parent TimeSyncConfig) {
	if c.Enabled == nil && parent.Enabled != nil {
		enabled := *parent.Enabled
		c.Enabled = &enabled
	}
	if len(c.Servers) == 0 {
		c.Servers = append([]string(nil), parent.Servers...)
	}
	if c.Interval == 0 {
		c.Interval = parent.Interval
	}
	if c.Timeout == 0 {
		c.Timeout = parent.Timeout
	}
	if c.WarnOffset == 0 {
		c.WarnOffset = parent.WarnOffset
	}
	if c.ErrorOffset == 0 {
		c.ErrorOffset = parent.ErrorOffset
	}
	if c.CriticalOffset == 0 {
		c.CriticalOffset = parent.CriticalOffset
	}
}

func (c *TimeSyncConfig) setDefaults() {
	if c.Enabled == nil {
		enabled := true
		c.Enabled = &enabled
	}
	if len(c.Servers) == 0 {
		c.Servers = append([]string(nil), DefaultTimeSyncServers...)
	}
	if c.Interval == 0 {
		c.Interval = DefaultTimeSyncInterval
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultTimeSyncTimeout
	}
	if c.WarnOffset == 0 {
		c.WarnOffset = DefaultTimeSyncWarnOffset
	}
	if c.ErrorOffset == 0 {
		c.ErrorOffset = DefaultTimeSyncErrorOffset
	}
	if c.CriticalOffset == 0 {
		c.CriticalOffset = DefaultTimeSyncCriticalOffset
	}
}

func ResolveTimeSync(instance, parent TimeSyncConfig) TimeSyncConfig {
	instance.inheritFrom(parent)
	instance.setDefaults()
	return instance
}

func ValidateTimeSync(cfg TimeSyncConfig) error {
	if len(cfg.Servers) == 0 {
		return fmt.Errorf("time_sync.servers must not be empty")
	}
	for i, server := range cfg.Servers {
		if strings.TrimSpace(server) == "" {
			return fmt.Errorf("time_sync.servers[%d] must not be empty", i)
		}
	}
	if cfg.Interval <= 0 || cfg.Interval > 86400 {
		return fmt.Errorf("time_sync.interval must be between 1 and 86400 seconds")
	}
	if cfg.Timeout <= 0 || cfg.Timeout > 300 {
		return fmt.Errorf("time_sync.timeout must be between 1 and 300 seconds")
	}
	if cfg.WarnOffset <= 0 ||
		cfg.ErrorOffset <= cfg.WarnOffset ||
		cfg.CriticalOffset <= cfg.ErrorOffset || cfg.CriticalOffset > 86400 {
		return fmt.Errorf("time_sync offsets must satisfy 0 < warn_offset < error_offset < critical_offset <= 86400")
	}
	return nil
}

func ValidateRealityMinClientVer(v string) error {
	return model.ValidateRealityMinClientVer(v)
}

func envFirst(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func (c *Config) applyEnvOverrides() {
	if v := envFirst("apiHost", "API_HOST"); v != "" {
		c.Panel.URL = v
	}
	if v := envFirst("kernel", "KERNEL_TYPE"); v != "" {
		c.Kernel.Type = v
	}
	if v := envFirst("certFile", "CERT_FILE"); v != "" {
		c.Cert.CertFile = v
	}
	if v := envFirst("keyFile", "KEY_FILE"); v != "" {
		c.Cert.KeyFile = v
	}
	if v := envFirst("logLevel", "LOG_LEVEL"); v != "" {
		c.Log.Level = v
	}
	if v := envFirst("MACHINE_ID"); v != "" {
		if id, err := strconv.Atoi(v); err == nil {
			if c.Machine == nil {
				c.Machine = &MachineConfig{}
			}
			c.Machine.MachineID = id
		}
	}
	if v := envFirst("MACHINE_TOKEN"); v != "" {
		if c.Machine == nil {
			c.Machine = &MachineConfig{}
		}
		c.Machine.Token = v
	}
}

func (c *Config) resolveEnvRefs() {
	if c.Panel.Token == "" && c.Panel.TokenEnv != "" {
		c.Panel.Token = os.Getenv(c.Panel.TokenEnv)
	}
	if c.Machine != nil && c.Machine.Token == "" && c.Machine.TokenEnv != "" {
		c.Machine.Token = os.Getenv(c.Machine.TokenEnv)
	}
}

func (rc *RootConfig) applyEnvOverrides() {
	if len(rc.Instances) == 0 {
		rc.Config.applyEnvOverrides()
		return
	}
	for i := range rc.Instances {
		rc.Instances[i].applyEnvOverrides()
	}
}

func (rc *RootConfig) resolveEnvRefs() {
	if len(rc.Instances) == 0 {
		rc.Config.resolveEnvRefs()
		return
	}
	for i := range rc.Instances {
		rc.Instances[i].resolveEnvRefs()
	}
}

func (c *Config) inheritFrom(parent *Config) {
	if c.Panel.URL == "" {
		c.Panel.URL = parent.Panel.URL
	}
	if c.Panel.HTTPConfirmedURL == "" {
		c.Panel.HTTPConfirmedURL = parent.Panel.HTTPConfirmedURL
	}
	if c.Log.Level == "" {
		c.Log.Level = parent.Log.Level
	}
	if c.Log.Output == "" {
		c.Log.Output = parent.Log.Output
	}
	if c.Node.PushInterval == 0 {
		c.Node.PushInterval = parent.Node.PushInterval
	}
	if c.Node.PullInterval == 0 {
		c.Node.PullInterval = parent.Node.PullInterval
	}
	if c.Node.TrackInterval == 0 {
		c.Node.TrackInterval = parent.Node.TrackInterval
	}
	if c.WS.HandshakeTimeout == 0 {
		c.WS.HandshakeTimeout = parent.WS.HandshakeTimeout
	}
	if c.WS.BackoffInitial == 0 {
		c.WS.BackoffInitial = parent.WS.BackoffInitial
	}
	if c.WS.BackoffMax == 0 {
		c.WS.BackoffMax = parent.WS.BackoffMax
	}
	if c.WS.DiscoveryInterval == 0 {
		c.WS.DiscoveryInterval = parent.WS.DiscoveryInterval
	}
	if c.Runtime.GoGCPercent == 0 {
		c.Runtime.GoGCPercent = parent.Runtime.GoGCPercent
	}
	if c.Runtime.GoMemLimit == "" {
		c.Runtime.GoMemLimit = parent.Runtime.GoMemLimit
	}
	c.TimeSync.inheritFrom(parent.TimeSync)
	c.Firewall.inheritFrom(parent.Firewall)
	c.Forwarding.inheritFrom(parent.Forwarding)
	if c.Kernel.Type == "" {
		c.Kernel.Type = parent.Kernel.Type
	}
	if c.Kernel.LogLevel == "" {
		c.Kernel.LogLevel = parent.Kernel.LogLevel
	}
	if c.Kernel.GeoDataDir == "" {
		c.Kernel.GeoDataDir = parent.Kernel.GeoDataDir
	}
	if c.Kernel.CustomConfig == "" {
		c.Kernel.CustomConfig = parent.Kernel.CustomConfig
	}
	if c.Kernel.RealityMinClientVer == "" {
		c.Kernel.RealityMinClientVer = parent.Kernel.RealityMinClientVer
	}
	if len(c.Kernel.CustomOutbound) == 0 {
		c.Kernel.CustomOutbound = parent.Kernel.CustomOutbound
	}
	if len(c.Kernel.CustomRoute) == 0 {
		c.Kernel.CustomRoute = parent.Kernel.CustomRoute
	}
	if c.Cert.CertMode == "" {
		c.Cert.CertMode = parent.Cert.CertMode
	}
	if c.Cert.Domain == "" {
		c.Cert.Domain = parent.Cert.Domain
	}
	if c.Cert.Email == "" {
		c.Cert.Email = parent.Cert.Email
	}
	if c.Cert.CertFile == "" {
		c.Cert.CertFile = parent.Cert.CertFile
	}
	if c.Cert.KeyFile == "" {
		c.Cert.KeyFile = parent.Cert.KeyFile
	}
	if c.Cert.DNSProvider == "" {
		c.Cert.DNSProvider = parent.Cert.DNSProvider
	}
	if len(c.Cert.DNSEnv) == 0 {
		c.Cert.DNSEnv = parent.Cert.DNSEnv
	}
	if c.Cert.HTTPPort == 0 {
		c.Cert.HTTPPort = parent.Cert.HTTPPort
	}
	if c.Cert.CertContent == "" {
		c.Cert.CertContent = parent.Cert.CertContent
	}
	if c.Cert.KeyContent == "" {
		c.Cert.KeyContent = parent.Cert.KeyContent
	}
}

func (c *Config) setDefaultsFrom(baseDir string) {
	c.Firewall.setDefaults(baseDir)
	if c.Kernel.Type == "" {
		c.Kernel.Type = "xray"
	}
	if c.Kernel.ConfigDir == "" {
		c.Kernel.ConfigDir = baseDir
	}
	if c.Kernel.GeoDataDir == "" {
		c.Kernel.GeoDataDir = c.Kernel.ConfigDir
	}
	if c.Kernel.LogLevel == "" {
		c.Kernel.LogLevel = "warn"
	}
	if strings.TrimSpace(c.Kernel.RealityMinClientVer) == "" {
		c.Kernel.RealityMinClientVer = DefaultRealityMinClientVer
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Output == "" {
		c.Log.Output = "stdout"
	}
	if c.Cert.CertDir == "" {
		c.Cert.CertDir = filepath.Join(c.Kernel.ConfigDir, "certs")
	}
	if c.Cert.HTTPPort == 0 {
		c.Cert.HTTPPort = 80
	}
	if c.WS.HandshakeTimeout == 0 {
		c.WS.HandshakeTimeout = 15
	}
	if c.WS.BackoffInitial == 0 {
		c.WS.BackoffInitial = 1
	}
	if c.WS.BackoffMax == 0 {
		c.WS.BackoffMax = 60
	}
	if c.WS.DiscoveryInterval == 0 {
		c.WS.DiscoveryInterval = 10
	}
	if c.Node.TrackInterval == 0 {
		c.Node.TrackInterval = 10
	}
	c.TimeSync.setDefaults()
}

func (rc *RootConfig) setDefaultsFrom(baseDir string) {
	rc.Config.Firewall.setDefaults(baseDir)
	for i := range rc.Instances {
		rc.Instances[i].Firewall.setDefaults(baseDir)
	}
	if len(rc.Instances) == 0 {
		rc.Config.setDefaultsFrom(baseDir)
		return
	}
	for i := range rc.Instances {
		instBase := baseDir
		if len(rc.Instances) > 1 && rc.Instances[i].Kernel.ConfigDir == "" {
			instBase = filepath.Join(baseDir, rc.Instances[i].InstanceID)
		}
		if len(rc.Instances) > 1 && rc.Instances[i].Kernel.GeoDataDir == "" {
			rc.Instances[i].Kernel.GeoDataDir = baseDir
		}
		rc.Instances[i].setDefaultsFrom(instBase)
	}
}

func (rc *RootConfig) assignInstanceIDs() error {
	for i := range rc.Instances {
		if rc.Instances[i].InstanceID != "" {
			continue
		}
		id, err := rc.Instances[i].AutoInstanceID()
		if err != nil {
			return fmt.Errorf("instances[%d]: %w", i, err)
		}
		rc.Instances[i].InstanceID = id
	}
	return nil
}

func (rc *RootConfig) validateRoot() error {
	if len(rc.Instances) == 0 {
		if rc.Config.PrivacyError != nil {
			return nil
		}
		return rc.Config.validate()
	}
	seen := map[string]struct{}{}
	for i := range rc.Instances {
		id := rc.Instances[i].InstanceID
		if rc.Instances[i].PrivacyError != nil {
			continue
		}
		if err := rc.Instances[i].validate(); err != nil {
			return fmt.Errorf("instances[%d]: %w", i, err)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("instances[%d]: duplicate instance id %q", i, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func (c *Config) validate() error {
	if err := ValidateForwarding(c.Forwarding); err != nil {
		return err
	}
	if err := ValidateFirewall(c.Firewall); err != nil {
		return err
	}
	if c.IsStandalone() {
		if err := c.validateStandalone(); err != nil {
			return err
		}
	} else if c.IsMachineMode() {
		if c.Panel.URL == "" {
			return fmt.Errorf("panel.url is required")
		}
		if c.Machine.Token == "" {
			return fmt.Errorf("machine.token is required")
		}
	} else {
		return fmt.Errorf("YZboard-Next 需要配置机器编号和机器令牌")
	}
	switch c.Kernel.Type {
	case "singbox", "xray":
	default:
		return fmt.Errorf("kernel.type must be 'singbox' or 'xray', got '%s'", c.Kernel.Type)
	}
	if _, err := ResolveKernelLogLevel(c.Kernel.LogLevel, ""); err != nil {
		return err
	}
	if v := strings.TrimSpace(c.Kernel.RealityMinClientVer); v != "" {
		if err := ValidateRealityMinClientVer(v); err != nil {
			return fmt.Errorf("kernel.reality_min_client_ver: %w", err)
		}
	}
	if err := ValidateIntervals(c.Node, c.WS); err != nil {
		return err
	}
	if err := ValidateTimeSync(c.TimeSync); err != nil {
		return err
	}
	return nil
}

func (rc *RootConfig) NormalizeInstances() ([]*Config, error) {
	if rc.IsBindingIdle() {
		return nil, nil
	}
	if len(rc.Instances) == 0 {
		if rc.Config.InstanceID == "" {
			id, err := rc.Config.AutoInstanceID()
			if err != nil {
				return nil, err
			}
			rc.Config.InstanceID = id
		}
		return []*Config{&rc.Config}, nil
	}
	out := make([]*Config, 0, len(rc.Instances))
	for i := range rc.Instances {
		cfg := rc.Instances[i]
		if cfg.InstanceID == "" {
			id, err := cfg.AutoInstanceID()
			if err != nil {
				return nil, err
			}
			cfg.InstanceID = id
		}
		out = append(out, &cfg)
	}
	return out, nil
}

func ValidateStartupLayout(instances []*Config) error {
	healthPorts := make(map[int]string)
	configDirs := make(map[string]string)
	bindings := make(map[string]string)
	instanceIDs := make(map[string]bool)
	certDirs := make(map[string]string)
	var processTimeSync *TimeSyncConfig
	var processTimeSyncOwner string
	var processFirewall *FirewallConfig
	for _, instance := range instances {
		if instance == nil {
			continue
		}
		owner := instance.InstanceID
		if owner != "" && instanceIDs[owner] {
			return fmt.Errorf("duplicate instance identity %q", owner)
		}
		instanceIDs[owner] = true
		if processFirewall == nil {
			cfg := instance.Firewall
			processFirewall = &cfg
		} else if !instance.Firewall.Equal(*processFirewall) {
			return fmt.Errorf("同一进程的实例必须使用相同的 firewall 配置")
		}
		if processTimeSync == nil {
			cfg := instance.TimeSync
			processTimeSync = &cfg
			processTimeSyncOwner = owner
		} else if !instance.TimeSync.Equal(*processTimeSync) {
			return fmt.Errorf("time_sync differs between %s and %s; all instances share one process clock", processTimeSyncOwner, owner)
		}
		if instance.HealthPort > 0 {
			if other, ok := healthPorts[instance.HealthPort]; ok {
				return fmt.Errorf("health_port %d is used by both %s and %s", instance.HealthPort, other, owner)
			}
			healthPorts[instance.HealthPort] = owner
		}
		if dir := strings.TrimSpace(instance.Kernel.ConfigDir); dir != "" {
			if other, ok := configDirs[dir]; ok && other != owner {
				return fmt.Errorf("kernel config_dir %q is shared by %s and %s", dir, other, owner)
			}
			configDirs[dir] = owner
		}
		if path := strings.TrimSpace(instance.Kernel.CustomConfig); path != "" {
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("kernel.custom_config %q for %s: %w", path, owner, err)
			}
		}
		if instance.IsMachineMode() {
			normalized, _, err := normalizeBaseURL(instance.Panel.URL)
			if err != nil {
				normalized = strings.TrimSpace(instance.Panel.URL)
			}
			bindingKey := fmt.Sprintf("%s/machine/%d", normalized, instance.Machine.MachineID)
			if other, ok := bindings[bindingKey]; ok {
				return fmt.Errorf("machine binding %s is declared by both %s and %s", bindingKey, other, owner)
			}
			bindings[bindingKey] = owner
			continue
		}
		bindingKey := "standalone/" + owner
		if !instance.IsStandalone() {
			bindingKey = fmt.Sprintf("%s/%d", strings.TrimSpace(instance.Panel.URL), instance.Panel.NodeID)
		}
		if dir := strings.TrimSpace(instance.Cert.CertDir); dir != "" {
			dir = filepath.Clean(dir)
			if other, ok := certDirs[dir]; ok {
				return fmt.Errorf("cert_dir %q is shared by %s and %s", dir, other, owner)
			}
			certDirs[dir] = owner
		}
		if other, ok := bindings[bindingKey]; ok {
			return fmt.Errorf("node binding %s is declared by both %s and %s", bindingKey, other, owner)
		}
		bindings[bindingKey] = owner
	}
	return nil
}
