package controlplane

import (
	"context"
	"fmt"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// MachinePanelControlPlane implements ControlPlane for a single node running
// under the machine orchestrator. REST calls go through a per-node panel.Client
// with machine-level auth; WS events are delivered via an externally-managed
// PushClient supplied by the machine WS mux.
type MachinePanelControlPlane struct {
	client *panel.Client
	push   PushClient // virtual push client from WS mux (may be nil)

	registerFn func(statuses chan<- StatusChange) *NodeMailbox
}

// NewMachinePanelControlPlane creates a per-node control plane for machine mode.
// push may be nil if WS is unavailable.
// registerFn is called during Initial() to wire machine mailbox access and status
// updates into the service loop. It may be nil when WS is not used.
func NewMachinePanelControlPlane(
	client *panel.Client,
	push PushClient,
	registerFn func(statuses chan<- StatusChange) *NodeMailbox,
) *MachinePanelControlPlane {
	if socket, ok := push.(interface{ WebSocket() *panel.WSClient }); ok {
		client.SetWebSocketProvider(socket.WebSocket)
	}
	return &MachinePanelControlPlane{
		client:     client,
		push:       push,
		registerFn: registerFn,
	}
}

func (p *MachinePanelControlPlane) SupportsPolling() bool   { return true }
func (p *MachinePanelControlPlane) SupportsDiscovery() bool { return true }
func (p *MachinePanelControlPlane) SupportsReporting() bool { return true }

func (p *MachinePanelControlPlane) Initial(
	ctx context.Context,
	_ chan<- Event,
	statuses chan<- StatusChange,
) (Bootstrap, error) {
	// In machine mode the orchestrator handles the shared WS handshake, but each
	// node service still needs one initial REST snapshot so newly discovered nodes
	// can start immediately instead of waiting for a subsequent WS full-sync.
	hs, err := p.client.HandshakeContext(ctx)
	if err != nil {
		// User snapshots alone cannot prove whether global IP coordination is
		// required. Retry initialization instead of starting a local-only gate.
		return Bootstrap{}, fmt.Errorf("machine node handshake: %w", err)
	}

	snapshot, err := pollRealtime(ctx, p.client)
	if err != nil {
		return Bootstrap{}, err
	}
	bootstrap := Bootstrap{
		PullInterval: hs.Settings.PullInterval, PushInterval: hs.Settings.PushInterval,
		Config: snapshot.Config, Users: snapshot.Users, Push: p.push,
		ControlVersion: snapshot.ControlVersion, DeviceVersion: snapshot.DeviceVersion,
		DeviceUsers: snapshot.DeviceUsers,
	}
	if p.registerFn != nil {
		bootstrap.Mailbox = p.registerFn(statuses)
	}
	return bootstrap, nil
}

func (p *MachinePanelControlPlane) Poll(ctx context.Context) (Snapshot, error) {
	return pollRealtime(ctx, p.client)
}

func (p *MachinePanelControlPlane) Discover(
	ctx context.Context,
	_ chan<- Event,
	statuses chan<- StatusChange,
) (PushClient, error) {
	if _, err := p.client.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.push, nil
}

func (p *MachinePanelControlPlane) Report(ctx context.Context, payload ReportPayload) error {
	return reportScopedTraffic(ctx, p.client, payload)
}

func (p *MachinePanelControlPlane) Metrics() APIMetrics {
	api := p.client.SnapshotMetrics()
	return APIMetrics{Success: api.Success, Failure: api.Failure}
}

// TranslateWSEvent 保留待应用快照，由目标节点按自身内核校验并报告失败。
func TranslateWSEvent(event panel.WSEvent) Event {
	translated := Event{Type: EventType(event.Type), Version: event.Version}
	if event.Config != nil {
		translated.Config = model.NodeSpecFromPanel(event.Config)
	}
	if event.Users != nil {
		translated.Users = model.UserSpecsFromPanel(event.Users)
	}
	return translated
}

func reportScopedTraffic(ctx context.Context, client *panel.Client, payload ReportPayload) error {
	if !payload.ScopedTraffic {
		return fmt.Errorf("当前面板要求分项流量账单，旧批次缺少采集口径，已保留待报数据")
	}
	return client.ReportScopedTraffic(ctx, payload.ReportID, payload.DirectTraffic, payload.EntryTraffic,
		payload.RelayUserTraffic, payload.RelayTraffic, payload.LimitEvents)
}
