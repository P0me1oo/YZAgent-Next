package service

import (
	"sync/atomic"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
)

// nodeTelemetry 聚合运行自检与续期状态、调度探测、实时状态与按需用户用量、路由拦截日志及错误限频。
type nodeTelemetry struct {
	operations     operationsState
	scheduler      *scheduling.Monitor
	stateActive    atomic.Bool
	usageMode      bool
	usageBatch     *panel.UserUsageBatch
	blockLog       *accesslog.Recorder
	blockLogFailed bool
	failures       nlog.Failures
}

func (s *Service) buildMetrics() map[string]interface{} {
	if s.telemetry.scheduler == nil {
		return nil
	}
	results := s.telemetry.scheduler.Snapshot()
	if len(results) == 0 {
		return nil
	}
	return map[string]interface{}{"scheduling_probes": results}
}

func (s *Service) applySchedulingTargets(cfg *model.NodeSpec) {
	if cfg != nil && s.telemetry.scheduler != nil {
		s.telemetry.scheduler.Update(cfg.SchedulingTargets)
	}
}
