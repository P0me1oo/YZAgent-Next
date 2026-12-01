package controlplane

import (
	"context"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

func pollRealtime(ctx context.Context, client *panel.Client) (Snapshot, error) {
	state, err := client.GetControlState(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	devices := make(map[int][]string, len(state.Devices.Users))
	for userID, ips := range state.Devices.Users {
		devices[userID] = []string(ips)
	}
	return Snapshot{
		Config:         model.NodeSpecFromPanel(&state.Control.Config),
		Users:          model.UserSpecsFromPanel(state.Control.Users),
		ControlVersion: state.Control.StateVersion,
		DeviceVersion:  state.Devices.StateVersion,
		DeviceUsers:    devices,
	}, nil
}

func (p *MachinePanelControlPlane) RealtimeEnabled() bool { return p.client.RealtimeEnabled() }
func (p *MachinePanelControlPlane) PublishState(ctx context.Context, state panel.StatePayload) error {
	return p.client.PublishState(ctx, state)
}

func (p *MachinePanelControlPlane) TelemetryNeeds() (bool, bool) { return p.client.TelemetryNeeds() }

func (p *MachinePanelControlPlane) HostMonitoringEnabled() bool {
	return p.client.HostMonitoringEnabled()
}

func (p *MachinePanelControlPlane) StateDue() bool { return p.client.StateDue() }

func (p *MachinePanelControlPlane) OmitDeviceDetails() bool { return p.client.OmitDeviceDetails() }

func (p *MachinePanelControlPlane) UserUsageDemand() ([]int, bool) { return p.client.UserUsageDemand() }
