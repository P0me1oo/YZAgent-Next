package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
	"github.com/P0me1oo/YZ-Agent/internal/xhttp"
	"gopkg.in/yaml.v3"
)

const (
	// RelayModeEntry marks the node clients actually connect to. It keeps its own
	// client inbound and gains one internal outbound per logical node.
	RelayModeEntry = "entry"
	// RelayModeLanding marks a landing node. It only serves the internal inbound
	// used by the entry server and never receives panel users.
	RelayModeLanding = "landing"

	relayModeEntry   = RelayModeEntry
	relayModeLanding = RelayModeLanding

	DefaultRealityMinClientVer = "0.0.0"
)

func ValidateRealityMinClientVer(v string) error {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return fmt.Errorf("must be three numeric segments like %s, got %q", DefaultRealityMinClientVer, v)
	}
	for _, part := range parts {
		if _, err := strconv.ParseUint(part, 10, 8); err != nil {
			return fmt.Errorf("segment %q must be a number in 0-255", part)
		}
	}
	return nil
}

type KernelConfig struct {
	LogScope            string           `json:"-" yaml:"-"`
	LogNodeID           int              `json:"-" yaml:"-"`
	Type                string           `json:"type,omitempty" yaml:"type,omitempty"`
	ConfigDir           string           `json:"config_dir,omitempty" yaml:"config_dir,omitempty"`
	LogLevel            string           `json:"log_level,omitempty" yaml:"log_level,omitempty"`
	GeoDataDir          string           `json:"geo_data_dir,omitempty" yaml:"geo_data_dir,omitempty"`
	CustomOutbound      []map[string]any `json:"custom_outbound,omitempty" yaml:"custom_outbound,omitempty"`
	CustomRoute         []map[string]any `json:"custom_route,omitempty" yaml:"custom_route,omitempty"`
	CustomConfig        string           `json:"custom_config,omitempty" yaml:"custom_config,omitempty"`
	RealityMinClientVer string           `json:"reality_min_client_ver,omitempty" yaml:"reality_min_client_ver,omitempty"`
}

func (k KernelConfig) RealityMinClientVersion() string {
	v := strings.TrimSpace(k.RealityMinClientVer)
	if v == "" || ValidateRealityMinClientVer(v) != nil {
		return DefaultRealityMinClientVer
	}
	return v
}

type CertConfig struct {
	RestrictFilesToCertDir bool              `json:"-" yaml:"-"`
	CertMode               string            `json:"cert_mode,omitempty" yaml:"cert_mode,omitempty"`
	Domain                 string            `json:"domain,omitempty" yaml:"domain,omitempty"`
	Email                  string            `json:"email,omitempty" yaml:"email,omitempty"`
	DNSProvider            string            `json:"dns_provider,omitempty" yaml:"dns_provider,omitempty"`
	DNSEnv                 map[string]string `json:"dns_env,omitempty" yaml:"dns_env,omitempty"`
	HTTPPort               int               `json:"http_port,omitempty" yaml:"http_port,omitempty"`
	CertDir                string            `json:"-" yaml:"cert_dir,omitempty"`
	CertFile               string            `json:"cert_file,omitempty" yaml:"cert_file,omitempty"`
	KeyFile                string            `json:"key_file,omitempty" yaml:"key_file,omitempty"`
	CertContent            string            `json:"cert_content,omitempty" yaml:"cert_content,omitempty"`
	KeyContent             string            `json:"key_content,omitempty" yaml:"key_content,omitempty"`
}

type HealthProbeIdentity struct {
	UUID        string         `json:"uuid" yaml:"uuid"`
	WireGuard   *WireGuardPeer `json:"wireguard,omitempty" yaml:"wireguard,omitempty"`
	RelayRoutes []int          `json:"relay_routes,omitempty" yaml:"relay_routes,omitempty"`
}

