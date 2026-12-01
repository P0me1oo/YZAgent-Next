package kernel

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"golang.org/x/time/rate"
)

// TLSCert holds PEM-encoded TLS certificate material.
// All cert modes (self-signed, file, ACME, panel-content) normalise to PEM
// so kernels never need to deal with file paths.
type TLSCert struct {
	CertPEM []byte
	KeyPEM  []byte
}

// HasCert reports whether a valid cert+key pair is available.
func (t TLSCert) HasCert() bool {
	return len(t.CertPEM) > 0 && len(t.KeyPEM) > 0
}

// Kernel is the interface for proxy kernel backends (sing-box, xray, etc.).
//
// The interface is split into lifecycle, user management, and observability
// groups. User replacement is designed to be atomic
// and non-disruptive — they MUST NOT restart listeners or drop existing
// connections. Only Start and Reload may (re)bind ports.
//
// Implementors: singbox.SingBox, xray.Xray
type Kernel interface {
	// ─── Identity ───────────────────────────────────────────────────────
	// Name returns the kernel identifier (e.g. "sing-box", "xray").
	Name() string
	// Protocols returns the protocol names this kernel supports.
	Protocols() []string

	// ─── Lifecycle ──────────────────────────────────────────────────────
	// Start initialises the kernel with the given node config and initial
	// user set, binds listeners, and begins accepting connections.
	// Calling Start on an already-running kernel stops the old instance first.
	Start(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls TLSCert) error
	// Stop gracefully shuts down the kernel, draining active connections.
	Stop()
	// IsRunning returns whether the kernel is currently accepting connections.
	IsRunning() bool
	// Reload re-generates the full config and hot-swaps listeners/routes.
	// Use this when port, protocol, or TLS settings change.
	// Existing connections MAY be briefly interrupted.
	Reload(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls TLSCert) error

	// ─── User management (non-disruptive) ───────────────────────────────
	// UpdateUsers replaces the entire user set atomically.
	// Returns the counts actually added and removed.
	UpdateUsers(users []model.UserSpec) (added, removed int, err error)

	// ─── Observability ──────────────────────────────────────────────────
	// GetUserTraffic returns per-user cumulative traffic counters and
	// per-user alive IP sets. The kernel maintains these internally using
	// per-user atomic counters — no per-connection iteration needed.
	// aliveIPs maps userID → set of source IPs currently connected.
	// traffic maps userID → [upload, download] cumulative bytes.
	// 累计计数跟随 Kernel 对象，不因 Start、Reload、Stop 清零；Stop 后仍可读取最终值。
	// connCount is the total number of active connections (for metrics).
	GetUserTraffic(ctx context.Context) (traffic map[int][2]int64, aliveIPs map[int]map[string]bool, connCount int, err error)
	// SetSpeedLimitFunc configures per-user bandwidth throttling.
	// The function resolves a user UUID to a *rate.Limiter (nil = unlimited).
	SetSpeedLimitFunc(fn func(uuid string) *rate.Limiter)
	// SetDeviceLimitFunc configures per-user device limit gate-keeping.
	// The function resolves a user UUID to (limit, hasLimit).
	// Kernels that already gate-keep internally (e.g. xray) may no-op.
	SetDeviceLimitFunc(fn func(uuid string) (int, bool))
	// SetConnLimiter 配置每用户的连接数与新建速率准入判断。
	// 传 nil 表示关闭连接限制。超限时内核只拒绝新连接，不影响已有连接。
	SetConnLimiter(limiter model.ConnLimiter)
	// UpdateGlobalDevices updates the global device state from panel (for multi-node).
	UpdateGlobalDevices(users map[int][]string)
	// ClearGlobalDevices clears the global device state (on WS disconnect).
	ClearGlobalDevices()
}

// SpeedLimitRefresher 由每次收发都读取用户当前限速的内核实现。
// 套餐限速变化后调用，已建立的连接立即按新设置执行。
type SpeedLimitRefresher interface {
	RefreshSpeedLimits()
}

// TrafficRetirer 只删除与已确认基线相等且已排空的账本；返回实际删除项。
// 迟到的计数必须保留为新一轮增量，不能重新计入旧累计值。
type TrafficRetirer interface {
	RetireTraffic(model.TrafficCounters) model.TrafficCounters
}

// ImmediateStopper 用于额度保护，关闭监听和存量连接，不等待自然排空。
type ImmediateStopper interface{ StopNow() }

