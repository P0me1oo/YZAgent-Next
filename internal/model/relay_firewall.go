package model

func (n *NodeSpec) HasRelayFirewall() bool {
	return n.IsRelayLanding() && n.Relay.Firewall != nil && n.Relay.Firewall.Version != 0
}

func cloneRelayFirewall(value *RelayFirewallConfig) *RelayFirewallConfig {
	if value == nil {
		return nil
	}
	copyValue := *value
	if value.Sources != nil {
		copyValue.Sources = append([]string{}, value.Sources...)
	}
	return &copyValue
}
