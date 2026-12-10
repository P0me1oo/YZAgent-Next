package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/cert/dnsproviders"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
)

type appliedKernelState struct {
	Config  *model.NodeSpec
	Users   []model.UserSpec
	TLSHash string
}

// kernelRuntime 聚合内核实例、证书生命周期、期望/已应用配置哈希及运行态错误状态。
type kernelRuntime struct {
	kernel            kernel.Runtime
	cert              *cert.Manager
	localCert         config.CertConfig
	configKernelCheck func(*model.NodeSpec) bool

	// 保存面板最新要求的状态；实际成功运行的状态单独记录在 applied。
	lastConfig     *model.NodeSpec
	lastUsers      []model.UserSpec
	lastConfigHash string
	lastUserHash   string
	applied        appliedKernelState

	// 同一份失败配置只尝试一次，配置变化或重新创建 Service 后才允许再启动。
	failedHash        string
	errorID           string
	err               error
	xrayCrashReported bool

	pendingCertReload bool
	certRenewed       func() bool
	timeConsumer      string
}

func (s *Service) proxyKernel() (kernel.ProxyKernel, bool) {
	pk, ok := s.runtime.kernel.(kernel.ProxyKernel)
	return pk, ok
}

// applyRemoteOverrides updates service-level settings (cert config) from the panel's NodeConfig.
func (s *Service) applyRemoteOverrides(ctx context.Context, nc *model.NodeSpec) (bool, error) {
	if nc == nil {
		return false, nil
	}
	if nc.CertConfig != nil {
		return s.applyNodeCert(ctx, nc.CertConfig)
	}
	return s.runtime.cert.Reconfigure(ctx, s.cfg.Cert)
}

// applyNodeCert converts a panel CertConfig into the local config format and reconfigures the cert manager.
func (s *Service) applyNodeCert(ctx context.Context, newCfg *config.CertConfig) (bool, error) {
	if newCfg == nil {
		return false, nil
	}
	cfgCopy := *newCfg
	cfgCopy.CertDir = s.cfg.Cert.CertDir
	if !s.cfg.IsStandalone() {
		if err := cert.RestrictPanelConfig(&cfgCopy, s.runtime.localCert); err != nil {
			return false, fmt.Errorf("runtime certificate configuration: %w", err)
		}
	}

	changed, err := s.runtime.cert.Reconfigure(ctx, cfgCopy)
	if err != nil {
		s.logger().Error("failed to apply runtime cert config", "mode", cfgCopy.CertMode, "error", err)
		return false, fmt.Errorf("runtime certificate configuration: %w", err)
	}
	s.cfg.Cert = cfgCopy
	if changed {
		msg := fmt.Sprintf("cert: material updated, has_cert=%v", s.runtime.cert.HasCert())
		if s.nodeLog != nil {
			s.nodeLog.Info(msg)
		} else {
			s.logger().Info(msg)
		}
	}
	return changed, nil
}

// applyConfigUpdate 先把配置作为待应用状态交给内核。
// 无论成功还是失败，lastConfig 都保留面板最新要求；失败时节点保持停止，
// 这样后续用户同步不会误把旧配置重新启动起来。
func (s *Service) applyConfigUpdate(ctx context.Context, config *model.NodeSpec, hash string) bool {
	if s.runtime.configKernelCheck != nil && !s.runtime.configKernelCheck(config) {
		return false
	}
	s.applySchedulingTargets(config)
	// 仅来源策略变化不重建中转监听，避免切换前置出口时中断已有连接。
	policyOnly := s.runtime.kernel.IsRunning() &&
		computeKernelConfigHash(s.runtime.lastConfig) == computeKernelConfigHash(config) &&
		s.runtime.applied.TLSHash == s.currentTLSHash() &&
		validateNodeRuntime(s.cfg, s.runtime.kernel.Protocols(), config, s.tlsCert()) == nil
	s.runtime.lastConfig = config
	s.runtime.lastConfigHash = hash
	if policyOnly {
		if err := s.applyRateVersion(ctx, config.RateVersion); err != nil {
			s.failRuntime("计费倍率切换未保存", config, s.runtime.lastUsers, err)
			return false
		}
		if config.ManagesFirewall() && !s.applyFirewall(ctx, config, s.runtime.lastUsers) {
			return false
		}
		s.runtime.applied.Config = config
		if computeUserHash(s.runtime.applied.Users) != computeUserHash(s.runtime.lastUsers) {
			return s.applyUserUpdate(ctx, s.runtime.lastUsers, s.runtime.lastUserHash)
		}
		return true
	}

	if !s.applyChanges(ctx, true, false) {
		return false
	}

	if s.nodeLog == nil {
		s.nodeLog = nlog.ForNode(config.Protocol, config.ServerPort)
	}
	s.nodeLog.Info(fmt.Sprintf("config updated, %d users", len(s.runtime.lastUsers)))
	return true
}

