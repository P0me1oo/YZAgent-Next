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

// publishRuntimeState 不阻塞主循环。慢通道期间不堆积采样，下一次发送直接取最新快照。
func (s *Service) publishRuntimeState(ctx context.Context) {
	if s.cp == nil || !s.cp.RealtimeEnabled() || !s.cp.StateDue() {
		return
	}
	if !s.telemetry.stateActive.CompareAndSwap(false, true) {
		return
	}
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
		if s.telemetry.usageMode && len(value.AutoSpeed) > 0 {
			operation := *value
			operation.AutoSpeed = nil
			state.Operations = &operation
		} else {
			state.Operations = value
		}
	}
	if details {
		state.Metrics = s.buildMetrics()
	}
	cp := s.cp
	go func() {
		defer s.telemetry.stateActive.Store(false)
		reportCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := cp.PublishState(reportCtx, state); err != nil && ctx.Err() == nil {
			nlog.Core().Warn("runtime state report failed", "error", err)
		}
	}()
}