type HealthCheckConfig struct {
	Identity         *HealthProbeIdentity      `json:"identity,omitempty" yaml:"identity,omitempty"`
	Clients          map[string]map[string]any `json:"clients,omitempty" yaml:"clients,omitempty"`
	Forwarding       map[string]any            `json:"forwarding,omitempty" yaml:"forwarding,omitempty"`
	ForwardingSource string                    `json:"forwarding_source,omitempty" yaml:"forwarding_source,omitempty"`
	ForwardingError  string                    `json:"forwarding_error,omitempty" yaml:"forwarding_error,omitempty"`
	Generation       string                    `json:"generation,omitempty" yaml:"generation,omitempty"`
	Enabled          bool                      `json:"enabled" yaml:"enabled"`
	URL              string                    `json:"url" yaml:"url"`
	Interval         int                       `json:"interval" yaml:"interval"`
	Request          string                    `json:"request,omitempty" yaml:"request,omitempty"`
}

// WireGuardConfig 保存普通 WG 节点的服务端身份，用户列表只携带客户端公钥。
type WireGuardConfig struct {
	PrivateKey string   `json:"private_key" yaml:"private_key"`
	Address    []string `json:"address" yaml:"address"`
	MTU        int      `json:"mtu" yaml:"mtu"`
}