func (s *Service) setTimeUsage(config *model.NodeSpec) {
	timesync.Default().SetUsage(s.runtime.timeConsumer, config != nil && config.UsesSS2022())
}

// startKernel 对每次启动执行完整检查，包括由用户变化触发的故障恢复。
func (s *Service) startKernel(ctx context.Context, nc *model.NodeSpec, users []model.UserSpec) bool {
	if !s.prepareRuntime(ctx, nc, users) {
		return false
	}
	if err := s.setMeterRole(ctx, nc); err != nil {
		s.failRuntime("旧角色流量尚未完整保存", nc, users, err)
		s.runtime.failedHash = ""
		s.report.meterSwitchPending = true
		return false
	}
	prepared, err := s.prepareSourcePolicy(ctx, nc)
	if err != nil {
		s.failRuntime("准备来源拦截失败", nc, users, err)
		s.firewall.sourcePolicy.failureHash = s.runtime.failedHash
		return false
	}
	if !nc.ManagesFirewall() {
		if !s.applyFirewall(ctx, nc, users) {
			return false
		}
	} else if (nc.SourcePolicy.Enabled() || nc.HasRelayFirewall()) && !s.prepareFirewall(ctx, nc, users) {
		return false
	}
	material := s.tlsCert()
	if err := s.runtime.kernel.Start(ctx, prepared, users, material); err != nil {
		s.failRuntimeWithTLS("启动内核失败", nc, users, material, err)
		return false
	}
	if nc.ManagesFirewall() && !s.applyFirewall(ctx, nc, users) {
		return false
	}

	s.runtimeApplied(nc, users, material)

	if s.nodeLog == nil {
		s.nodeLog = nlog.ForNode(nc.Protocol, nc.ServerPort)
	}
	s.policy.speedTracker.SetLogCallback(func(msg string) {
		fullMsg := fmt.Sprintf("speedtracker: %s active_limiters=%d", msg, s.policy.speedTracker.LimitedUserCount())
		s.nodeLog.Info(fullMsg)
	})
	s.nodeLog.Info(fmt.Sprintf("started, %d users", len(users)))
	return true
}

func (s *Service) ensureRunning(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if s.runtime.kernel.IsRunning() {
		return true
	}
	if s.runtime.lastConfig == nil || !s.applyChanges(ctx, true, false) {
		return false
	}
	return s.runtime.kernel.IsRunning()
}

// applyUserUpdate replaces the full user set and hot-swaps the kernel.
func (s *Service) applyUserUpdate(ctx context.Context, users []model.UserSpec, newHash string) bool {
	if s.runtime.lastConfig == nil {
		s.prepareUserState(users)
		s.requestWSResync(ctx, "users_before_config")
		return true
	}
	if s.runtime.lastConfig.IsRelayLanding() || s.runtime.lastConfig.Protocol == "balancer" {
		return s.syncLandingUserState(ctx)
	}
	wasRunning := s.runtime.kernel.IsRunning()
	s.prepareUserState(users)
	if !s.ensureRunning(ctx) {
		return s.runtime.err == nil
	}
	if !wasRunning {
		if newHash != "" {
			s.runtime.lastUserHash = newHash
		}
		return true
	}

	pk, ok := s.proxyKernel()
	if !ok {
		return true
	}
	added, removed, err := pk.UpdateUsers(users)
	if err != nil {
		s.failRuntime("更新用户失败", s.runtime.lastConfig, users, err)
		return false
	}
	s.runtime.applied.Users = s.runtime.lastUsers
	if newHash != "" {
		s.runtime.lastUserHash = newHash
	}
	if s.nodeLog != nil && (added > 0 || removed > 0) {
		s.nodeLog.Info(fmt.Sprintf("users updated: +%d -%d", added, removed))
	}
	return true
}

