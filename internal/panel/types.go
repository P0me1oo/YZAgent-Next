package panel

import (
	"encoding/json"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/limitreport"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

// StringOrArray is a type that can unmarshal from either a JSON string or an array of strings.
// When it's an array, the elements are joined with newlines.
type StringOrArray string

func (s *StringOrArray) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		*s = StringOrArray(str)
		return nil
	}
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		*s = StringOrArray(strings.Join(arr, "\n"))
		return nil
	}
	return fmt.Errorf("StringOrArray: expected string or []string, got %s", string(data))
}

// AgentLogCapability describes panel agent-log ingestion settings.
type AgentLogCapability struct {
	Version  int      `json:"version"`
	Events   []string `json:"events"`
	MinLevel string   `json:"min_level"`
}

// HandshakeResponse is the response from POST /api/v2/server/handshake
type HandshakeResponse struct {
	TrafficAccounting string             `json:"traffic_accounting"`
	HostMonitoring    *bool              `json:"host_monitoring"`
	Privacy           *privacy.Policy    `json:"privacy,omitempty"`
	AgentLog          AgentLogCapability `json:"agent_log"`
	BlockLog          struct {
		Version int `json:"version"`
	} `json:"block_log"`
	WebSocket WSConfig           `json:"websocket"`
	Settings  Settings           `json:"settings"`
	Realtime  RealtimeCapability `json:"realtime"`
}

type RealtimeCapability struct {
	Version                 int  `json:"version"`
	StateInterval           int  `json:"state_interval"`
	FallbackInterval        int  `json:"fallback_interval"`
	TrafficAck              bool `json:"traffic_ack"`
	DeviceHandover          int  `json:"device_handover"`
	DeviceHandoverWS        int  `json:"device_handover_ws"`
	DeviceHandoverAdmitSync int  `json:"device_handover_admit_sync"`
	DeviceLeaseCache        int  `json:"device_lease_cache"`
}

func (h *HandshakeResponse) UnmarshalJSON(data []byte) error {
	type Alias HandshakeResponse
	aux := &struct {
		Settings json.RawMessage `json:"settings"`
		*Alias
	}{
		Alias: (*Alias)(h),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	// If settings is an empty array [], skip unmarshaling it into the struct
	if len(aux.Settings) > 0 && string(aux.Settings) != "[]" {
		if err := json.Unmarshal(aux.Settings, &h.Settings); err != nil {
			return err
		}
	}
	return nil
}

// WSConfig holds WebSocket connection settings from the panel
type WSConfig struct {
	Enabled bool   `json:"enabled"`
	WSURL   string `json:"ws_url,omitempty"`
}

// Settings holds panel-defined intervals
type Settings struct {
	PushInterval int `json:"push_interval"`
	PullInterval int `json:"pull_interval"`
}

// MachineNode is a single entry returned by POST /api/v2/server/machine/nodes.
type MachineNode struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	KernelType string `json:"kernel_type,omitempty"` // "xray" or "singbox"
}

// MachineNodesResponse is the response from POST /api/v2/server/machine/nodes.
type MachineNodesResponse struct {
	TrafficBlocked bool                   `json:"traffic_blocked"`
	HostMonitoring *bool                  `json:"host_monitoring"`
	Privacy        *privacy.Policy        `json:"privacy,omitempty"`
	Traffic        *machinetraffic.Policy `json:"traffic,omitempty"`
	Nodes          []MachineNode          `json:"nodes"`
	BaseConfig     MachineBaseConfig      `json:"base_config"`
}

// MachineBaseConfig holds polling intervals for machine mode.
type MachineBaseConfig struct {
	PushInterval int `json:"push_interval"`
	PullInterval int `json:"pull_interval"`
}