// DeviceGateConsumer 把实际连接的准入和关闭交给面板协调器。
type DeviceGateConsumer interface {
	SetDeviceGate(*devicegate.Manager)
}

// StableSpeedLimiterConsumer 由在连接建立时固定持有限速器对象的内核实现。
// 这类内核需要每个用户都有一个固定对象（不限速时也给出），限速变化直接修改该对象，
// 已建立的连接才能随之生效。
type StableSpeedLimiterConsumer interface {
	NeedsStableSpeedLimiter() bool
}

// RelayTrafficReader is an optional capability implemented by kernels that can
// measure per-logical-node traffic on a relay entry's internal outbounds.
//
// The returned map is cumulative and keyed by logical node ID. It is landing-line
// operating data reported on its own channel; it must not feed user billing.
type RelayTrafficReader interface {
	GetRelayTraffic(ctx context.Context) (map[int][2]int64, error)
}

// RelayUserTrafficReader 是中转入口内核可选的用户-逻辑节点累计流量能力。
type RelayUserTrafficReader interface {
	GetRelayUserTraffic(ctx context.Context) (map[int]map[int][2]int64, error)
}

// RelayUserAliveReader 是中转入口内核可选的在线来源拆分能力。
//
// 返回当前快照：用户 ID => 实际出网的逻辑节点 ID => 来源 IP 集合。
// 节点 ID 为 0 表示连接没有进入任何落地，由入口自身出网。
// 该数据只用于按实际节点统计连接，不参与设备数限制。
type RelayUserAliveReader interface {
	GetRelayUserAlive(ctx context.Context) (map[int]map[int]map[string]bool, error)
}

// ConnectionSnapshotReader 返回当前每位用户的真实连接数，以及中转入口按实际节点拆分的连接数。
// 第二个映射的节点 0 表示入口自身出网；普通节点返回空映射。
type ConnectionSnapshotReader interface {
	GetConnectionSnapshot(ctx context.Context) (map[int]int, map[int]map[int]int, error)
}

// IPConnectionSnapshotReader 按用户和完整公网来源 IP 返回活跃连接数；nil 表示采样不可用。
type IPConnectionSnapshotReader interface {
	GetIPConnectionSnapshot(ctx context.Context) (map[int]map[string]int, error)
}

// ComputeHash returns a hash of config + user identities that would
// require a kernel restart/reconstruction if changed.
func ComputeHash(nc *model.NodeSpec, users []model.UserSpec) string {
	h := sha256.New()
	// 跳跃端口由 Node 的防火墙管理器更新，不改变内核实际监听或会话。
	kernelConfig := nc
	if nc != nil {
		c := *nc
		c.HealthCheck = nil
		if nc.HealthCheck != nil && nc.HealthCheck.Enabled && nc.HealthCheck.Identity != nil {
			c.HealthCheck = &healthcheck.Config{Enabled: true, Identity: nc.HealthCheck.Identity}
		}
		c.CertificateRenew = ""
		c.PortHopping = ""
		kernelConfig = &c
	}
	configData, _ := json.Marshal(kernelConfig)
	h.Write(configData)
	sorted := make([]model.UserSpec, len(users))
	copy(sorted, users)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, u := range sorted {
		fmt.Fprintf(h, "%d:%s,", u.ID, u.UUID)
		fmt.Fprint(h, u.RelayRoutesKey())
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// UserDiff 计算用户集替换时的新增项和删除项。
// 同一 ID 的 UUID 变化属于凭据替换，必须同时删除旧凭据并添加新凭据。
func UserDiff(oldUsers, newUsers []model.UserSpec) (toAdd, toRemove []model.UserSpec) {
	oldMap := make(map[int]model.UserSpec, len(oldUsers))
	for _, u := range oldUsers {
		oldMap[u.ID] = u
	}
	newMap := make(map[int]model.UserSpec, len(newUsers))
	for _, u := range newUsers {
		newMap[u.ID] = u
	}

	for _, u := range newUsers {
		old, exists := oldMap[u.ID]
		if !exists || old.UUID != u.UUID {
			toAdd = append(toAdd, u)
		}
	}
	for _, u := range oldUsers {
		updated, exists := newMap[u.ID]
		if !exists || updated.UUID != u.UUID {
			toRemove = append(toRemove, u)
		}
	}
	return
}