type WireGuardPeer struct {
	PublicKey string   `json:"public_key" yaml:"public_key"`
	Address   []string `json:"address" yaml:"address"`
	ExpiresAt int64    `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
}

// RelayFirewallConfig 仅 version=1 启用新策略，旧面板字段保持兼容。
type RelayFirewallConfig struct {
	Version    int      `json:"version,omitempty" yaml:"version,omitempty"`
	ValidUntil int64    `json:"valid_until,omitempty" yaml:"valid_until,omitempty"`
	Status     string   `json:"status" yaml:"status"`
	Sources    []string `json:"sources" yaml:"sources"`
	Message    string   `json:"message" yaml:"message"`
}

// RelayWireGuardConfig 仅包含本端私钥、对端公钥和用户态隧道参数。
type RelayWireGuardConfig struct {
	Transport     string               `json:"transport,omitempty" yaml:"transport,omitempty"`
	Peers         []RelayWireGuardPeer `json:"peers,omitempty" yaml:"peers,omitempty"`
	PrivateKey    string               `json:"private_key" yaml:"private_key"`
	PeerPublicKey string               `json:"peer_public_key" yaml:"peer_public_key"`
	Address       []string             `json:"address" yaml:"address"`
	AllowedIPs    []string             `json:"allowed_ips" yaml:"allowed_ips"`
	MTU           int                  `json:"mtu" yaml:"mtu"`
	Keepalive     int                  `json:"keepalive" yaml:"keepalive"`
}

type RelayWireGuardPeer struct {
	PublicKey  string   `json:"public_key" yaml:"public_key"`
	AllowedIPs []string `json:"allowed_ips" yaml:"allowed_ips"`
}

type NodeSpec struct {
	RateVersion      string             `json:"rate_version,omitempty" yaml:"-"`
	HealthCheck      *HealthCheckConfig `json:"health_check,omitempty" yaml:"health_check,omitempty"`
	CertificateRenew string             `json:"certificate_renew,omitempty" yaml:"certificate_renew,omitempty"`
	// 探测清单独立于核心配置，更新测量目标不重建监听。
	SchedulingTargets []scheduling.Target      `json:"scheduling_targets,omitempty" yaml:"scheduling_targets,omitempty"`
	Balancer          *balancer.Config         `json:"balancer,omitempty" yaml:"balancer,omitempty"`
	BalancerReceiver  *balancer.ReceiverConfig `json:"balancer_receiver,omitempty" yaml:"balancer_receiver,omitempty"`
	WireGuard         *WireGuardConfig         `json:"wireguard,omitempty" yaml:"wireguard,omitempty"`
	Protocol          string                   `json:"protocol" yaml:"protocol"`
	ProtocolOptions   map[string]any           `json:"protocol_options,omitempty" yaml:"-"`
	ListenIP          string                   `json:"listen_ip,omitempty" yaml:"listen_ip,omitempty"`
	ServerPort        int                      `json:"server_port" yaml:"server_port"`
	PortHopping       string                   `json:"port_hopping,omitempty" yaml:"port_hopping,omitempty"`
	Network           string                   `json:"network,omitempty" yaml:"network,omitempty"`
	NetworkSettings   map[string]any           `json:"networkSettings,omitempty" yaml:"network_settings,omitempty"`
	Routes            []RouteRule              `json:"routes,omitempty" yaml:"routes,omitempty"`
	SourcePolicy      *sourcepolicy.Policy     `json:"source_policy,omitempty" yaml:"source_policy,omitempty"`
	// 仅由运行层从来源名单和已校验的地区库生成，不接受面板或配置文件直接填写网段。
	SourceBlockCIDRs  []string `json:"source_block_cidrs,omitempty" yaml:"-"`
	SourcePolicyReady bool     `json:"source_policy_ready,omitempty" yaml:"-"`

	KernelType       string            `json:"kernel_type,omitempty" yaml:"kernel_type,omitempty"`
	KernelLogLevel   string            `json:"kernel_log_level,omitempty" yaml:"kernel_log_level,omitempty"`
	CustomOutbounds  []OutboundConfig  `json:"custom_outbounds,omitempty" yaml:"custom_outbounds,omitempty"`
	CustomRoutes     []map[string]any  `json:"custom_routes,omitempty" yaml:"custom_routes,omitempty"`
	CustomRouteRules []CustomRouteRule `json:"custom_route_rules,omitempty" yaml:"custom_route_rules,omitempty"`
	PanelManaged     bool              `json:"-" yaml:"-"`
	CertConfig       *CertConfig       `json:"cert_config,omitempty" yaml:"cert_config,omitempty"`

	Cipher    string `json:"cipher,omitempty" yaml:"cipher,omitempty"`
	Plugin    string `json:"plugin,omitempty" yaml:"plugin,omitempty"`
	PluginOpt string `json:"plugin_opts,omitempty" yaml:"plugin_opts,omitempty"`
	ServerKey string `json:"server_key,omitempty" yaml:"server_key,omitempty"`

	TLS         int            `json:"tls,omitempty" yaml:"tls,omitempty"`
	Flow        string         `json:"flow,omitempty" yaml:"flow,omitempty"`
	Decryption  string         `json:"decryption,omitempty" yaml:"decryption,omitempty"`
	TLSSettings map[string]any `json:"tls_settings,omitempty" yaml:"tls_settings,omitempty"`

	Host       string `json:"host,omitempty" yaml:"host,omitempty"`
	ServerName string `json:"server_name,omitempty" yaml:"server_name,omitempty"`

	Version      int    `json:"version,omitempty" yaml:"version,omitempty"`
	UpMbps       int    `json:"up_mbps,omitempty" yaml:"up_mbps,omitempty"`
	DownMbps     int    `json:"down_mbps,omitempty" yaml:"down_mbps,omitempty"`
	Obfs         string `json:"obfs,omitempty" yaml:"obfs,omitempty"`
	ObfsPassword string `json:"obfs-password,omitempty" yaml:"obfs_password,omitempty"`

	CongestionControl string `json:"congestion_control,omitempty" yaml:"congestion_control,omitempty"`
	PaddingScheme     string `json:"padding_scheme,omitempty" yaml:"padding_scheme,omitempty"`
	Transport         string `json:"transport,omitempty" yaml:"transport,omitempty"`
	TrafficPattern    string `json:"traffic_pattern,omitempty" yaml:"traffic_pattern,omitempty"`

	Multiplex           *MultiplexConfig `json:"multiplex,omitempty" yaml:"multiplex,omitempty"`
	AccessPolicyVersion int              `json:"access_policy_version,omitempty" yaml:"access_policy_version,omitempty"`
	TrustedProxyIPs     []string         `json:"trusted_proxy_ips,omitempty" yaml:"trusted_proxy_ips,omitempty"`
	AcceptProxyProtocol *bool            `json:"accept_proxy_protocol,omitempty" yaml:"accept_proxy_protocol,omitempty"`
	AutoFirewall        *bool            `json:"auto_firewall,omitempty" yaml:"auto_firewall,omitempty"`

	Relay *RelayConfig `json:"relay,omitempty" yaml:"relay,omitempty"`
}

type paddingSchemeValue string

func (p *paddingSchemeValue) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*p = ""
		return nil
	}
	var str string
	if err := json.Unmarshal(trimmed, &str); err == nil {
		*p = paddingSchemeValue(str)
		return nil
	}
	var arr []string
	if err := json.Unmarshal(trimmed, &arr); err == nil {
		*p = paddingSchemeValue(strings.Join(arr, "\n"))
		return nil
	}
	return fmt.Errorf("padding_scheme: expected string or []string, got %s", string(data))
}

func (p *paddingSchemeValue) UnmarshalYAML(value *yaml.Node) error {
	var str string
	if err := value.Decode(&str); err == nil {
		*p = paddingSchemeValue(str)
		return nil
	}
	var arr []string
	if err := value.Decode(&arr); err == nil {
		*p = paddingSchemeValue(strings.Join(arr, "\n"))
		return nil
	}
	return fmt.Errorf("padding_scheme: expected string or []string")
}

func (n *NodeSpec) UnmarshalJSON(data []byte) error {
	type nodeAlias NodeSpec
	aux := struct {
		*nodeAlias
		PaddingScheme   paddingSchemeValue `json:"padding_scheme"`
		ProtocolOptions map[string]any     `json:"protocol_options"`
	}{
		nodeAlias: (*nodeAlias)(n),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if err := validateProtocolOptions(aux.ProtocolOptions); err != nil {
		return err
	}
	n.ProtocolOptions = aux.ProtocolOptions
	n.PaddingScheme = string(aux.PaddingScheme)
	n.Flow = normalizeVLESSFlow(n.Flow)
	n.SourceBlockCIDRs = nil
	n.SourcePolicyReady = false
	return nil
}

func (n *NodeSpec) UnmarshalYAML(value *yaml.Node) error {
	type nodeAlias NodeSpec
	target := value
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			if value.Content[i].Value == "padding_scheme" && value.Content[i+1].Kind == yaml.SequenceNode {
				var arr []string
				if err := value.Content[i+1].Decode(&arr); err != nil {
					return err
				}
				cloned := *value
				cloned.Content = append([]*yaml.Node(nil), value.Content...)
				cloned.Content[i+1] = &yaml.Node{
					Kind:  yaml.ScalarNode,
					Tag:   "!!str",
					Value: strings.Join(arr, "\n"),
				}
				target = &cloned
				break
			}
		}
	}
	var raw nodeAlias
	if err := target.Decode(&raw); err != nil {
		return err
	}
	raw.Flow = normalizeVLESSFlow(raw.Flow)
	raw.SourceBlockCIDRs = nil
	raw.SourcePolicyReady = false
	*n = NodeSpec(raw)
	return nil
}

// 旧面板未下发开关时沿用默认自动管理，显式关闭只影响系统防火墙。
func (n *NodeSpec) ManagesFirewall() bool {
	return n == nil || n.AutoFirewall == nil || *n.AutoFirewall
}

type RelayConfig struct {
	Mode       string `json:"mode" yaml:"mode"`
	Accounting string `json:"accounting,omitempty" yaml:"accounting,omitempty"`

	// Entry-side.
	RouteID         int          `json:"route_id,omitempty" yaml:"route_id,omitempty"`
	Children        []RelayChild `json:"children,omitempty" yaml:"children,omitempty"`
	BlockedRouteIDs []int        `json:"blocked_route_ids,omitempty" yaml:"blocked_route_ids,omitempty"`

	// Landing-side.
	Protocol    string                `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	ListenPort  int                   `json:"listen_port,omitempty" yaml:"listen_port,omitempty"`
	Cipher      string                `json:"cipher,omitempty" yaml:"cipher,omitempty"`
	Password    string                `json:"password,omitempty" yaml:"password,omitempty"`
	EntryNodeID int                   `json:"entry_node_id,omitempty" yaml:"entry_node_id,omitempty"`
	Firewall    *RelayFirewallConfig  `json:"firewall,omitempty" yaml:"firewall,omitempty"`
	Proxy       *RelayProxyConfig     `json:"proxy,omitempty" yaml:"proxy,omitempty"`
	WireGuard   *RelayWireGuardConfig `json:"wireguard,omitempty" yaml:"wireguard,omitempty"`
}

