package model

import (
	"slices"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
)

// HealthProbeIdentity returns the independent identity only while diagnostics
// are enabled. It never comes from the ordinary user snapshot.
func (n *NodeSpec) HealthProbeIdentity() *probeauth.Identity {
	if n == nil || n.HealthCheck == nil || !n.HealthCheck.Enabled || n.HealthCheck.Identity == nil || n.HealthCheck.Identity.UUID == "" || n.IsRelayLanding() {
		return nil
	}
	return n.HealthCheck.Identity
}

// WithHealthProbeUsers adds the configured system identity to an internal core
// snapshot without modifying the ordinary user's list or its backing array.
func WithHealthProbeUsers(n *NodeSpec, users []UserSpec) []UserSpec {
	identity := n.HealthProbeIdentity()
	if identity == nil {
		return users
	}
	user := UserSpec{ID: probeauth.UserID, UUID: identity.UUID, RelayRoutes: append([]int{}, identity.RelayRoutes...)}
	if identity.WireGuard != nil {
		user.WireGuard = &panel.WireGuardPeer{PublicKey: identity.WireGuard.PublicKey, Address: slices.Clone(identity.WireGuard.Address)}
	}
	out := make([]UserSpec, 0, len(users)+1)
	for _, current := range users {
		if current.ID != probeauth.UserID {
			out = append(out, current)
		}
	}
	return append(out, user)
}