// NodeConfig is the response from GET /api/v2/server/config
type NodeConfig struct {
	HealthCheck       *healthcheck.Config      `json:"health_check,omitempty"`
	CertificateRenew  string                   `json:"certificate_renew,omitempty"`
	SchedulingTargets []scheduling.Target      `json:"scheduling_targets,omitempty"`
	Balancer          *balancer.Config         `json:"balancer,omitempty"`
	BalancerReceiver  *balancer.ReceiverConfig `json:"balancer_receiver,omitempty"`
	WireGuard         *WireGuardConfig         `json:"wireguard,omitempty"`
	// NodeID is populated in machine-mode WS events for routing.
	NodeID          int                    `json:"node_id,omitempty"`
	Protocol        string                 `json:"protocol"`
	ListenIP        string                 `json:"listen_ip"`
	ServerPort      int                    `json:"server_port"`
	PortHopping     string                 `json:"port_hopping,omitempty"`
	Network         string                 `json:"network"`
	NetworkSettings map[string]interface{} `json:"networkSettings"`
	BaseConfig      BaseConfig             `json:"base_config"`
	Routes          []RouteRule            `json:"routes"`
	SourcePolicy    *sourcepolicy.Policy   `json:"source_policy,omitempty"`

	// Kernel settings (Xboard extension)
	KernelType       string            `json:"kernel_type,omitempty"`      // "singbox" or "xray"
	KernelLogLevel   string            `json:"kernel_log_level,omitempty"` // "info", "warn", etc.
	CustomOutbounds  []OutboundConfig  `json:"custom_outbounds,omitempty"`
	CustomRoutes     []map[string]any  `json:"custom_routes,omitempty"`
	CustomRouteRules []CustomRouteRule `json:"custom_route_rules,omitempty"`

	// Certificate settings (Xboard extension)
	CertConfig *CertConfig `json:"cert_config,omitempty"`
	AutoTLS    bool        `json:"auto_tls,omitempty"` // Deprecated: use CertConfig
	Domain     string      `json:"domain,omitempty"`   // Deprecated: use CertConfig

	// Shadowsocks
	Cipher    string `json:"cipher,omitempty"`
	Plugin    string `json:"plugin,omitempty"`
	PluginOpt string `json:"plugin_opts,omitempty"`
	ServerKey string `json:"server_key,omitempty"`

	// VMess / VLESS
	TLS         int                    `json:"tls,omitempty"`
	Flow        string                 `json:"flow,omitempty"`
	Decryption  string                 `json:"decryption,omitempty"`
	TLSSettings map[string]interface{} `json:"tls_settings,omitempty"`

	// Trojan
	Host       string `json:"host,omitempty"`
	ServerName string `json:"server_name,omitempty"`

	// Hysteria
	Version      int    `json:"version,omitempty"`
	UpMbps       int    `json:"up_mbps,omitempty"`
	DownMbps     int    `json:"down_mbps,omitempty"`
	Obfs         string `json:"obfs,omitempty"`
	ObfsPassword string `json:"obfs-password,omitempty"`

	// Naive: empty preserves the legacy numeric username; uuid opts into revocable identities.
	NaiveUsername string `json:"naive_username,omitempty"`

	// TUIC
	CongestionControl string `json:"congestion_control,omitempty"`

	// AnyTLS
	PaddingScheme StringOrArray `json:"padding_scheme,omitempty"`

	// Mieru
	Transport      string `json:"transport,omitempty"`
	TrafficPattern string `json:"traffic_pattern,omitempty"`

	// Multiplex
	Multiplex *MultiplexConfig `json:"multiplex,omitempty"`

	// Proxy Protocol (supports both top-level and networkSettings for compatibility)
	AccessPolicyVersion int      `json:"access_policy_version,omitempty"`
	TrustedProxyIPs     []string `json:"trusted_proxy_ips,omitempty"`
	AcceptProxyProtocol *bool    `json:"accept_proxy_protocol,omitempty"`
	AutoFirewall        *bool    `json:"auto_firewall,omitempty"`

	// Relay describes the transit topology (Xboard extension). Nil for plain nodes.
	Relay *RelayConfig `json:"relay,omitempty"`

	// DeviceIPExclude 是不计入设备数的来源 IP 或网段，对所有节点相同；缺失表示空名单。
	DeviceIPExclude []string `json:"device_ip_exclude,omitempty"`
}

