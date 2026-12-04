package controlplane

import (
	"context"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type EventType string

const (
	EventSyncSnapshot       EventType = panel.WSEventSyncSnapshot
	EventSyncSnapshotResync EventType = panel.WSEventSyncSnapshotResync
)

type Event struct {
	Type    EventType
	Version panel.StateVersion
	Config  *model.NodeSpec
	Users   []model.UserSpec
}

type StatusChange struct {
	Connected   bool
	NeedsResync bool
	ReadCurrent bool
}

type APIMetrics struct {
	Success uint64
	Failure uint64
}

type Bootstrap struct {
	PushInterval   int
	PullInterval   int
	Push           PushClient
	Config         *model.NodeSpec
	Users          []model.UserSpec
	Mailbox        *NodeMailbox
	ControlVersion panel.StateVersion
	DeviceVersion  panel.StateVersion
	DeviceUsers    map[int][]string
}

type Snapshot struct {
	Config         *model.NodeSpec
	Users          []model.UserSpec
	ControlVersion panel.StateVersion
	DeviceVersion  panel.StateVersion
	DeviceUsers    map[int][]string
}

// StatePublisher 独立发送最新运行状态，不取走或重置流量批次。
type StatePublisher interface {
	RealtimeEnabled() bool
	PublishState(context.Context, panel.StatePayload) error
}

type ReportPayload struct {
	// ReportID 标识一次刷出的报告批次，失败重试时复用同一 ID。
	ReportID string
	// ScopedTraffic records that ingress deltas were classified at collection time.
	// Traffic also preserves totals from unclassified checkpoints for local recovery.
	ScopedTraffic bool
	DirectTraffic map[int][2]int64
	EntryTraffic  map[int][2]int64
	Traffic       map[int][2]int64
	// RelayTraffic 是入口节点上各中转逻辑节点独立出站的流量，键为逻辑节点 ID。
	// 只作为落地线路运营统计，面板不据此扣除用户套餐。
	RelayTraffic map[int][2]int64
	// RelayUserTraffic 是入口节点按用户和逻辑落地节点拆分的流量。
	// Next 使用此明细结算前置用户套餐流量，落地服务器承载量另计。
	RelayUserTraffic map[int]map[int][2]int64
	// LimitEvents 是本周期内触发连接数、新建速率或设备数上限的用户汇总，无事件时为空。
	LimitEvents []panel.LimitEvent
}

type PushClient interface {
	Run(ctx context.Context)
	IsConnected() bool
}

type Source interface {
	Initial(ctx context.Context, events chan<- Event, statuses chan<- StatusChange) (Bootstrap, error)
	Poll(ctx context.Context) (Snapshot, error)
	Discover(ctx context.Context, events chan<- Event, statuses chan<- StatusChange) (PushClient, error)
	Metrics() APIMetrics
	SupportsPolling() bool
	SupportsDiscovery() bool
}

type Sink interface {
	Report(ctx context.Context, payload ReportPayload) error
	SupportsReporting() bool
}

type ControlPlane interface {
	Source
	Sink
}