type RelayChild struct {
	TrafficBinding int                   `json:"traffic_binding,omitempty" yaml:"traffic_binding,omitempty"`
	NodeID         int                   `json:"node_id" yaml:"node_id"`
	Tag            string                `json:"tag" yaml:"tag"`
	RouteID        int                   `json:"route_id" yaml:"route_id"`
	Protocol       string                `json:"protocol" yaml:"protocol"`
	Address        string                `json:"address" yaml:"address"`
	Port           int                   `json:"port" yaml:"port"`
	Cipher         string                `json:"cipher" yaml:"cipher"`
	Password       string                `json:"password" yaml:"password"`
	Proxy          *RelayProxyConfig     `json:"proxy,omitempty" yaml:"proxy,omitempty"`
	WireGuard      *RelayWireGuardConfig `json:"wireguard,omitempty" yaml:"wireguard,omitempty"`

	Multiplex *OutboundMultiplexConfig `json:"multiplex,omitempty" yaml:"multiplex,omitempty"`
}

// LoadKey separates immutable placement counters from legacy logical node counters in the durable report queue.
func (c RelayChild) LoadKey() int {
	if c.TrafficBinding > 0 {
		return -c.TrafficBinding
	}
	return c.NodeID
}

func cloneRelayWireGuard(v *RelayWireGuardConfig) *RelayWireGuardConfig {
	if v == nil {
		return nil
	}
	c := *v
	if v.Address != nil {
		c.Address = append([]string{}, v.Address...)
	}
	if v.AllowedIPs != nil {
		c.AllowedIPs = append([]string{}, v.AllowedIPs...)
	}
	if v.Peers != nil {
		c.Peers = append([]RelayWireGuardPeer{}, v.Peers...)
		for i := range c.Peers {
			if v.Peers[i].AllowedIPs != nil {
				c.Peers[i].AllowedIPs = append([]string{}, v.Peers[i].AllowedIPs...)
			}
		}
	}
	return &c
}

