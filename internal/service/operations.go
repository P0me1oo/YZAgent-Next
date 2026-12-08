package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/cert"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

type operationsState struct {
	run               string
	sequence          uint64
	loaded            bool
	requestLoadFailed bool
	snapshot          atomic.Pointer[operationsSnapshot]
	probe             atomic.Pointer[healthcheck.Result]
	probing           atomic.Bool
	renewBusy         atomic.Bool
	renewDone         atomic.Pointer[renewResult]
	renewID           string
	lastProbe         time.Time
	probeRequest      string
	probeAddresses    *healthcheck.Prober
	probeAddressKey   string
	probeCancel       context.CancelFunc
	probeRuntime      string
	probeRunKey       string
	probeConfig       string
	probeNext         int
	healthReportBusy  atomic.Bool
	healthReported    atomic.Pointer[string]
	lastHealthReport  time.Time
}

type renewResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type operationsSnapshot struct {
	Run             string                    `json:"run"`
	Sequence        uint64                    `json:"sequence"`
	ErrorID         string                    `json:"error_id,omitempty"`
	SampledAt       int64                     `json:"sampled_at"`
	Version         int                       `json:"version"`
	Runtime         string                    `json:"runtime"`
	Error           string                    `json:"error,omitempty"`
	ConfigHash      string                    `json:"config_hash"`
	Control         panel.StateVersion        `json:"control"`
	Health          *healthcheck.Result       `json:"health,omitempty"`
	Certificate     *cert.Status              `json:"certificate,omitempty"`
	Renewal         *renewResult              `json:"renewal,omitempty"`
	PendingBytes    int64                     `json:"pending_bytes"`
	AutoSpeed       map[int]autospeed.Penalty `json:"auto_speed"`
	AutoSpeedError  string                    `json:"auto_speed_error,omitempty"`
	PolicyWarning   string                    `json:"policy_warning,omitempty"`
	FirewallWarning string                    `json:"firewall_warning,omitempty"`
	RelayFirewall   string                    `json:"relay_firewall,omitempty"`
}

func (o *operationsSnapshot) OperationsDigest() panel.OperationsDigest {
	if o == nil {
		return panel.OperationsDigest{}
	}
	d := panel.OperationsDigest{
		Valid:           true,
		Run:             o.Run,
		Runtime:         o.Runtime,
		Error:           o.Error,
		Control:         o.Control,
		PolicyWarning:   o.PolicyWarning,
		FirewallWarning: o.FirewallWarning,
		RelayFirewall:   o.RelayFirewall,
	}
	if o.Renewal != nil {
		d.RenewalID = o.Renewal.ID
		d.RenewalStatus = o.Renewal.Status
	}
	return d
}

