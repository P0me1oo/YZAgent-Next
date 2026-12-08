package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/firewall"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

// firewallGuard 聚合系统防火墙控制器、失败重试、已应用配置指纹及大陆来源网段策略。
type firewallGuard struct {
	controller       firewall.Controller
	notice           atomic.Pointer[string]
	lastRetry        time.Time
	failureHash      string
	applied          bool
	appliedConfig    *model.NodeSpec
	appliedHash      string
	appliedPolicyRev string
	sourcePolicy     sourcePolicyState
}

func (s *Service) SetFirewallController(controller firewall.Controller) {
	s.firewall.controller = controller
	s.clearAppliedFirewall()
}

func (s *Service) clearAppliedFirewall() {
	s.firewall.applied = false
	s.firewall.appliedConfig = nil
	s.firewall.appliedHash = ""
	s.firewall.appliedPolicyRev = ""
}

func (s *Service) recordAppliedFirewall(node *model.NodeSpec) {
	s.firewall.applied = true
	s.firewall.appliedConfig = node
	s.firewall.appliedHash = s.runtime.lastConfigHash
	s.firewall.appliedPolicyRev = s.firewall.sourcePolicy.snapshot.Revision
}

func (s *Service) firewallAppliedForCurrent() bool {
	if !s.firewall.applied || s.runtime.lastConfig == nil {
		return false
	}
	if s.firewall.appliedPolicyRev != s.firewall.sourcePolicy.snapshot.Revision {
		return false
	}
	if s.firewall.appliedConfig == s.runtime.lastConfig {
		return true
	}
	return s.runtime.lastConfigHash != "" && s.firewall.appliedHash == s.runtime.lastConfigHash
}

func (s *Service) firewallHasBackgroundError() bool {
	return s.firewall.controller != nil && s.firewall.controller.LastError() != nil
}

func (s *Service) applyFirewall(ctx context.Context, node *model.NodeSpec, users []model.UserSpec) bool {
	return s.updateFirewall(ctx, node, users, false)
}

func (s *Service) prepareFirewall(ctx context.Context, node *model.NodeSpec, users []model.UserSpec) bool {
	return s.updateFirewall(ctx, node, users, true)
}

func (s *Service) updateFirewall(ctx context.Context, node *model.NodeSpec, users []model.UserSpec, prepare bool) bool {
	if s.firewall.controller == nil {
		if node.HasRelayFirewall() && node.ManagesFirewall() {
			message := "中转来源限制未生效：系统防火墙管理器不可用；保留原规则"
			s.firewall.notice.Store(&message)
			s.clearAppliedFirewall()
		}
		if node != nil && node.ManagesFirewall() && node.SourcePolicy.Enabled() {
			s.clearAppliedFirewall()
			s.failRuntime("来源限制无法执行", node, users, errors.New("系统防火墙管理器不可用"))
			s.firewall.failureHash = s.runtime.failedHash
			s.firewall.lastRetry = time.Now()
			return false
		}
		return true
	}
	if !node.ManagesFirewall() {
		if err := s.firewall.controller.Release(ctx, s.runtime.timeConsumer); err != nil {
			s.clearAppliedFirewall()
			s.failRuntime("撤回节点防火墙规则失败", node, users, err)
			s.firewall.failureHash = s.runtime.failedHash
			s.firewall.lastRetry = time.Now()
			return false
		}
		s.firewall.notice.Store(nil)
		s.firewall.failureHash = ""
		s.clearAppliedFirewall()
		return true
	}
	prepared := node
	if node != nil && node.SourcePolicy.Enabled() {
		var err error
		prepared, err = s.prepareSourcePolicy(ctx, node)
		if err != nil {
			s.clearAppliedFirewall()
			s.failRuntime("准备防火墙来源集合失败", node, users, err)
			s.firewall.failureHash = s.runtime.failedHash
			s.firewall.lastRetry = time.Now()
			return false
		}
	}
	apply := s.firewall.controller.Apply
	if prepare {
		apply = s.firewall.controller.Prepare
	}
	if err := apply(ctx, s.runtime.timeConsumer, prepared, s.cfg.Kernel.Type); err != nil {
		s.clearAppliedFirewall()
		if !node.SourcePolicy.Enabled() && (node.HasRelayFirewall() || node.IsRelayLanding() && node.Relay.EntryNodeID > 0) {
			message := formatRelayFirewallWarning(err)
			prev := s.firewall.notice.Swap(&message)
			if prev == nil || *prev != message {
				s.logger().Warn(message)
			}
			return true
		}
		s.failRuntime("应用防火墙规则失败", node, users, err)
		s.firewall.failureHash = s.runtime.failedHash
		s.firewall.lastRetry = time.Now()
		return false
	}
	s.firewall.notice.Store(nil)
	s.firewall.failureHash = ""
	if !prepare {
		s.recordAppliedFirewall(node)
	}
	return true
}

// 环境恢复后重试来源过滤或撤回错误，不绕过证书及其他配置错误。
func (s *Service) retrySourceFirewall(ctx context.Context) {
	if s.firewall.failureHash == "" || s.runtime.failedHash != s.firewall.failureHash || s.runtime.kernel.IsRunning() ||
		time.Since(s.firewall.lastRetry) < 30*time.Second || s.runtime.lastConfig == nil ||
		(len(s.runtime.lastUsers) == 0 && !s.runtime.lastConfig.IsRelayLanding() && s.runtime.lastConfig.Protocol != "balancer" && !independentProbe(s.runtime.lastConfig)) {
		return
	}
	s.firewall.lastRetry = time.Now()
	s.runtime.failedHash = ""
	s.startKernel(ctx, s.runtime.lastConfig, s.runtime.lastUsers)
}

func computeKernelConfigHash(node *model.NodeSpec) string {
	return node.KernelHash()
}

func formatRelayFirewallWarning(err error) string {
	reason := nlog.Sanitize(err.Error())
	prefix := "落地防火墙核对失败，保留原规则并重试："
	if strings.Contains(reason, "保留原") {
		prefix = "落地防火墙核对失败，将自动重试："
	}
	text := []rune(prefix + reason)
	if len(text) > 300 {
		text = text[:300]
	}
	return string(text)
}

// 停止监听后再清理规则。退出上下文已经取消时仍给清理操作独立的执行时间。
func (s *Service) stopKernel() {
	s.stopKernelFor(nil)
}

var ErrTrafficProtection = errors.New("machine traffic protection")

func (s *Service) stopKernelFor(cause error) {
	if s.telemetry.operations.probeCancel != nil {
		s.telemetry.operations.probeCancel()
		s.telemetry.operations.probeCancel = nil
	}
	s.telemetry.operations.probe.Store(nil)
	s.telemetry.operations.probeRunKey = ""
	s.telemetry.operations.probeConfig = ""
	s.telemetry.operations.probeRuntime = "stopped"

	if errors.Is(cause, ErrTrafficProtection) {
		s.runtime.kernel.StopNow()
	} else {
		s.runtime.kernel.Stop()
	}
	s.clearAppliedFirewall()
	if s.firewall.controller == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.firewall.controller.Release(ctx, s.runtime.timeConsumer); err != nil {
		nlog.Core().Error("节点已停止，防火墙规则清理失败，将重试", "error", err)
	}
}