type RelayProxyConfig struct {
	UpMbps            int    `json:"up_mbps,omitempty" yaml:"up_mbps,omitempty"`
	DownMbps          int    `json:"down_mbps,omitempty" yaml:"down_mbps,omitempty"`
	ObfsPassword      string `json:"obfs_password,omitempty" yaml:"obfs_password,omitempty"`
	CongestionControl string `json:"congestion_control,omitempty" yaml:"congestion_control,omitempty"`
	UDPRelayMode      string `json:"udp_relay_mode,omitempty" yaml:"udp_relay_mode,omitempty"`
	Transport         string `json:"transport,omitempty" yaml:"transport,omitempty"`
	TrafficPattern    string `json:"traffic_pattern,omitempty" yaml:"traffic_pattern,omitempty"`
	Plugin            string `json:"plugin,omitempty" yaml:"plugin,omitempty"`

	ID              string         `json:"id,omitempty" yaml:"id,omitempty"`
	Network         string         `json:"network,omitempty" yaml:"network,omitempty"`
	NetworkSettings map[string]any `json:"network_settings,omitempty" yaml:"network_settings,omitempty"`
	TLS             int            `json:"tls,omitempty" yaml:"tls,omitempty"`
	Flow            string         `json:"flow,omitempty" yaml:"flow,omitempty"`
	Encryption      string         `json:"encryption,omitempty" yaml:"encryption,omitempty"`
	TLSSettings     map[string]any `json:"tls_settings,omitempty" yaml:"tls_settings,omitempty"`
	RealitySettings map[string]any `json:"reality_settings,omitempty" yaml:"reality_settings,omitempty"`
	TransportAuth   string         `json:"transport_auth,omitempty" yaml:"transport_auth,omitempty"`
}

