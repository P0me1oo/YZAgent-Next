package kernel

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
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

// Runtime 定义节点内核最小生命周期接口。
// 四层调度网关（balancerkernel.Gateway）仅实现本接口，不承载代理用户态与计费空桩。
type Runtime interface {
	Name() string
	Protocols() []string
	Start(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls TLSCert) error
	Reload(ctx context.Context, nodeConfig *model.NodeSpec, users []model.UserSpec, tls TLSCert) error
	Stop()
	StopNow()
	IsRunning() bool
}

// ProxyKernel 定义支持面板用户管理、计费采样与连接准入的代理内核接口。
// 实现者：singbox.SingBox、xray.Xray、directwg.Managed。
type ProxyKernel interface {
	Runtime

	UpdateUsers(users []model.UserSpec) (added, removed int, err error)
	GetUserTraffic(ctx context.Context) (traffic map[int][2]int64, aliveIPs map[int]map[string]bool, connCount int, err error)
	GetIPConnectionSnapshot(ctx context.Context) (map[int]map[string]int, error)
	ReadUserUsage(ctx context.Context, ids []int) UsageSample
	RetireTraffic(candidates model.TrafficCounters) model.TrafficCounters

	NeedsStableSpeedLimiter() bool
	SetSpeedLimitFunc(fn func(uuid string) *rate.Limiter)
	RefreshSpeedLimits()
	SetDeviceLimitFunc(fn func(uuid string) (int, bool))
	SetConnLimiter(limiter model.ConnLimiter)
	SetDeviceGate(gate *devicegate.Manager)
	SetBlockLog(recorder *accesslog.Recorder)
}

// RelayTelemetry 定义中转入口按逻辑节点统计流量与在线来源的具名扩展接口。
type RelayTelemetry interface {
	GetRelayTraffic(ctx context.Context) (map[int][2]int64, error)
	GetRelayUserTraffic(ctx context.Context) (map[int]map[int][2]int64, error)
	GetRelayUserAlive(ctx context.Context) (map[int]map[int]map[string]bool, error)
}

// HealthProber 定义链路拨测与独立健康探测会话门控的具名扩展接口。
type HealthProber interface {
	ProbeDial(ctx context.Context, tag, network, address string) (net.Conn, error)
	BeginHealthProbe(ctx context.Context, destinations, sources []string) (func(), error)
}

// ComputeHash returns a hash of config + user identities that would
// require a kernel restart/reconstruction if changed.
func ComputeHash(nc *model.NodeSpec, users []model.UserSpec) string {
	h := sha256.New()
	_, _ = io.WriteString(h, nc.KernelHash())
	model.WriteUserIdentitiesHash(h, users)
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