// Relay modes.
const (
	// RelayModeEntry marks the node clients actually connect to. It keeps its own
	// client inbound and gains one internal outbound per logical node.
	RelayModeEntry = "entry"
	// RelayModeLanding marks a landing node. It only serves the internal inbound
	// used by the entry server and never receives panel users.
	RelayModeLanding = "landing"
)

// RelayConfig carries the transit topology for a node.
type RelayConfig struct {
	Mode       string `json:"mode"`
	Accounting string `json:"accounting,omitempty"`

	// Entry-side fields.
	RouteID         int          `json:"route_id,omitempty"`
	Children        []RelayChild `json:"children,omitempty"`
	BlockedRouteIDs []int        `json:"blocked_route_ids,omitempty"`

	// Landing-side fields.
	Protocol    string                `json:"protocol,omitempty"`
	ListenPort  int                   `json:"listen_port,omitempty"`
	Cipher      string                `json:"cipher,omitempty"`
	Password    string                `json:"password,omitempty"`
	EntryNodeID int                   `json:"entry_node_id,omitempty"`
	Firewall    *RelayFirewallConfig  `json:"firewall,omitempty"`
	Proxy       *RelayProxyConfig     `json:"proxy,omitempty"`
	WireGuard   *RelayWireGuardConfig `json:"wireguard,omitempty"`
}

// RelayFirewallConfig 仅 version=1 启用新策略，旧面板字段保持兼容。
type RelayFirewallConfig struct {
	Version    int      `json:"version,omitempty"`
	ValidUntil int64    `json:"valid_until,omitempty"`
	Status     string   `json:"status"`
	Sources    []string `json:"sources"`
	Message    string   `json:"message"`
}

// RelayChild is one logical node reachable through an internal outbound on the entry.
type RelayChild struct {
	TrafficBinding int                   `json:"traffic_binding,omitempty"`
	NodeID         int                   `json:"node_id"`
	Tag            string                `json:"tag"`
	RouteID        int                   `json:"route_id"`
	Protocol       string                `json:"protocol"`
	Address        string                `json:"address"`
	Port           int                   `json:"port"`
	Cipher         string                `json:"cipher"`
	Password       string                `json:"password"`
	Proxy          *RelayProxyConfig     `json:"proxy,omitempty"`
	WireGuard      *RelayWireGuardConfig `json:"wireguard,omitempty"`
}

// RelayWireGuardConfig 仅包含本端私钥、对端公钥和用户态隧道参数。
type RelayWireGuardConfig struct {
	Transport     string               `json:"transport,omitempty"`
	Peers         []RelayWireGuardPeer `json:"peers,omitempty"`
	PrivateKey    string               `json:"private_key"`
	PeerPublicKey string               `json:"peer_public_key"`
	Address       []string             `json:"address"`
	AllowedIPs    []string             `json:"allowed_ips"`
	MTU           int                  `json:"mtu"`
	Keepalive     int                  `json:"keepalive"`
}

type RelayWireGuardPeer struct {
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
}

// RelayProxyConfig 保存内部链路身份，以及入口连接落地所需的客户端协议和传输参数。
// 服务端私密字段只保留在落地节点的顶层 NodeConfig，不会复制到入口 child。
type RelayProxyConfig struct {
	UpMbps            int    `json:"up_mbps,omitempty"`
	DownMbps          int    `json:"down_mbps,omitempty"`
	ObfsPassword      string `json:"obfs_password,omitempty"`
	CongestionControl string `json:"congestion_control,omitempty"`
	UDPRelayMode      string `json:"udp_relay_mode,omitempty"`
	Transport         string `json:"transport,omitempty"`
	TrafficPattern    string `json:"traffic_pattern,omitempty"`
	Plugin            string `json:"plugin,omitempty"`

	ID              string                 `json:"id"`
	Network         string                 `json:"network,omitempty"`
	NetworkSettings map[string]interface{} `json:"network_settings,omitempty"`
	TLS             int                    `json:"tls,omitempty"`
	Flow            string                 `json:"flow,omitempty"`
	Encryption      string                 `json:"encryption,omitempty"`
	TLSSettings     map[string]interface{} `json:"tls_settings,omitempty"`
	RealitySettings map[string]interface{} `json:"reality_settings,omitempty"`
	TransportAuth   string                 `json:"transport_auth,omitempty"`
}