func (p *RelayProxyConfig) UnmarshalJSON(data []byte) error {
	type alias RelayProxyConfig
	if err := json.Unmarshal(data, (*alias)(p)); err != nil {
		return err
	}
	p.Flow = normalizeVLESSFlow(p.Flow)
	return nil
}

func (p *RelayProxyConfig) UnmarshalYAML(value *yaml.Node) error {
	type alias RelayProxyConfig
	var raw alias
	if err := value.Decode(&raw); err != nil {
		return err
	}
	raw.Flow = normalizeVLESSFlow(raw.Flow)
	*p = RelayProxyConfig(raw)
	return nil
}

func (r *RelayConfig) IsEntry() bool {
	return r != nil && r.Mode == RelayModeEntry
}

func (r *RelayConfig) IsLanding() bool {
	return r != nil && r.Mode == RelayModeLanding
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
	Tag      string         `json:"tag" yaml:"tag"`
	Protocol string         `json:"protocol" yaml:"protocol"`
	Settings map[string]any `json:"settings,omitempty" yaml:"settings,omitempty"`
	ProxyTag string         `json:"proxy_tag,omitempty" yaml:"proxy_tag,omitempty"`
}

type RouteRule struct {
	ID          int      `json:"id" yaml:"id,omitempty"`
	Match       []string `json:"match" yaml:"match,omitempty"`
	Action      string   `json:"action" yaml:"action,omitempty"`
	ActionValue string   `json:"action_value,omitempty" yaml:"action_value,omitempty"`
	// 附加条件与目标地址同时满足才命中，规则见 PanelRouteConditions。
	// 未设置时不参与序列化，已有路由的配置哈希保持不变。
	Protocols []string `json:"protocols,omitempty" yaml:"protocols,omitempty"`
	Ports     []string `json:"ports,omitempty" yaml:"ports,omitempty"`
	Networks  []string `json:"networks,omitempty" yaml:"networks,omitempty"`
}

type wireRouteRule struct {
	ID          int      `json:"id" yaml:"id"`
	Match       []string `json:"match" yaml:"match"`
	Action      string   `json:"action" yaml:"action"`
	ActionValue string   `json:"action_value" yaml:"action_value"`
	Protocols   []string `json:"protocols" yaml:"protocols"`
	Ports       []string `json:"ports" yaml:"ports"`
	Networks    []string `json:"networks" yaml:"networks"`
	Protocol    []string `json:"protocol" yaml:"protocol"`
	Port        string   `json:"port" yaml:"port"`
	Network     string   `json:"network" yaml:"network"`
}

