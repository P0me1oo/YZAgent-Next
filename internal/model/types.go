package model

import (
	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/xhttp"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

type NodeSpec struct {
	HealthCheck      *healthcheck.Config `json:"health_check,omitempty"`
	CertificateRenew string              `json:"certificate_renew,omitempty"`
	// 探测清单独立于核心配置，更新测量目标不重建监听。
	SchedulingTargets []scheduling.Target `json:"-"`
	Balancer          *balancer.Config
	BalancerReceiver  *balancer.ReceiverConfig
	WireGuard         *panel.WireGuardConfig
	Protocol          string
	ListenIP          string
	ServerPort        int
	PortHopping       string
	Network           string
	NetworkSettings   map[string]any
	Routes            []RouteRule
	SourcePolicy      *sourcepolicy.Policy
	// 仅由运行层从来源名单和已校验的地区库生成，不接受面板直接填写网段。
	SourceBlockCIDRs  []string
	SourcePolicyReady bool

	KernelType       string
	KernelLogLevel   string
	CustomOutbounds  []OutboundConfig
	CustomRoutes     []map[string]any
	CustomRouteRules []CustomRouteRule
	PanelManaged     bool `json:"-"`
	CertConfig       *config.CertConfig
	AutoTLS          bool
	Domain           string

	Cipher    string
	Plugin    string
	PluginOpt string
	ServerKey string

	TLS         int
	Flow        string
	Decryption  string
	TLSSettings map[string]any

	Host       string
	ServerName string

	Version      int
	UpMbps       int
	DownMbps     int
	Obfs         string
	ObfsPassword string

	NaiveUsername     string
	CongestionControl string
	PaddingScheme     string
	Transport         string
	TrafficPattern    string

	Multiplex           *MultiplexConfig
	AccessPolicyVersion int
	TrustedProxyIPs     []string
	AcceptProxyProtocol *bool
	AutoFirewall        *bool

	Relay *RelayConfig

	// DeviceIPExclude 只影响设备计数，不参与配置哈希，改名单时不重载内核。
	DeviceIPExclude []string `json:"-"`
}

// 旧面板未下发开关时沿用默认自动管理，显式关闭只影响系统防火墙。
func (n *NodeSpec) ManagesFirewall() bool {
	return n == nil || n.AutoFirewall == nil || *n.AutoFirewall
}

const (
	relayModeEntry   = panel.RelayModeEntry
	relayModeLanding = panel.RelayModeLanding
)

// RelayConfig mirrors panel.RelayConfig in kernel-agnostic form.
type RelayConfig struct {
	Mode       string
	Accounting string

	// Entry-side.
	RouteID         int
	Children        []RelayChild
	BlockedRouteIDs []int

	// Landing-side.
	Protocol    string
	ListenPort  int
	Cipher      string
	Password    string
	EntryNodeID int
	Firewall    *panel.RelayFirewallConfig
	Proxy       *RelayProxyConfig
	WireGuard   *RelayWireGuardConfig
}

type RelayChild struct {
	TrafficBinding int
	NodeID         int
	Tag            string
	RouteID        int
	Protocol       string
	Address        string
	Port           int
	Cipher         string
	Password       string
	Proxy          *RelayProxyConfig
	WireGuard      *RelayWireGuardConfig
}

// LoadKey separates immutable placement counters from legacy logical node counters in the durable report queue.
func (c RelayChild) LoadKey() int {
	if c.TrafficBinding > 0 {
		return -c.TrafficBinding
	}
	return c.NodeID
}

type RelayWireGuardConfig = panel.RelayWireGuardConfig
type RelayWireGuardPeer = panel.RelayWireGuardPeer

func cloneRelayWireGuard(v *RelayWireGuardConfig) *RelayWireGuardConfig {
	if v == nil {
		return nil
	}
	c := *v
	c.Address = append([]string(nil), v.Address...)
	c.AllowedIPs = append([]string(nil), v.AllowedIPs...)
	c.Peers = append([]panel.RelayWireGuardPeer(nil), v.Peers...)
	for i := range c.Peers {
		c.Peers[i].AllowedIPs = append([]string(nil), v.Peers[i].AllowedIPs...)
	}
	return &c
}

type RelayProxyConfig struct {
	UpMbps            int
	DownMbps          int
	ObfsPassword      string
	CongestionControl string
	UDPRelayMode      string
	Transport         string
	TrafficPattern    string
	Plugin            string

	ID              string
	Network         string
	NetworkSettings map[string]any
	TLS             int
	Flow            string
	Encryption      string
	TLSSettings     map[string]any
	RealitySettings map[string]any
	TransportAuth   string
}

func (r *RelayConfig) IsEntry() bool {
	return r != nil && r.Mode == panel.RelayModeEntry
}

func (r *RelayConfig) IsLanding() bool {
	return r != nil && r.Mode == panel.RelayModeLanding
}

// IsRelayEntry reports whether this node hosts internal outbounds for logical nodes.
func (n *NodeSpec) IsRelayEntry() bool {
	return n != nil && n.Relay.IsEntry()
}

// IsRelayLanding reports whether this node only serves the internal transit inbound.
// Such a node has no panel users, so the kernel must stay up with an empty user set.
func (n *NodeSpec) IsRelayLanding() bool {
	return n != nil && n.Relay.IsLanding()
}

// UsesSS2022 判断当前节点的入站或受管中转出站是否依赖 SS2022 时间戳。
func (n *NodeSpec) UsesSS2022() bool {
	if n == nil {
		return false
	}
	protocol := strings.ToLower(strings.TrimSpace(n.Protocol))
	if (protocol == "shadowsocks" || protocol == "ss") && IsRelaySS2022Cipher(n.Cipher) {
		return true
	}
	if n.Relay == nil {
		return false
	}
	if n.Relay.IsLanding() {
		return strings.EqualFold(strings.TrimSpace(n.Relay.Protocol), "shadowsocks") &&
			IsRelaySS2022Cipher(n.Relay.Cipher)
	}
	if !n.Relay.IsEntry() {
		return false
	}
	for _, child := range n.Relay.Children {
		if strings.EqualFold(strings.TrimSpace(child.Protocol), "shadowsocks") &&
			IsRelaySS2022Cipher(child.Cipher) {
			return true
		}
	}
	return false
}

// RelayOutboundTags returns the internal outbound tags in a stable order.
func (n *NodeSpec) RelayOutboundTags() []string {
	if !n.IsRelayEntry() {
		return nil
	}
	tags := make([]string, 0, len(n.Relay.Children))
	for _, child := range n.Relay.Children {
		if child.Tag != "" {
			tags = append(tags, child.Tag)
		}
	}
	return tags
}

// RelayNodeIDByTag maps internal outbound tags back to logical node IDs so the
// entry can report per-landing traffic without re-deriving the tag format.
func (n *NodeSpec) RelayNodeIDByTag() map[string]int {
	if !n.IsRelayEntry() {
		return nil
	}
	out := make(map[string]int, len(n.Relay.Children))
	for _, child := range n.Relay.Children {
		if child.Tag != "" && child.NodeID > 0 {
			out[child.Tag] = child.NodeID
		}
	}
	return out
}

type OutboundConfig struct {
	Tag      string
	Protocol string
	Settings map[string]any
	ProxyTag string
}

type RouteRule struct {
	ID          int
	Match       []string
	Action      string
	ActionValue string
	// 附加条件与目标地址同时满足才命中，规则见 PanelRouteConditions。
	// 未设置时不参与序列化，已有路由的配置哈希保持不变。
	Protocols []string `json:",omitempty"`
	Ports     []string `json:",omitempty"`
	Networks  []string `json:",omitempty"`
}

type MultiplexConfig struct {
	Enabled        bool
	Protocol       string
	MaxConnections int
	MinStreams     int
	MaxStreams     int
	Padding        bool
	Brutal         *BrutalConfig
}

type BrutalConfig struct {
	Enabled  bool
	UpMbps   int
	DownMbps int
}

type UserSpec struct {
	AutoSpeedLimit *autospeed.Rule `json:"auto_speed_limit,omitempty"`
	WireGuard      *panel.WireGuardPeer
	ID             int
	UUID           string
	SpeedLimit     int
	DeviceLimit    int
	// ConnLimit 是并发连接数上限，ConnRateLimit 是每秒新建连接数上限，0 都表示不限制。
	ConnLimit     int
	ConnRateLimit int
	RelayRoutes   []int
}

func (n *NodeSpec) GetProxyProtocol() bool {
	if n == nil {
		return false
	}
	if n.AcceptProxyProtocol != nil {
		return *n.AcceptProxyProtocol
	}
	value, _ := n.NetworkSettings["acceptProxyProtocol"].(bool)
	return value
}

// ProxyProtocolSetting 将新旧配置统一为布尔开关，缺失按关闭处理。
func (n *NodeSpec) ProxyProtocolSetting() *bool {
	value := n.GetProxyProtocol()
	return &value
}

func (n *NodeSpec) UsesXHTTP3() bool { return xhttp.IsH3(n.Network, n.TLS, n.TLSSettings) }

func (n *NodeSpec) SupportsProxyProtocol() bool {
	if n.UsesXHTTP3() {
		return false
	}
	switch n.Protocol {
	case "shadowsocks", "vmess", "vless", "trojan", "anytls", "socks", "http", "naive":
	default:
		return false
	}
	switch strings.ToLower(n.Network) {
	case "kcp", "mkcp", "quic", "hysteria", "hysteria2":
		return false
	}
	return true
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneMapSlice(src []map[string]any) []map[string]any {
	if len(src) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(src))
	for _, item := range src {
		out = append(out, cloneAnyMap(item))
	}
	return out
}

func cloneStringSlice(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}
