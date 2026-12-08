package model

import (
	"fmt"
	"regexp"
	"strings"
)

var protocolOptionName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

func validateProtocolOptions(options map[string]any) error {
	for name, value := range options {
		parts := strings.Split(name, ".")
		leaf := parts[len(parts)-1]
		if len(parts) > 3 || !protocolOptionName.MatchString(leaf) {
			return fmt.Errorf("无效的协议扩展参数名称 %q", name)
		}
		for _, parent := range parts[:len(parts)-1] {
			switch parent {
			case "transport", "tls", "multiplex", "smux", "ws-opts", "grpc-opts", "h2-opts", "http-opts", "streamSettings", "sockopt", "wsSettings", "grpcSettings", "tcpSettings", "httpupgradeSettings", "xhttpSettings", "tlsSettings":
			default:
				return fmt.Errorf("无效的协议扩展位置 %q", name)
			}
		}
		key := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(leaf), "-", ""), "_", "")
		switch key {
		case "type", "protocol", "name", "id", "uuid", "tag", "address", "server", "serverport", "port", "listen", "listenport",
			"network", "users", "clients", "accounts", "settings", "auth", "username", "password", "method", "cipher", "decryption",
			"tls", "security", "transport", "streamsettings", "detour", "outbound", "fallbacks", "fallback", "masquerade", "allowtransparent",
			"email", "userlevel", "level", "ip", "enabled", "servername", "tproxy", "mark", "setsystemproxy", "acceptproxyprotocol", "proxyprotocol",
			"flow", "encryption", "insecure", "skipcertverify", "allowinsecure", "interface", "interfacename", "bindinterface", "routingmark",
			"fwmark", "dialerproxy", "dialer", "proxy", "peers", "sniff", "bindtodevice", "dialeraddress", "dialerport", "directory", "tlsinsecure", "disabletls", "constructor", "prototype":
			return fmt.Errorf("受保护的协议参数 %q", name)
		}
		for _, part := range []string{"password", "secret", "private", "certificate", "token", "key", "seed", "psk", "filepath"} {
			if strings.Contains(key, part) {
				return fmt.Errorf("受保护的协议参数 %q", name)
			}
		}
		switch value.(type) {
		case bool, float64, string:
		default:
			return fmt.Errorf("协议扩展参数 %q 必须是标量", name)
		}
	}
	return nil
}

// AddProtocolOptions supplements the protocol's own settings, after the core
// adapter has assigned its managed values (including user authentication).
func (n *NodeSpec) AddProtocolOptions(settings, stream map[string]any) {
	if n.IsRelayLanding() {
		return
	}
	for name, value := range n.ProtocolOptions {
		parent := settings
		if path, ok := strings.CutPrefix(name, "streamSettings."); ok {
			parent, name = stream, path
		}
		parts := strings.Split(name, ".")
		for _, part := range parts[:len(parts)-1] {
			parent, _ = parent[part].(map[string]any)
		}
		leaf := parts[len(parts)-1]
		if parent == nil {
			continue
		}
		managed := false
		for existing := range parent {
			if strings.EqualFold(existing, leaf) {
				managed = true
				break
			}
		}
		if !managed {
			parent[leaf] = value
		}
	}
}