func (w wireRouteRule) toRouteRule() RouteRule {
	protocols := cloneStringSlice(w.Protocols)
	if len(protocols) == 0 && len(w.Protocol) > 0 {
		protocols = cloneStringSlice(w.Protocol)
	}
	ports := cloneStringSlice(w.Ports)
	if len(ports) == 0 && w.Port != "" {
		ports = splitRouteList(w.Port)
	}
	networks := cloneStringSlice(w.Networks)
	if len(networks) == 0 && w.Network != "" {
		networks = splitRouteList(w.Network)
	}
	return RouteRule{
		ID:          w.ID,
		Match:       cloneStringSlice(w.Match),
		Action:      w.Action,
		ActionValue: w.ActionValue,
		Protocols:   protocols,
		Ports:       ports,
		Networks:    networks,
	}
}

func (r *RouteRule) UnmarshalJSON(data []byte) error {
	var raw wireRouteRule
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = raw.toRouteRule()
	return nil
}

func (r *RouteRule) UnmarshalYAML(value *yaml.Node) error {
	var raw wireRouteRule
	if err := value.Decode(&raw); err != nil {
		return err
	}
	*r = raw.toRouteRule()
	return nil
}

type MultiplexConfig struct {
	Enabled bool          `json:"enabled" yaml:"enabled"`
	Padding bool          `json:"padding,omitempty" yaml:"padding,omitempty"`
	Brutal  *BrutalConfig `json:"brutal,omitempty" yaml:"brutal,omitempty"`
}

type OutboundMultiplexConfig struct {
	MultiplexConfig `yaml:",inline"`
	Protocol        string `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	MaxConnections  int    `json:"max_connections,omitempty" yaml:"max_connections,omitempty"`
	MinStreams      int    `json:"min_streams,omitempty" yaml:"min_streams,omitempty"`
	MaxStreams      int    `json:"max_streams,omitempty" yaml:"max_streams,omitempty"`
}

type BrutalConfig struct {
	Enabled  bool `json:"enabled" yaml:"enabled"`
	UpMbps   int  `json:"up_mbps,omitempty" yaml:"up_mbps,omitempty"`
	DownMbps int  `json:"down_mbps,omitempty" yaml:"down_mbps,omitempty"`
}

type UserSpec struct {
	AutoSpeedLimit *autospeed.Rule `json:"auto_speed_limit,omitempty" yaml:"auto_speed_limit,omitempty"`
	WireGuard      *WireGuardPeer  `json:"wireguard,omitempty" yaml:"wireguard,omitempty"`
	ID             int             `json:"id" yaml:"id"`
	UUID           string          `json:"uuid" yaml:"uuid"`
	SpeedLimit     int             `json:"speed_limit,omitempty" yaml:"speed_limit,omitempty"`
	DeviceLimit    int             `json:"device_limit,omitempty" yaml:"device_limit,omitempty"`
	// ConnLimit 是并发连接数上限，ConnRateLimit 是每秒新建连接数上限，0 都表示不限制。
	ConnLimit     int   `json:"conn_limit,omitempty" yaml:"conn_limit,omitempty"`
	ConnRateLimit int   `json:"conn_rate_limit,omitempty" yaml:"conn_rate_limit,omitempty"`
	RelayRoutes   []int `json:"relay_routes" yaml:"relay_routes,omitempty"`
}

func (n *NodeSpec) GetProxyProtocol() bool {
	return n != nil && n.AcceptProxyProtocol != nil && *n.AcceptProxyProtocol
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

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMapPreservingEmpty(val)
	case []any:
		if val == nil {
			return nil
		}
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = cloneAnyValue(elem)
		}
		return out
	case []string:
		if val == nil {
			return nil
		}
		return append([]string{}, val...)
	default:
		return v
	}
}

func cloneAnyMapPreservingEmpty(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	return cloneAnyMapPreservingEmpty(src)
}

func cloneMapSlice(src []map[string]any) []map[string]any {
	if src == nil {
		return nil
	}
	out := make([]map[string]any, len(src))
	for i, item := range src {
		out[i] = cloneAnyMapPreservingEmpty(item)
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

func cloneStringSlicePreservingEmpty(src []string) []string {
	if src == nil {
		return nil
	}
	return append([]string{}, src...)
}
