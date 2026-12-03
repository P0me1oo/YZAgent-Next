package model

import (
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

func NodeSpecFromPanel(nc *panel.NodeConfig) *NodeSpec {
	if nc == nil {
		return nil
	}

	var certCfg *config.CertConfig
	if nc.CertConfig != nil {
		certCfg = &config.CertConfig{
			CertMode:    nc.CertConfig.CertMode,
			Domain:      nc.CertConfig.Domain,
			Email:       nc.CertConfig.Email,
			DNSProvider: nc.CertConfig.DNSProvider,
			DNSEnv:      nc.CertConfig.DNSEnv,
			HTTPPort:    nc.CertConfig.HTTPPort,
			CertFile:    nc.CertConfig.CertFile,
			KeyFile:     nc.CertConfig.KeyFile,
			CertContent: nc.CertConfig.CertContent,
			KeyContent:  nc.CertConfig.KeyContent,
		}
	}

	var multiplex *MultiplexConfig
	if nc.Multiplex != nil {
		multiplex = &MultiplexConfig{
			Enabled:        nc.Multiplex.Enabled,
			Protocol:       nc.Multiplex.Protocol,
			MaxConnections: nc.Multiplex.MaxConnections,
			MinStreams:     nc.Multiplex.MinStreams,
			MaxStreams:     nc.Multiplex.MaxStreams,
			Padding:        nc.Multiplex.Padding,
		}
		if nc.Multiplex.Brutal != nil {
			multiplex.Brutal = &BrutalConfig{
				Enabled:  nc.Multiplex.Brutal.Enabled,
				UpMbps:   nc.Multiplex.Brutal.UpMbps,
				DownMbps: nc.Multiplex.Brutal.DownMbps,
			}
		}
	}

	routes := make([]RouteRule, 0, len(nc.Routes))
	for _, route := range nc.Routes {
		routes = append(routes, RouteRule{
			ID:          route.ID,
			Match:       cloneStringSlice(route.Match),
			Action:      route.Action,
			ActionValue: route.ActionValue,
			Protocols:   cloneStringSlice(route.Protocol),
			Ports:       splitRouteList(route.Port),
			Networks:    splitRouteList(route.Network),
		})
	}

	outbounds := make([]OutboundConfig, 0, len(nc.CustomOutbounds))
	for _, outbound := range nc.CustomOutbounds {
		outbounds = append(outbounds, OutboundConfig{
			Tag:      outbound.Tag,
			Protocol: outbound.Protocol,
			Settings: cloneAnyMap(outbound.Settings),
			ProxyTag: outbound.ProxyTag,
		})
	}

	customRouteRules := make([]CustomRouteRule, 0, len(nc.CustomRouteRules))
	for _, rule := range nc.CustomRouteRules {
		customRouteRules = append(customRouteRules, CustomRouteRule{
			Name:     rule.Name,
			Disabled: rule.Disabled,
			Match: RouteMatch{
				Domains:        cloneStringSlice(rule.Match.Domains),
				DomainSuffixes: cloneStringSlice(rule.Match.DomainSuffixes),
				IPCIDRs:        cloneStringSlice(rule.Match.IPCIDRs),
				Ports:          cloneStringSlice(rule.Match.Ports),
				Networks:       cloneStringSlice(rule.Match.Networks),
				SourceCIDRs:    cloneStringSlice(rule.Match.SourceCIDRs),
				SourcePorts:    cloneStringSlice(rule.Match.SourcePorts),
			},
			Action: RouteAction{
				Type:   rule.Action.Type,
				Target: rule.Action.Target,
			},
		})
	}

	var relay *RelayConfig
	if nc.Relay != nil {
		relay = &RelayConfig{
			Mode:            nc.Relay.Mode,
			Accounting:      nc.Relay.Accounting,
			RouteID:         nc.Relay.RouteID,
			BlockedRouteIDs: append([]int(nil), nc.Relay.BlockedRouteIDs...),
			Protocol:        nc.Relay.Protocol,
			ListenPort:      nc.Relay.ListenPort,
			Cipher:          nc.Relay.Cipher,
			Password:        nc.Relay.Password,
			EntryNodeID:     nc.Relay.EntryNodeID,
			Firewall:        cloneRelayFirewall(nc.Relay.Firewall),
			Proxy:           relayProxyFromPanel(nc.Relay.Proxy),
			WireGuard:       cloneRelayWireGuard(nc.Relay.WireGuard),
		}
		if len(nc.Relay.Children) > 0 {
			relay.Children = make([]RelayChild, 0, len(nc.Relay.Children))
			for _, child := range nc.Relay.Children {
				relay.Children = append(relay.Children, RelayChild{
					NodeID:         child.NodeID,
					TrafficBinding: child.TrafficBinding,
					Tag:            child.Tag,
					RouteID:        child.RouteID,
					Protocol:       child.Protocol,
					Address:        child.Address,
					Port:           child.Port,
					Cipher:         child.Cipher,
					Password:       child.Password,
					Proxy:          relayProxyFromPanel(child.Proxy),
					WireGuard:      cloneRelayWireGuard(child.WireGuard),
				})
			}
		}
	}

	return &NodeSpec{
		SchedulingTargets: append([]scheduling.Target(nil), nc.SchedulingTargets...),
		HealthCheck:       nc.HealthCheck, CertificateRenew: nc.CertificateRenew,
		Balancer:            balancer.CloneConfig(nc.Balancer),
		BalancerReceiver:    balancer.CloneReceiver(nc.BalancerReceiver),
		Protocol:            nc.Protocol,
		ListenIP:            nc.ListenIP,
		ServerPort:          nc.ServerPort,
		PortHopping:         nc.PortHopping,
		Network:             nc.Network,
		NetworkSettings:     cloneAnyMap(nc.NetworkSettings),
		Routes:              routes,
		KernelType:          nc.KernelType,
		KernelLogLevel:      nc.KernelLogLevel,
		CustomOutbounds:     outbounds,
		CustomRoutes:        cloneMapSlice(nc.CustomRoutes),
		CustomRouteRules:    customRouteRules,
		PanelManaged:        true,
		CertConfig:          certCfg,
		AutoTLS:             nc.AutoTLS,
		Domain:              nc.Domain,
		Cipher:              nc.Cipher,
		Plugin:              nc.Plugin,
		PluginOpt:           nc.PluginOpt,
		ServerKey:           nc.ServerKey,
		TLS:                 nc.TLS,
		Flow:                normalizeVLESSFlow(nc.Flow),
		Decryption:          nc.Decryption,
		TLSSettings:         cloneAnyMap(nc.TLSSettings),
		Host:                nc.Host,
		ServerName:          nc.ServerName,
		Version:             nc.Version,
		UpMbps:              nc.UpMbps,
		DownMbps:            nc.DownMbps,
		Obfs:                nc.Obfs,
		ObfsPassword:        nc.ObfsPassword,
		CongestionControl:   nc.CongestionControl,
		NaiveUsername:       nc.NaiveUsername,
		PaddingScheme:       string(nc.PaddingScheme),
		Transport:           nc.Transport,
		TrafficPattern:      nc.TrafficPattern,
		Multiplex:           multiplex,
		AccessPolicyVersion: nc.AccessPolicyVersion,
		TrustedProxyIPs:     append([]string(nil), nc.TrustedProxyIPs...),
		AcceptProxyProtocol: cloneBool(nc.AcceptProxyProtocol),
		AutoFirewall:        cloneBool(nc.AutoFirewall),
		Relay:               relay,
		DeviceIPExclude:     append([]string(nil), nc.DeviceIPExclude...),
		SourcePolicy:        sourcepolicy.Clone(nc.SourcePolicy),
		WireGuard:           CloneWireGuardConfig(nc.WireGuard),
	}
}

func UserSpecsFromPanel(users []panel.User) []UserSpec {
	if users == nil {
		return nil
	}
	out := make([]UserSpec, 0, len(users))
	for _, user := range users {
		out = append(out, UserSpec{
			ID:             user.ID,
			UUID:           user.UUID,
			SpeedLimit:     user.SpeedLimit,
			DeviceLimit:    user.DeviceLimit,
			ConnLimit:      user.ConnLimit,
			ConnRateLimit:  user.ConnRateLimit,
			AutoSpeedLimit: user.AutoSpeedLimit,
			RelayRoutes:    CloneRelayRoutes(user.RelayRoutes),
			WireGuard:      CloneWireGuardPeer(user.WireGuard),
		})
	}
	return out
}

func relayProxyFromPanel(v *panel.RelayProxyConfig) *RelayProxyConfig {
	if v == nil {
		return nil
	}
	return &RelayProxyConfig{
		UpMbps:            v.UpMbps,
		DownMbps:          v.DownMbps,
		ObfsPassword:      v.ObfsPassword,
		CongestionControl: v.CongestionControl,
		UDPRelayMode:      v.UDPRelayMode,
		Transport:         v.Transport,
		TrafficPattern:    v.TrafficPattern,
		Plugin:            v.Plugin,

		ID:              v.ID,
		Network:         v.Network,
		NetworkSettings: cloneAnyMap(v.NetworkSettings),
		TLS:             v.TLS,
		Flow:            normalizeVLESSFlow(v.Flow),
		Encryption:      v.Encryption,
		TLSSettings:     cloneAnyMap(v.TLSSettings),
		RealitySettings: cloneAnyMap(v.RealitySettings),
		TransportAuth:   v.TransportAuth,
	}
}
