package panel

import (
	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

// AgentLogCapability describes panel agent-log ingestion settings.
type AgentLogCapability struct {
	Version  int      `json:"version"`
	Events   []string `json:"events"`
	MinLevel string   `json:"min_level"`
}

// HandshakeResponse is the response from POST /api/v2/server/handshake
type HandshakeResponse struct {
	TrafficAccounting string             `json:"traffic_accounting"`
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
	Version          int  `json:"version"`
	TrafficAck       bool `json:"traffic_ack"`
	DeviceHandover   int  `json:"device_handover"`
	DeviceHandoverWS int  `json:"device_handover_ws"`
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
	Privacy        *privacy.Policy        `json:"privacy,omitempty"`
	Traffic        *machinetraffic.Policy `json:"traffic,omitempty"`
	Nodes          []MachineNode          `json:"nodes"`
	BaseConfig     Settings               `json:"base_config"`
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
	IPs      []string             `json:"ips,omitempty"`
	Snapshot *model.LimitSnapshot `json:"snapshot,omitempty"`
}
