package controlplane

import (
	"context"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type LocalControlPlane struct {
	cfg *config.Config
}

func NewLocalControlPlane(cfg *config.Config) *LocalControlPlane {
	return &LocalControlPlane{cfg: cfg}
}

func (l *LocalControlPlane) SupportsPolling() bool   { return false }
func (l *LocalControlPlane) SupportsReporting() bool { return false }
func (l *LocalControlPlane) WSConnected() bool       { return false }

func (l *LocalControlPlane) Initial(ctx context.Context, _ chan<- StatusChange) (Bootstrap, error) {
	select {
	case <-ctx.Done():
		return Bootstrap{}, ctx.Err()
	default:
	}
	var spec *model.NodeSpec
	var users []model.UserSpec
	if l.cfg != nil && l.cfg.Standalone != nil {
		spec = l.cfg.Standalone.Node.Clone()
		spec.PanelManaged = false
		spec.KernelType = l.cfg.Kernel.Type
		spec.KernelLogLevel = l.cfg.Kernel.LogLevel
		if spec.GetProxyProtocol() || len(spec.TrustedProxyIPs) > 0 {
			spec.AccessPolicyVersion = 1
		}
		users = model.CloneUsers(l.cfg.Standalone.Users)
	}
	var pushInterval, pullInterval int
	if l.cfg != nil {
		pushInterval = l.cfg.Node.PushInterval
		pullInterval = l.cfg.Node.PullInterval
	}
	return Bootstrap{
		PushInterval: pushInterval,
		PullInterval: pullInterval,
		Config:       spec,
		Users:        users,
	}, nil
}

func (l *LocalControlPlane) Poll(ctx context.Context) (Snapshot, error) {
	select {
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	default:
		return Snapshot{}, nil
	}
}

func (l *LocalControlPlane) Report(ctx context.Context, _ ReportPayload) error { return ctx.Err() }
func (l *LocalControlPlane) Metrics() APIMetrics                               { return APIMetrics{} }

func (l *LocalControlPlane) RealtimeEnabled() bool                                  { return false }
func (l *LocalControlPlane) ReportInterval() time.Duration                          { return time.Second }
func (l *LocalControlPlane) StateDue() bool                                         { return true }
func (l *LocalControlPlane) TelemetryNeeds() bool                                   { return true }
func (l *LocalControlPlane) OmitDeviceDetails() bool                                { return false }
func (l *LocalControlPlane) UserUsageDemand() ([]int, bool)                         { return nil, false }
func (l *LocalControlPlane) PublishState(context.Context, panel.StatePayload) error { return nil }
func (l *LocalControlPlane) BlockLogEnabled() bool                                  { return false }
func (l *LocalControlPlane) ReportBlockLog(context.Context, *accesslog.Batch) error { return nil }
func (l *LocalControlPlane) ReportHealth(context.Context, *healthcheck.Result) error {
	return nil
}
