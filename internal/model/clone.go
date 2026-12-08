package model

import (
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

// Clone returns a complete deep copy of NodeSpec, preserving nil vs empty slices
// so downstream config digests remain identical while isolating caller mutations.
func (n *NodeSpec) Clone() *NodeSpec {
	if n == nil {
		return nil
	}
	clone := *n
	clone.ProtocolOptions = cloneAnyMapPreservingEmpty(n.ProtocolOptions)
	clone.HealthCheck = cloneHealthCheck(n.HealthCheck)
	if n.SchedulingTargets != nil {
		clone.SchedulingTargets = append([]scheduling.Target{}, n.SchedulingTargets...)
	}
	clone.Balancer = balancer.CloneConfig(n.Balancer)
	clone.BalancerReceiver = balancer.CloneReceiver(n.BalancerReceiver)
	clone.WireGuard = CloneWireGuardConfig(n.WireGuard)
	clone.NetworkSettings = cloneAnyMapPreservingEmpty(n.NetworkSettings)
	if n.Routes != nil {
		clone.Routes = make([]RouteRule, len(n.Routes))
		for i, r := range n.Routes {
			clone.Routes[i] = RouteRule{
				ID:          r.ID,
				Match:       cloneStringSlicePreservingEmpty(r.Match),
				Action:      r.Action,
				ActionValue: r.ActionValue,
				Protocols:   cloneStringSlicePreservingEmpty(r.Protocols),
				Ports:       cloneStringSlicePreservingEmpty(r.Ports),
				Networks:    cloneStringSlicePreservingEmpty(r.Networks),
			}
		}
	}
	clone.SourcePolicy = sourcepolicy.Clone(n.SourcePolicy)
	clone.SourceBlockCIDRs = cloneStringSlicePreservingEmpty(n.SourceBlockCIDRs)
	if n.CustomOutbounds != nil {
		clone.CustomOutbounds = make([]OutboundConfig, len(n.CustomOutbounds))
		for i, o := range n.CustomOutbounds {
			clone.CustomOutbounds[i] = OutboundConfig{
				Tag:      o.Tag,
				Protocol: o.Protocol,
				Settings: cloneAnyMapPreservingEmpty(o.Settings),
				ProxyTag: o.ProxyTag,
			}
		}
	}
	clone.CustomRoutes = cloneMapSlice(n.CustomRoutes)
	if n.CustomRouteRules != nil {
		clone.CustomRouteRules = make([]CustomRouteRule, len(n.CustomRouteRules))
		for i, r := range n.CustomRouteRules {
			clone.CustomRouteRules[i] = CustomRouteRule{
				Name:     r.Name,
				Disabled: r.Disabled,
				Match: RouteMatch{
					Domains:        cloneStringSlicePreservingEmpty(r.Match.Domains),
					DomainSuffixes: cloneStringSlicePreservingEmpty(r.Match.DomainSuffixes),
					IPCIDRs:        cloneStringSlicePreservingEmpty(r.Match.IPCIDRs),
					Ports:          cloneStringSlicePreservingEmpty(r.Match.Ports),
					Networks:       cloneStringSlicePreservingEmpty(r.Match.Networks),
					SourceCIDRs:    cloneStringSlicePreservingEmpty(r.Match.SourceCIDRs),
					SourcePorts:    cloneStringSlicePreservingEmpty(r.Match.SourcePorts),
				},
				Action: r.Action,
			}
		}
	}
	if n.CertConfig != nil {
		certCopy := *n.CertConfig
		if n.CertConfig.DNSEnv != nil {
			certCopy.DNSEnv = make(map[string]string, len(n.CertConfig.DNSEnv))
			for k, v := range n.CertConfig.DNSEnv {
				certCopy.DNSEnv[k] = v
			}
		}
		clone.CertConfig = &certCopy
	}
	clone.TLSSettings = cloneAnyMapPreservingEmpty(n.TLSSettings)
	if n.Multiplex != nil {
		mux := n.Multiplex.clone()
		clone.Multiplex = &mux
	}
	clone.TrustedProxyIPs = cloneStringSlicePreservingEmpty(n.TrustedProxyIPs)
	clone.AcceptProxyProtocol = cloneBool(n.AcceptProxyProtocol)
	clone.AutoFirewall = cloneBool(n.AutoFirewall)
	clone.Relay = cloneRelayConfig(n.Relay)
	return &clone
}

func (m MultiplexConfig) clone() MultiplexConfig {
	if m.Brutal != nil {
		b := *m.Brutal
		m.Brutal = &b
	}
	return m
}

func cloneHealthCheck(hc *HealthCheckConfig) *HealthCheckConfig {
	if hc == nil {
		return nil
	}
	c := *hc
	if hc.Identity != nil {
		id := *hc.Identity
		id.WireGuard = CloneWireGuardPeer(hc.Identity.WireGuard)
		id.RelayRoutes = CloneRelayRoutes(hc.Identity.RelayRoutes)
		c.Identity = &id
	}
	if hc.Clients != nil {
		c.Clients = make(map[string]map[string]any, len(hc.Clients))
		for k, v := range hc.Clients {
			c.Clients[k] = cloneAnyMapPreservingEmpty(v)
		}
	}
	c.Forwarding = cloneAnyMapPreservingEmpty(hc.Forwarding)
	return &c
}

func cloneRelayProxy(p *RelayProxyConfig) *RelayProxyConfig {
	if p == nil {
		return nil
	}
	c := *p
	c.NetworkSettings = cloneAnyMapPreservingEmpty(p.NetworkSettings)
	c.TLSSettings = cloneAnyMapPreservingEmpty(p.TLSSettings)
	c.RealitySettings = cloneAnyMapPreservingEmpty(p.RealitySettings)
	return &c
}

func cloneRelayConfig(r *RelayConfig) *RelayConfig {
	if r == nil {
		return nil
	}
	c := *r
	if r.BlockedRouteIDs != nil {
		c.BlockedRouteIDs = append([]int{}, r.BlockedRouteIDs...)
	}
	c.Firewall = cloneRelayFirewall(r.Firewall)
	c.Proxy = cloneRelayProxy(r.Proxy)
	c.WireGuard = cloneRelayWireGuard(r.WireGuard)
	if r.Children != nil {
		c.Children = make([]RelayChild, len(r.Children))
		for i, child := range r.Children {
			cc := child
			if child.Multiplex != nil {
				m := *child.Multiplex
				m.MultiplexConfig = m.MultiplexConfig.clone()
				cc.Multiplex = &m
			}
			cc.Proxy = cloneRelayProxy(child.Proxy)
			cc.WireGuard = cloneRelayWireGuard(child.WireGuard)
			c.Children[i] = cc
		}
	}
	return &c
}

// CloneUsers returns a deep copy of a UserSpec slice, preserving nil vs empty.
func CloneUsers(users []UserSpec) []UserSpec {
	if users == nil {
		return nil
	}
	cloned := make([]UserSpec, len(users))
	for i, u := range users {
		cu := u
		if u.AutoSpeedLimit != nil {
			ruleCopy := *u.AutoSpeedLimit
			cu.AutoSpeedLimit = &ruleCopy
		}
		cu.WireGuard = CloneWireGuardPeer(u.WireGuard)
		cu.RelayRoutes = CloneRelayRoutes(u.RelayRoutes)
		cloned[i] = cu
	}
	return cloned
}