func (s *Service) syncLandingUserState(ctx context.Context) bool {
	s.prepareUserState(nil)
	if !s.ensureRunning(ctx) {
		return false
	}
	s.runtime.applied.Users = s.runtime.lastUsers
	return true
}

func (s *Service) applyChanges(ctx context.Context, configChanged, _ bool) bool {
	if ctx.Err() != nil {
		return false
	}
	if !configChanged || s.runtime.lastConfig == nil {
		return true
	}

	isLanding := s.runtime.lastConfig.IsRelayLanding() || s.runtime.lastConfig.Protocol == "balancer"
	if isLanding {
		s.prepareUserState(nil)
	}

	roleChanged := s.report.meterRole != "" && s.report.meterRole != meterRole(s.runtime.lastConfig)
	if (!s.runtime.kernel.IsRunning() || roleChanged) && (len(s.runtime.lastUsers) > 0 || isLanding || independentProbe(s.runtime.lastConfig)) {
		return s.startKernel(ctx, s.runtime.lastConfig, s.runtime.lastUsers)
	}
	if !s.prepareRuntime(ctx, s.runtime.lastConfig, s.runtime.lastUsers) {
		return false
	}
	if !roleChanged {
		if err := s.applyRateVersion(ctx, s.runtime.lastConfig.RateVersion); err != nil {
			s.failRuntime("计费倍率切换未保存", s.runtime.lastConfig, s.runtime.lastUsers, err)
			return false
		}
	}
	if len(s.runtime.lastUsers) == 0 && !isLanding && !independentProbe(s.runtime.lastConfig) {
		s.stopKernel()
		s.runtimeApplied(nil, nil, s.tlsCert())
		s.report.meterSwitchPending = false
		return true
	}

	// 来源规则变更先停旧监听，避免重载过程中出现没有保护的监听窗口。
	if s.runtime.kernel.IsRunning() && ((s.runtime.lastConfig.ManagesFirewall() && s.runtime.lastConfig.SourcePolicy.Enabled()) ||
		(s.runtime.applied.Config != nil && s.runtime.applied.Config.ManagesFirewall() && s.runtime.applied.Config.SourcePolicy.Enabled()) ||
		(s.runtime.applied.Config != nil && s.runtime.applied.Config.ManagesFirewall() != s.runtime.lastConfig.ManagesFirewall())) {
		s.stopKernel()
		return s.startKernel(ctx, s.runtime.lastConfig, s.runtime.lastUsers)
	}
	prepared, err := s.prepareSourcePolicy(ctx, s.runtime.lastConfig)
	if err != nil {
		s.failRuntime("准备来源拦截失败", s.runtime.lastConfig, s.runtime.lastUsers, err)
		s.firewall.sourcePolicy.failureHash = s.runtime.failedHash
		return false
	}
	material := s.tlsCert()
	if err := s.runtime.kernel.Reload(ctx, prepared, s.runtime.lastUsers, material); err != nil {
		s.failRuntimeWithTLS("重载内核失败", s.runtime.lastConfig, s.runtime.lastUsers, material, err)
		return false
	}
	if s.runtime.lastConfig.ManagesFirewall() && !s.applyFirewall(ctx, s.runtime.lastConfig, s.runtime.lastUsers) {
		return false
	}
	s.runtimeApplied(s.runtime.lastConfig, s.runtime.lastUsers, material)
	if s.nodeLog != nil {
		s.nodeLog.Info(fmt.Sprintf("config updated, %d users", len(s.runtime.lastUsers)))
	}
	return true
}

func computeConfigHash(cfg *model.NodeSpec) string {
	return cfg.ConfigHash()
}

func computeUserHash(users []model.UserSpec) string {
	return model.HashUsers(users)
}