func (r *RelayConfig) IsEntry() bool {
	return r != nil && r.Mode == RelayModeEntry
}

func (r *RelayConfig) IsLanding() bool {
	return r != nil && r.Mode == RelayModeLanding
}

// GetProxyProtocol returns true if AcceptProxyProtocol is set either at node level
// or in networkSettings (for panel compatibility).
func (nc *NodeConfig) GetProxyProtocol() bool {
	if nc.AcceptProxyProtocol != nil {
		return *nc.AcceptProxyProtocol
	}
	if nc.NetworkSettings != nil {
		if v, ok := nc.NetworkSettings["acceptProxyProtocol"]; ok {
			if b, ok := v.(bool); ok {
				return b
			}
		}
	}
	return false
}

type MultiplexConfig struct {
	Enabled        bool          `json:"enabled"`
	Protocol       string        `json:"protocol"`
	MaxConnections int           `json:"max_connections"`
	MinStreams     int           `json:"min_streams"`
	MaxStreams     int           `json:"max_streams"`
	Padding        bool          `json:"padding"`
	Brutal         *BrutalConfig `json:"brutal,omitempty"`
}

type BrutalConfig struct {
	Enabled  bool `json:"enabled"`
	UpMbps   int  `json:"up_mbps"`
	DownMbps int  `json:"down_mbps"`
}

// CertConfig holds certificate automation settings from the panel.
// The panel may send the mode field as either "cert_mode" or "mode";
// a custom UnmarshalJSON handles both.
type CertConfig struct {
	CertMode    string            `json:"cert_mode"`    // none, dns, http, self, file, content
	Domain      string            `json:"domain"`       // Certificate domain
	Email       string            `json:"email"`        // ACME email
	DNSProvider string            `json:"dns_provider"` // dns mode: cloudflare, alidns, etc.
	DNSEnv      map[string]string `json:"dns_env"`      // Provider-specific API keys/tokens
	HTTPPort    int               `json:"http_port"`    // ACME HTTP-01 local port (default 80)
	CertFile    string            `json:"cert_file"`    // file mode: path to cert file
	KeyFile     string            `json:"key_file"`     // file mode: path to key file
	CertContent string            `json:"cert_content"` // content mode: certificate raw string
	KeyContent  string            `json:"key_content"`  // content mode: private key raw string
}

