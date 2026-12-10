package model

import (
	"fmt"
	"math"
	"net/netip"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/xhttp"
)

func ValidateNodeSpec(n *NodeSpec, kcfg KernelConfig) error {
	if n == nil {
		return nil
	}
	if err := validateAccessPolicy(n); err != nil {
		return err
	}
	if n.AccessPolicyVersion == 1 && len(n.Routes) > 0 {
		if len(n.CustomRoutes)+len(n.CustomRouteRules)+len(kcfg.CustomRoute) > 0 {
			return fmt.Errorf("Next 服务端路由不能与优先执行的本地自定义路由混用")
		}
		if err := validateNextLocalRoutes(kcfg.CustomConfig); err != nil {
			return err
		}
	}
	if n.Protocol == "balancer" && (n.Balancer == nil || n.Balancer.Network != "tcp") {
		return fmt.Errorf("调度入口只支持 TCP 前置池")
	}
	if n.BalancerReceiver != nil {
		network := strings.ToLower(strings.TrimSpace(n.Network))
		if n.Protocol != "vless" || n.TLS != 2 || (network != "" && network != "tcp" && network != "raw") || len(n.BalancerReceiver.TrustedAddresses) == 0 {
			return fmt.Errorf("池成员必须使用 Reality 并指定可信调度入口")
		}
		for _, value := range n.BalancerReceiver.TrustedAddresses {
			if address, err := netip.ParseAddr(value); err != nil || address.IsUnspecified() {
				return fmt.Errorf("可信调度入口必须是具体 IP 地址")
			}
		}
	}
	if n.AcceptProxyProtocol != nil && *n.AcceptProxyProtocol && !n.SupportsProxyProtocol() {
		return fmt.Errorf("当前协议或传输不支持接收 TCP PROXY 协议")
	}
	if err := n.SourcePolicy.Validate(); err != nil {
		return err
	}
	if n.SourcePolicy.Enabled() && n.IsRelayLanding() && n.Relay.Protocol == "wireguard" {
		return fmt.Errorf("WireGuard 中转落地请在前置入口设置来源限制")
	}
	if err := ValidateDirectWireGuard(n); err != nil {
		return err
	}
	if strings.TrimSpace(n.PortHopping) != "" {
		if n.Protocol != "hysteria" || n.Version != 2 || n.IsRelayLanding() {
			return fmt.Errorf("端口跳跃只支持 Hysteria2 普通节点或中转入口")
		}
		if _, err := ParsePortRanges(n.PortHopping); err != nil {
			return fmt.Errorf("port_hopping: %w", err)
		}
	}

	effectiveKernelType := strings.TrimSpace(kcfg.Type)
	if effectiveKernelType == "" {
		effectiveKernelType = strings.TrimSpace(n.KernelType)
	}
	kernelType, err := normalizeKernelType(effectiveKernelType)
	if err != nil {
		return fmt.Errorf("normalize kernel type: %w", err)
	}
	protocol := n.Protocol
	if n.IsRelayLanding() {
		protocol = n.Relay.Protocol
	}
	if strings.EqualFold(strings.TrimSpace(protocol), "hysteria") && n.Version == 2 && n.Obfs == "salamander" && len(n.ObfsPassword) < 4 &&
		(kernelType == "xray" || n.IsRelayEntry() || n.IsRelayLanding()) {
		return fmt.Errorf("salamander password must contain at least 4 bytes")
	}
	if err := n.Multiplex.validate(kernelType, protocol, n.Network); err != nil {
		return err
	}

	additionalOutboundSources, err := collectAdditionalOutboundTagSources(kcfg.CustomConfig, kcfg.CustomOutbound)
	if err != nil {
		return fmt.Errorf("collect additional outbound tags: %w", err)
	}
	if err := validateOutboundTagCollisions(n.CustomOutbounds, additionalOutboundSources); err != nil {
		return fmt.Errorf("validate outbound tags: %w", err)
	}
	additionalTags := additionalTagNames(additionalOutboundSources)
	availableTags := buildAvailableOutboundTags(n.CustomOutbounds, additionalTags)
	if err := ValidateCustomOutboundsForKernel(n.CustomOutbounds, kernelType, additionalTags); err != nil {
		return fmt.Errorf("validate custom outbounds: %w", err)
	}
	if err := validatePanelRouteTargets(n, additionalTags); err != nil {
		return err
	}
	if err := ValidateCustomRouteRules(n.CustomRouteRules, kernelType, availableTags); err != nil {
		return fmt.Errorf("validate custom route rules: %w", err)
	}
	if err := validateXHTTPNode(n); err != nil {
		return err
	}
	if n.Plugin != "" {
		supported := n.Protocol == "shadowsocks" && kernelType == "xray" && n.Plugin == "v2ray-plugin"
		if !supported || n.Network != "ws" || n.PluginOpt != "mode=websocket;mux=0" {
			return fmt.Errorf("SS 插件需要 Xray、v2ray-plugin、WebSocket 传输及 mode=websocket;mux=0")
		}
	}
	if err := n.validateTransport(kernelType); err != nil {
		return err
	}
	if err := validateRelay(n, kernelType, availableTags); err != nil {
		return fmt.Errorf("validate relay: %w", err)
	}
	return nil
}