func (s *Service) updateOperations(ctx context.Context) {
	if s.runtime.lastConfig == nil {
		return
	}
	ops := &s.telemetry.operations
	if ops.run == "" {
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			s.telemetry.failures.Report(s.logger(), "运行检查标识生成失败", err)
			return
		}
		ops.run = fmt.Sprintf("%x", token)
	}
	cfg := s.runtime.lastConfig
	if !ops.loaded {
		ops.loaded = true
		if path := s.renewalPath(); path != "" {
			data, err := privacy.ReadFile(path)
			if err == nil {
				var previous renewResult
				if err := json.Unmarshal(data, &previous); err == nil {
					if previous.Status == "running" {
						previous.Status = "failed"
						previous.Error = "上次续期被中断，请重新提交"
					}
					ops.renewID = previous.ID
					ops.renewDone.Store(&previous)
				} else {
					s.telemetry.failures.Report(s.logger(), "证书续期记录解析失败，保留原文件", err)
					ops.requestLoadFailed = true
				}
			} else if !os.IsNotExist(err) {
				s.telemetry.failures.Report(s.logger(), "证书续期记录读取失败，保留原文件", err)
				ops.requestLoadFailed = true
			}
		}
	}
	if request := cfg.CertificateRenew; request != "" && request != ops.renewID && !ops.requestLoadFailed && ops.renewBusy.CompareAndSwap(false, true) {
		ops.renewID = request
		initial := &renewResult{ID: request, Status: "running"}
		if err := s.saveRenewal(initial); err != nil {
			s.telemetry.failures.Report(s.logger(), "证书续期请求保存失败", err)
			initial.Status = "failed"
			initial.Error = "无法保存续期请求，未执行续期"
			ops.renewDone.Store(initial)
			ops.renewBusy.Store(false)
			return
		}
		ops.renewDone.Store(initial)
		go func() {
			defer ops.renewBusy.Store(false)
			job, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			result := &renewResult{ID: request, Status: "succeeded"}
			if err := s.runtime.cert.Renew(job); err != nil {
				s.telemetry.failures.Report(s.logger(), "证书续期失败", err)
				result.Status = "failed"
				result.Error = "证书续期失败，请检查验证设置与节点日志"
			}
			s.telemetry.failures.Report(s.logger(), "证书续期结果保存失败", s.saveRenewal(result))
			ops.renewDone.Store(result)
		}()
	}
	c := cfg.HealthCheck
	s.updateHealth(ctx)

	ops.sequence++
	snapshot := &operationsSnapshot{
		Run:            ops.run,
		Sequence:       ops.sequence,
		ErrorID:        s.runtime.errorID,
		Version:        1,
		SampledAt:      time.Now().UnixMilli(),
		Runtime:        "running",
		ConfigHash:     computeKernelConfigHash(cfg),
		Control:        s.sync.controlVersion.Current(),
		Health:         ops.probe.Load(),
		AutoSpeed:      s.policy.autoSpeed.manager.Snapshot(time.Now()),
		AutoSpeedError: s.policy.autoSpeed.error,
		Renewal:        ops.renewDone.Load(),
	}
	if cfg.SourcePolicy.NeedsCN() && s.firewall.sourcePolicy.lastError != "" {
		snapshot.PolicyWarning = "大陆来源库更新失败，继续使用已验证缓存"
	}
	if warning := s.firewall.notice.Load(); warning != nil {
		snapshot.FirewallWarning = *warning
	}
	if cfg.HasRelayFirewall() {
		snapshot.RelayFirewall = "pending"
		switch {
		case !cfg.ManagesFirewall() || !s.cfg.Firewall.IsEnabled():
			snapshot.RelayFirewall = "disabled"
		case s.runtime.kernel.IsRunning() && snapshot.FirewallWarning == "" && s.firewall.controller != nil &&
			cfg.Relay.Firewall.Status == "ready" && cfg.Relay.Firewall.ValidUntil > time.Now().Unix():
			snapshot.RelayFirewall = "applied"
		}
	}
	if c == nil || !c.Enabled || snapshot.Health != nil && (snapshot.Health.ConfigHash != snapshot.ConfigHash || snapshot.Health.Generation != c.Generation || snapshot.Health.Target != c.URL || !snapshot.Health.MatchesRequest(c.Request) || snapshot.Health.Run != ops.run) {
		snapshot.Health = nil
	}
	if c == nil || !c.Enabled || !s.runtime.kernel.IsRunning() {
		ops.probeAddresses = nil
		ops.probeAddressKey = ""
	}
	if !s.runtime.kernel.IsRunning() {
		snapshot.Runtime = "stopped"
		snapshot.Health = nil
		if c == nil || c.Generation == "" {
			ops.probe.Store(nil)
			ops.lastProbe = time.Time{}
		}
	}
	if s.runtime.err != nil {
		snapshot.Runtime = "failed"
		message := nlog.Sanitize(s.runtime.err.Error())
		for utf8.RuneCountInString(message) > 280 {
			_, size := utf8.DecodeLastRuneInString(message)
			message = message[:len(message)-size]
		}
		snapshot.Error = message
	}
	if s.runtime.cert != nil {
		value := s.runtime.cert.Status()
		value.Applied = s.runtime.kernel.IsRunning() && s.runtime.applied.TLSHash == s.currentTLSHash()
		snapshot.Certificate = &value
	}
	snapshot.PendingBytes = s.report.pendingUserBytes()
	ops.snapshot.Store(snapshot)
}

func (s *Service) renewalPath() string {
	if s.report.pendingStore == nil {
		return ""
	}
	return privacy.StatePath(filepath.Dir(s.report.pendingStore.path), privacy.RenewalState, filepath.Base(s.report.pendingStore.path))
}

func (s *Service) saveRenewal(value *renewResult) error {
	path := s.renewalPath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return privacy.WriteFile(path, data, 0o600)
}