func (c *CertConfig) UnmarshalJSON(data []byte) error {
	type plain CertConfig
	var raw struct {
		plain
		ModeFallback string `json:"mode"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*c = CertConfig(raw.plain)
	if c.CertMode == "" && raw.ModeFallback != "" {
		c.CertMode = raw.ModeFallback
	}
	return nil
}

// OutboundConfig defines a custom outbound for kernel
type OutboundConfig struct {
	Tag      string         `json:"tag"`                 // Unique tag for routing
	Protocol string         `json:"protocol"`            // vmess, vless, shadowsocks, wireguard, etc.
	Settings map[string]any `json:"settings,omitempty"`  // Protocol-specific settings
	ProxyTag string         `json:"proxy_tag,omitempty"` // Chain proxy: next outbound tag
}

type BaseConfig struct {
	PushInterval int `json:"push_interval"`
	PullInterval int `json:"pull_interval"`
}

type RouteRule struct {
	ID          int      `json:"id"`
	Match       []string `json:"match"`
	Action      string   `json:"action"`
	ActionValue string   `json:"action_value,omitempty"`
	// 以下为面板 1.26.0 起的附加条件，与目标地址同时满足才命中；未设置时面板不下发。
	// Protocol 目前只有 bittorrent，依赖内核嗅探识别。
	Protocol []string `json:"protocol,omitempty"`
	// Port 为逗号分隔的目标端口或范围，例如 "25,6881-6889"。
	Port string `json:"port,omitempty"`
	// Network 为 tcp 或 udp，缺失表示不限。
	Network string `json:"network,omitempty"`
}

type CustomRouteRule struct {
	Name     string      `json:"name,omitempty"`
	Disabled bool        `json:"disabled,omitempty"`
	Match    RouteMatch  `json:"match,omitempty"`
	Action   RouteAction `json:"action"`
}

type RouteMatch struct {
	Domains        []string `json:"domains,omitempty"`
	DomainSuffixes []string `json:"domain_suffixes,omitempty"`
	IPCIDRs        []string `json:"ip_cidrs,omitempty"`
	Ports          []string `json:"ports,omitempty"`
	Networks       []string `json:"networks,omitempty"`
	SourceCIDRs    []string `json:"source_cidrs,omitempty"`
	SourcePorts    []string `json:"source_ports,omitempty"`
}

type RouteAction struct {
	Type   string `json:"type"`
	Target string `json:"target,omitempty"`
}

// User represents a user returned by the panel
type User struct {
	AutoSpeedLimit *autospeed.Rule `json:"auto_speed_limit,omitempty"`
	WireGuard      *WireGuardPeer  `json:"wireguard,omitempty"`
	ID             int             `json:"id"`
	UUID           string          `json:"uuid"`
	SpeedLimit     int             `json:"speed_limit"`  // Mbps, 0 = unlimited
	DeviceLimit    int             `json:"device_limit"` // max devices, 0 = unlimited
	// ConnLimit 是并发连接数上限，ConnRateLimit 是每秒新建连接数上限，0 都表示不限制。
	// 面板旧版本不下发这两个字段，缺省解码为 0，等同于保持原有行为。
	ConnLimit     int `json:"conn_limit"`
	ConnRateLimit int `json:"conn_rate_limit"`
	// nil 兼容旧面板；显式空数组表示没有任何中转线路权限。
	RelayRoutes []int `json:"relay_routes"`
}

type UsersResponse struct {
	Users []User `json:"users"`
}

// 普通 WG 节点下发服务端身份，用户列表只携带客户端公钥。
type WireGuardConfig struct {
	PrivateKey string   `json:"private_key"`
	Address    []string `json:"address"`
	MTU        int      `json:"mtu"`
}

type WireGuardPeer struct {
	PublicKey string   `json:"public_key"`
	Address   []string `json:"address"`
	ExpiresAt int64    `json:"expires_at"`
}

// LimitEvent 是一个上报周期内某个用户触发连接限制的汇总。
// 同一用户在同一周期内可能同时触发并发、速率和设备数，每种各一条上报。
type LimitEvent struct {
	OccurredAt int64  `json:"occurred_at,omitempty"`
	LastAt     int64  `json:"last_at,omitempty"`
	UserID     int    `json:"user_id"`
	Kind       string `json:"kind"`  // conn=并发超限，rate=新建速率超限，device=设备数超限
	Limit      int    `json:"limit"` // 触发时生效的上限
	// Observed 是本周期触发并发拒绝时已占用名额的最大值（含正在调度的连接），不是全周期峰值；
	// 设备数超限时是拒绝新来源时已计入的来源数最大值；速率超限为 0。
	Observed int    `json:"observed"`
	Count    uint64 `json:"count"` // 本周期内被拒次数
	// IPs 只在设备数超限时出现，是本周期被拒的来源地址，去重后最多 5 个。
	IPs      []string              `json:"ips,omitempty"`
	Snapshot *limitreport.Snapshot `json:"snapshot,omitempty"`
}