func (m *MultiplexConfig) validate(core, protocol, network string) error {
	if m == nil || !m.Enabled {
		return nil
	}
	if core != "singbox" {
		return fmt.Errorf("连接多路复用需要 sing-box 内核")
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	switch protocol {
	case "vless", "vmess", "trojan", "shadowsocks":
	default:
		return fmt.Errorf("协议 %s 不支持连接多路复用", protocol)
	}
	if b := m.Brutal; b != nil && b.Enabled {
		network, _ = NormalizeRelayVLESSNetwork(network)
		if protocol != "shadowsocks" && (network == "http" || network == "grpc" || network == "quic") {
			return fmt.Errorf("TCP Brutal 无法用于 gRPC、HTTP/2 或 V2Ray QUIC 传输")
		}
		if b.UpMbps < 1 || b.DownMbps < 1 || b.UpMbps > 1000000 || b.DownMbps > 1000000 {
			return fmt.Errorf("TCP Brutal 上行和下行带宽均须在 1–1000000 Mbps 之间")
		}
	}
	return nil
}

func (child *RelayChild) validateMultiplex(core string) error {
	m := child.Multiplex
	if m == nil || !m.Enabled {
		return nil
	}
	network := ""
	if child.Proxy != nil {
		network = child.Proxy.Network
	}
	if err := m.MultiplexConfig.validate(core, child.Protocol, network); err != nil {
		return err
	}
	switch m.Protocol {
	case "", "h2mux", "smux", "yamux":
	default:
		return fmt.Errorf("无效的复用协议 %q", m.Protocol)
	}
	for _, count := range [...]int{m.MaxConnections, m.MinStreams, m.MaxStreams} {
		if count < 0 || count > math.MaxInt32 {
			return fmt.Errorf("复用连接数和流数须在 0–2147483647 之间")
		}
	}
	if m.MaxStreams > 0 && (m.MaxConnections > 0 || m.MinStreams > 0) {
		return fmt.Errorf("最大流数不能与最大连接数或最小流数同时设置")
	}
	return nil
}

// singboxUnsupportedTransports lists transport types that sing-box does not support.
var singboxUnsupportedTransports = map[string]bool{
	"xhttp": true,
}

func (n *NodeSpec) validateTransport(kernelType string) error {
	network := strings.ToLower(strings.TrimSpace(n.Network))
	if kernelType == "singbox" && singboxUnsupportedTransports[network] {
		return fmt.Errorf("transport %q is not supported by sing-box kernel; use xray kernel instead", network)
	}
	if n.IsRelayLanding() || n.IsRelayEntry() || (n.Protocol != "vless" && n.Protocol != "vmess" && n.Protocol != "trojan") {
		return nil
	}
	switch network {
	case "quic":
		if kernelType != "singbox" || n.TLS != 1 {
			return fmt.Errorf("V2Ray QUIC 传输需要 sing-box 和 TLS")
		}
	case "kcp", "mkcp":
		if kernelType != "xray" || n.TLS == 2 {
			return fmt.Errorf("mKCP 传输需要 Xray，安全类型支持无或 TLS")
		}
	case "hysteria":
		auth, _ := n.NetworkSettings["auth"].(string)
		if kernelType != "xray" || n.TLS != 1 || strings.TrimSpace(auth) == "" {
			return fmt.Errorf("Hysteria 传输需要 Xray、TLS 和传输密码")
		}
	}
	return nil
}

// ResolveKernelForTransport returns the kernel type required by the given
// transport. If the configured kernel cannot handle the transport, it returns
// the kernel that can. Otherwise it returns configuredKernel unchanged.
// This is used in machine mode to auto-switch kernel per node.
func ResolveKernelForTransport(network, configuredKernel string) string {
	net := strings.ToLower(strings.TrimSpace(network))
	if configuredKernel == "singbox" && singboxUnsupportedTransports[net] {
		return "xray"
	}
	return configuredKernel
}

func normalizeKernelType(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "singbox", "sing-box":
		return "singbox", nil
	case "xray":
		return "xray", nil
	default:
		return "", fmt.Errorf("unsupported kernel type %q", value)
	}
}

