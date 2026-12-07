package config

import (
	"fmt"
	"net/netip"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

// StandaloneConfig describes a locally-managed node that runs without panel
// handshake, polling, reporting, or WebSocket sync.
type StandaloneConfig struct {
	Enabled bool             `yaml:"enabled"`
	Node    model.NodeSpec   `yaml:"node"`
	Users   []model.UserSpec `yaml:"users"`
}

func (c *Config) IsStandalone() bool {
	return c.Standalone != nil && c.Standalone.Enabled
}

func (c *Config) validateStandalone() error {
	if c.Standalone == nil {
		return fmt.Errorf("standalone config is required when standalone mode is enabled")
	}

	node := c.Standalone.Node
	if node.AcceptProxyProtocol != nil && *node.AcceptProxyProtocol {
		if len(node.TrustedProxyIPs) == 0 {
			return fmt.Errorf("standalone.node.trusted_proxy_ips is required when accept_proxy_protocol is enabled")
		}
		if len(node.TrustedProxyIPs) > 128 {
			return fmt.Errorf("standalone.node.trusted_proxy_ips exceeds limit (128)")
		}
		for _, value := range node.TrustedProxyIPs {
			if ip, err := netip.ParseAddr(value); err == nil {
				if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
					return fmt.Errorf("invalid standalone.node.trusted_proxy_ips entry %q", value)
				}
			} else if p, err := netip.ParsePrefix(value); err != nil || p.Bits() == 0 || p.Addr().Is4In6() || p.Addr().IsMulticast() {
				return fmt.Errorf("invalid standalone.node.trusted_proxy_ips entry %q", value)
			}
		}
	}
	if node.Protocol == "" {
		return fmt.Errorf("standalone.node.protocol is required")
	}
	if node.ServerPort <= 0 || node.ServerPort > 65535 {
		return fmt.Errorf("standalone.node.server_port must be between 1 and 65535")
	}
	if node.TLS < 0 || node.TLS > 2 {
		return fmt.Errorf("standalone.node.tls must be 0 (off), 1 (tls), or 2 (reality)")
	}
	if len(c.Standalone.Users) == 0 {
		return fmt.Errorf("standalone.users must not be empty")
	}

	ids := make(map[int]struct{}, len(c.Standalone.Users))
	uuids := make(map[string]struct{}, len(c.Standalone.Users))
	for i, user := range c.Standalone.Users {
		if user.ID <= 0 {
			return fmt.Errorf("standalone.users[%d].id must be positive", i)
		}
		if user.UUID == "" {
			return fmt.Errorf("standalone.users[%d].uuid is required", i)
		}
		if _, exists := ids[user.ID]; exists {
			return fmt.Errorf("standalone.users[%d].id duplicates %d", i, user.ID)
		}
		if _, exists := uuids[user.UUID]; exists {
			return fmt.Errorf("standalone.users[%d].uuid duplicates %q", i, user.UUID)
		}
		ids[user.ID] = struct{}{}
		uuids[user.UUID] = struct{}{}
	}

	return nil
}
