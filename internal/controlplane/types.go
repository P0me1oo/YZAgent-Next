package controlplane

import (
	"context"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type EventType string

const (
	EventSyncSnapshot       EventType = panel.WSEventSyncSnapshot
	EventSyncUsersDelta     EventType = panel.WSEventSyncUsersDelta
	EventSyncSnapshotResync EventType = panel.WSEventSyncSnapshotResync
)

type Event struct {
	Type         EventType
	Version      panel.StateVersion
	BaseSequence uint64
	Config       *model.NodeSpec
	Users        []model.UserSpec
	RemovedUsers []int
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
	Config         *model.NodeSpec
	Users          []model.UserSpec
	Mailbox        *NodeMailbox
	ControlVersion panel.StateVersion
}

type Snapshot struct {
	Config         *model.NodeSpec
	Users          []model.UserSpec
	ControlVersion panel.StateVersion
}

type BlockLogSink interface {
	BlockLogEnabled() bool
	ReportBlockLog(context.Context, *accesslog.Batch) error
}

type ReportPayload struct {
	// ReportID 标识一次刷出的报告批次，失败重试时复用同一 ID。
	RateVersion   string
	ReportID      string
	DirectTraffic map[int][2]int64
	EntryTraffic  map[int][2]int64
	// RelayTraffic 是入口节点上各中转逻辑节点独立出站的流量，键为逻辑节点 ID。
	// 只作为落地线路运营统计，面板不据此扣除用户套餐。
	RelayTraffic map[int][2]int64
	// RelayUserTraffic 是入口节点按用户和逻辑落地节点拆分的流量。
	// Next 使用此明细结算前置用户套餐流量，落地服务器承载量另计。
	RelayUserTraffic map[int]map[int][2]int64
	// LimitEvents 是本周期内触发连接数、新建速率或设备数上限的用户汇总，无事件时为空。
	LimitEvents []panel.LimitEvent
}

// ControlPlane 定义节点运行所需的统一控制面与遥测上报契约。
type ControlPlane interface {
	Initial(ctx context.Context, statuses chan<- StatusChange) (Bootstrap, error)
	Poll(ctx context.Context) (Snapshot, error)
	Report(ctx context.Context, payload ReportPayload) error
	Metrics() APIMetrics
	SupportsPolling() bool
	SupportsReporting() bool
	WSConnected() bool

	RealtimeEnabled() bool
	ReportInterval() time.Duration
	StateDue() bool
	TelemetryNeeds() bool
	OmitDeviceDetails() bool
	UserUsageDemand() ([]int, bool)
	PublishState(ctx context.Context, state panel.StatePayload) error

	BlockLogEnabled() bool
	ReportBlockLog(ctx context.Context, batch *accesslog.Batch) error
	ReportHealth(ctx context.Context, result *healthcheck.Result) error
}