// NormalizeKernelType exposes the canonical kernel names to orchestration code.
func NormalizeKernelType(value string) (string, error) {
	return normalizeKernelType(value)
}

func buildAvailableOutboundTags(structured []OutboundConfig, rawTags []string) map[string]struct{} {
	available := map[string]struct{}{
		"direct": {},
		"block":  {},
	}
	for _, outbound := range structured {
		tag := strings.ToLower(strings.TrimSpace(outbound.Tag))
		if tag != "" {
			available[tag] = struct{}{}
		}
	}
	for _, tag := range rawTags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag != "" {
			available[tag] = struct{}{}
		}
	}
	return available
}

func validateXHTTPNode(n *NodeSpec) error {
	if xhttp.Is(n.Network) {
		if err := xhttp.Validate(n.NetworkSettings); err != nil {
			return fmt.Errorf("xhttp: %w", err)
		}
		if n.Protocol == "vless" && n.Flow == "xtls-rprx-vision" && (n.Decryption == "" || n.Decryption == "none") {
			return fmt.Errorf("XHTTP Vision requires VLESS Encryption; use empty flow otherwise")
		}
		if alpn := xhttp.ALPN(n.TLSSettings); len(alpn) > 0 {
			for _, p := range alpn {
				if p != "h2" && p != "http/1.1" && p != "h3" {
					return fmt.Errorf("unsupported XHTTP ALPN")
				}
			}
			if containsH3(alpn) && (n.TLS != 1 || len(alpn) != 1) {
				return fmt.Errorf("XHTTP h3 requires TLS and a single h3 ALPN")
			}
		}
	}
	if n.Relay != nil {
		for _, child := range n.Relay.Children {
			v := child.Proxy
			if v != nil && xhttp.Is(v.Network) {
				if err := xhttp.Validate(v.NetworkSettings); err != nil {
					return fmt.Errorf("relay xhttp: %w", err)
				}
				if v.Flow == "xtls-rprx-vision" && (v.Encryption == "" || v.Encryption == "none") {
					return fmt.Errorf("relay XHTTP Vision requires VLESS Encryption")
				}
			}
		}
	}
	return nil
}

func containsH3(values []string) bool {
	for _, v := range values {
		if v == "h3" {
			return true
		}
	}
	return false
}
