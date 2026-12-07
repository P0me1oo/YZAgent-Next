package service

import (
	"context"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

func (s *Service) realtimeEnabled() bool {
	return s.cp != nil && s.cp.RealtimeEnabled()
}

func (s *Service) shouldPublishRuntimeTick() bool {
	if s.cp == nil || !s.cp.RealtimeEnabled() || !s.cp.StateDue() {
		return false
	}
	if s.telemetry.usageBatch != nil {
		return true
	}
	var digest panel.OperationsDigest
	if snap := s.telemetry.operations.snapshot.Load(); snap != nil {
		digest = snap.OperationsDigest()
	}
	if !s.telemetry.hasPublishedOps || digest != s.telemetry.lastOpsDigest {
		return true
	}
	interval := s.cp.ReportInterval()
	if interval <= time.Second {
		return true
	}
	return s.telemetry.lastPublishAt.IsZero() || time.Since(s.telemetry.lastPublishAt) >= interval-150*time.Millisecond
}

// publishRuntimeState 直接将最新节点状态写入机器级聚合器，避免每秒创建独立协程。
func (s *Service) publishRuntimeState(ctx context.Context) {
	if s.cp == nil || !s.cp.RealtimeEnabled() || !s.cp.StateDue() {
		return
	}
	if !s.telemetry.stateActive.CompareAndSwap(false, true) {
		return
	}
	defer s.telemetry.stateActive.Store(false)
	details := s.cp.TelemetryNeeds()
	var state panel.StatePayload
	if s.telemetry.usageMode {
		count := s.report.tracker.OnlineCount()
		state.OnlineCount = &count
		state.UserUsage = s.telemetry.usageBatch
		s.telemetry.usageBatch = nil
	} else {
		state.Online = s.report.tracker.CurrentOnline()
	}
	if !s.telemetry.usageMode && !s.cp.OmitDeviceDetails() {
		state.Alive = s.report.tracker.FlushAliveIPs()
		state.IPConnectionCounts = s.report.tracker.CurrentIPConnectionCounts()
		state.RelayUserAlive = s.report.tracker.RelayUserAlive()
	}
	if value := s.telemetry.operations.snapshot.Load(); value != nil {
		s.telemetry.lastOpsDigest = value.OperationsDigest()
		s.telemetry.hasPublishedOps = true
		if s.telemetry.usageMode && len(value.AutoSpeed) > 0 {
			operation := *value
			operation.AutoSpeed = nil
			state.Operations = &operation
		} else {
			state.Operations = value
		}
	} else {
		s.telemetry.lastOpsDigest = panel.OperationsDigest{}
		s.telemetry.hasPublishedOps = true
	}
	if details {
		state.Metrics = s.buildMetrics()
	}
	s.telemetry.lastPublishAt = time.Now()
	if err := s.cp.PublishState(ctx, state); err != nil && ctx.Err() == nil {
		nlog.Core().Warn("runtime state report failed", "error", err)
	}
}