func validateNodeRuntime(cfg *config.Config, kcfgSupported []string, spec *model.NodeSpec, tls kernel.TLSCert) error {
	if spec == nil {
		return fmt.Errorf("node spec is nil")
	}
	if !containsString(kcfgSupported, spec.Protocol) {
		return fmt.Errorf("protocol %q is not supported by kernel %q", spec.Protocol, cfgKernelType(cfg))
	}
	var kcfg config.KernelConfig
	if cfg != nil {
		kcfg = cfg.Kernel
	}
	if _, err := config.ResolveKernelLogLevel(kcfg.LogLevel, spec.KernelLogLevel); err != nil {
		return err
	}
	if err := model.ValidateNodeSpec(spec, kcfg); err != nil {
		return err
	}
	if err := validateTLSRequirements(spec, tls, cfgKernelType(cfg)); err != nil {
		return err
	}
	if err := validateRuntimeCertConfig(spec); err != nil {
		return err
	}
	return nil
}

func validateTLSRequirements(spec *model.NodeSpec, tls kernel.TLSCert, kernelType string) error {
	needsCert := false
	switch spec.Protocol {
	case "hysteria", "hysteria2", "tuic", "anytls":
		needsCert = true
	case "trojan":
		if spec.TLS != 2 {
			needsCert = true
		}
	}
	if needsCert && !hasUsableTLSConfig(spec, tls) {
		return fmt.Errorf("protocol %q requires TLS certificate files", spec.Protocol)
	}
	if spec.TLS == 2 {
		if err := validateRealityRequirements(spec, kernelType); err != nil {
			return err
		}
	}
	return nil
}

func hasUsableTLSConfig(spec *model.NodeSpec, tls kernel.TLSCert) bool {
	if tls.HasCert() {
		return true
	}
	if spec == nil || spec.CertConfig == nil {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(spec.CertConfig.CertMode))
	switch mode {
	case "self":
		return true
	case "content":
		return strings.TrimSpace(spec.CertConfig.CertContent) != "" && strings.TrimSpace(spec.CertConfig.KeyContent) != ""
	case "file":
		return strings.TrimSpace(spec.CertConfig.CertFile) != "" && strings.TrimSpace(spec.CertConfig.KeyFile) != ""
	case "http":
		return strings.TrimSpace(spec.CertConfig.Domain) != ""
	case "dns":
		return strings.TrimSpace(spec.CertConfig.Domain) != "" && strings.TrimSpace(spec.CertConfig.DNSProvider) != ""
	default:
		return false
	}
}

func validateRuntimeCertConfig(spec *model.NodeSpec) error {
	if spec == nil || spec.CertConfig == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(spec.CertConfig.CertMode))
	if mode != "dns" {
		return nil
	}
	provider := strings.TrimSpace(spec.CertConfig.DNSProvider)
	if provider == "" {
		return fmt.Errorf("dns cert mode requires cert_config.dns_provider")
	}
	if _, ok := dnsproviders.Get(provider); !ok {
		return fmt.Errorf("unsupported cert_config.dns_provider %q (supported: %s)", provider, strings.Join(dnsproviders.CanonicalNames(), ", "))
	}
	return nil
}

func validateRealityRequirements(spec *model.NodeSpec, _ string) error {
	if spec.TLSSettings == nil {
		return fmt.Errorf("reality tls requires tls_settings")
	}
	privateKey := strings.TrimSpace(stringValue(spec.TLSSettings["private_key"]))
	serverName := strings.TrimSpace(stringValue(spec.TLSSettings["server_name"]))
	dest := strings.TrimSpace(stringValue(spec.TLSSettings["dest"]))
	if privateKey == "" {
		return fmt.Errorf("reality tls requires tls_settings.private_key")
	}
	if serverName == "" && dest == "" {
		return fmt.Errorf("reality tls requires tls_settings.server_name or tls_settings.dest")
	}
	return nil
}

func cfgKernelType(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(cfg.Kernel.Type))
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func stringValue(v any) string {
	switch value := v.(type) {
	case string:
		return value
	default:
		return ""
	}
}
