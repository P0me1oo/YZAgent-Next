package controlplane

import (
	"context"
	"errors"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// MachinePanelControlPlane 直接内嵌节点级 *panel.Client（共享父机器握手策略与连接），
// 无需逐方法单行包装转发，由 NodeMailbox 驱动控制推送。
type MachinePanelControlPlane struct {
	*panel.Client
	registerFn func(statuses chan<- StatusChange) *NodeMailbox
}

func NewMachinePanelControlPlane(
	client *panel.Client,
	registerFn func(statuses chan<- StatusChange) *NodeMailbox,
) *MachinePanelControlPlane {
	return &MachinePanelControlPlane{
		Client:     client,
		registerFn: registerFn,
	}
}

func (p *MachinePanelControlPlane) SupportsPolling() bool   { return true }
func (p *MachinePanelControlPlane) SupportsReporting() bool { return true }

func (p *MachinePanelControlPlane) Initial(
	ctx context.Context,
	statuses chan<- StatusChange,
) (Bootstrap, error) {
	if !p.Client.HandshakeReady() {
		return Bootstrap{}, errors.New("machine handshake not ready")
	}
	var mailbox *NodeMailbox
	if p.registerFn != nil {
		mailbox = p.registerFn(statuses)
	}
	if mailbox != nil {
		if preloaded := mailbox.TakePending(); preloaded != nil && preloaded.Config != nil && preloaded.Users != nil {
			return Bootstrap{
				PullInterval:   p.Client.PullInterval(),
				PushInterval:   p.Client.PushInterval(),
				Config:         preloaded.Config,
				Users:          preloaded.Users,
				Mailbox:        mailbox,
				ControlVersion: preloaded.Version,
			}, nil
		}
	}
	snapshot, err := pollRealtime(ctx, p.Client)
	if err != nil {
		return Bootstrap{}, err
	}
	return Bootstrap{
		PullInterval:   p.Client.PullInterval(),
		PushInterval:   p.Client.PushInterval(),
		Config:         snapshot.Config,
		Users:          snapshot.Users,
		Mailbox:        mailbox,
		ControlVersion: snapshot.ControlVersion,
	}, nil
}

func (p *MachinePanelControlPlane) Poll(ctx context.Context) (Snapshot, error) {
	return pollRealtime(ctx, p.Client)
}

func (p *MachinePanelControlPlane) Report(ctx context.Context, payload ReportPayload) error {
	return p.Client.ReportScopedTraffic(ctx, payload.ReportID, payload.RateVersion, payload.DirectTraffic, payload.EntryTraffic,
		payload.RelayUserTraffic, payload.RelayTraffic, payload.LimitEvents)
}

func (p *MachinePanelControlPlane) Metrics() APIMetrics {
	api := p.Client.SnapshotMetrics()
	return APIMetrics{Success: api.Success, Failure: api.Failure}
}

func pollRealtime(ctx context.Context, client *panel.Client) (Snapshot, error) {
	state, err := client.GetControlState(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	cfg := state.Control.Config.Clone()
	cfg.PanelManaged = true
	return Snapshot{
		Config:         cfg,
		Users:          model.CloneUsers(state.Control.Users),
		ControlVersion: state.Control.StateVersion,
	}, nil
}

// TranslateWSEvent 保留待应用快照，由目标节点按自身内核校验并报告失败。
func TranslateWSEvent(event panel.WSEvent) Event {
	translated := Event{
		Type:         EventType(event.Type),
		Version:      event.Version,
		BaseSequence: event.BaseSequence,
	}
	if event.Config != nil {
		translated.Config = event.Config.Clone()
		translated.Config.PanelManaged = true
	}
	if event.Users != nil {
		translated.Users = model.CloneUsers(event.Users)
	}
	if len(event.RemovedUsers) > 0 {
		translated.RemovedUsers = append([]int(nil), event.RemovedUsers...)
	}
	return translated
}
