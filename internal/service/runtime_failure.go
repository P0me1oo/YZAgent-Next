package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
)

// 只保存配置指纹，避免重复轮询或重复事件触发同一份失败配置的启动。
func runtimeAttemptHash(nc *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) string {
	return fmt.Sprintf("%s:%s:%x:%x", computeKernelConfigHash(nc), computeUserHash(users),
		sha256.Sum256(tls.CertPEM), sha256.Sum256(tls.KeyPEM))
}

func (s *Service) runtimeAttemptBlocked(nc *model.NodeSpec, users []model.UserSpec) bool {
	return s.failedRuntimeHash != "" && s.failedRuntimeHash == runtimeAttemptHash(nc, users, s.tlsCert())
}

func (s *Service) tlsCert() kernel.TLSCert {
	if s.cert == nil {
		return kernel.TLSCert{}
	}
	return s.cert.TLSCert()
}

// 失败只终止当前节点的运行，保留控制通道接收修正配置，不再启动旧配置。
func (s *Service) failRuntime(operation string, nc *model.NodeSpec, users []model.UserSpec, err error) {
	s.failRuntimeWithTLS(operation, nc, users, s.tlsCert(), err)
}

func (s *Service) failRuntimeWithTLS(operation string, nc *model.NodeSpec, users []model.UserSpec, material kernel.TLSCert, err error) {
	s.reportXrayCrash(operation, err)
	s.failedRuntimeHash = runtimeAttemptHash(nc, users, material)
	s.runtimeErrorID = fmt.Sprintf("%d", time.Now().UnixNano())
	s.runtimeError = fmt.Errorf("%s: %w", operation, err)
	logger := s.nodeLog
	if logger == nil {
		logger = nlog.Core()
	}
	logger.Error(operation+"，内核已停止", "kernel", s.kernel.Name(), "error", err)
	s.stopKernel()
	timesync.Default().SetUsage(s.timeConsumer, false)
	s.appliedState.Config = nil
	s.appliedState.Users = nil
	s.notifyStatus(RuntimeFailed)
}

// prepareRuntime 统一处理首次启动、重载和用户变化后的恢复。
// 失败状态只在成功应用后清除，避免用户更新绕过仍有错误的配置或证书。
func (s *Service) prepareRuntime(ctx context.Context, nc *model.NodeSpec, users []model.UserSpec) bool {
	if s.runtimeAttemptBlocked(nc, users) {
		return false
	}
	if nc != nil && nc.CertConfig == nil {
		effective := s.cfg.Cert
		if nc.Domain != "" {
			effective.Domain = nc.Domain
		}
		if _, err := s.cert.Reconfigure(ctx, effective); err != nil {
			s.failRuntime("应用本地证书失败", nc, users, err)
			return false
		}
		s.cfg.Cert = effective
	}
	if err := validateNodeRuntime(s.cfg, s.kernel.Protocols(), nc, s.tlsCert()); err != nil {
		s.failRuntime("配置校验失败", nc, users, err)
		return false
	}
	if _, err := s.applyRemoteOverrides(ctx, nc); err != nil {
		s.failRuntime("应用远程配置失败", nc, users, err)
		return false
	}
	if err := validateTLSRequirements(nc, s.tlsCert(), cfgKernelType(s.cfg)); err != nil {
		s.failRuntime("应用证书后配置校验失败", nc, users, err)
		return false
	}
	s.setTimeUsage(nc)
	return true
}

func (s *Service) runtimeApplied(nc *model.NodeSpec, users []model.UserSpec, material kernel.TLSCert) {
	s.xrayCrashReported = false
	s.failedRuntimeHash = ""
	s.runtimeError = nil
	s.runtimeErrorID = ""
	s.appliedState.Config = nc
	s.appliedState.Users = users
	// 续期可能在核心启动期间发布下一份材料；这里只确认真正传给核心的版本。
	s.appliedState.TLSHash = tlsMaterialHash(material)
	s.notifyStatus(RuntimeRunning)
}

func (s *Service) currentTLSHash() string {
	return tlsMaterialHash(s.tlsCert())
}

func tlsMaterialHash(material kernel.TLSCert) string {
	return fmt.Sprintf("%x/%x", sha256.Sum256(material.CertPEM), sha256.Sum256(material.KeyPEM))
}

// 本地证书变化与控制快照在同一循环串行应用，网络断开或独立运行仍可换证。
func (s *Service) applyCertificateRenewal(ctx context.Context) {
	takeRenewal := s.certRenewed
	if takeRenewal == nil {
		takeRenewal = s.cert.CertRenewed
	}
	if takeRenewal() {
		s.pendingCertReload = true
	}
	if !s.pendingCertReload || s.lastConfig == nil || ctx.Err() != nil {
		return
	}
	s.pendingCertReload = false
	if s.currentTLSHash() == s.appliedState.TLSHash {
		return
	}
	s.logger().Info("certificate renewed, applying local certificate")
	s.applyChanges(ctx, true, false)
}
