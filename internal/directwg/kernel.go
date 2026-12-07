package directwg

import (
	"context"
	"fmt"
	"net"
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	"golang.org/x/time/rate"
)

// Managed 在普通 WG 节点上管理用户隧道，其余协议原样交给现有核心。
type Managed struct {
	kernel.ProxyKernel
	mu      sync.Mutex
	state   *State
	runtime *Runtime
	direct  bool
	users   []model.UserSpec
	node    *model.NodeSpec
}

func Wrap(base kernel.ProxyKernel) kernel.ProxyKernel {
	return &Managed{ProxyKernel: base, state: newState()}
}

func (m *Managed) RetireTraffic(candidates model.TrafficCounters) model.TrafficCounters {
	m.mu.Lock()
	defer m.mu.Unlock()
	// 两份账本共享合并后的采样基线，不能只回收其中一份。
	// Managed 锁排除切换，状态锁保留 WG 写入与回收之间的顺序；内核回收不执行网络 I/O。
	m.state.mu.Lock()
	defer m.state.mu.Unlock()
	if len(m.state.totals) == 0 && len(m.state.users) == 0 {
		return m.ProxyKernel.RetireTraffic(candidates)
	}
	base, _, _, err := m.ProxyKernel.GetUserTraffic(context.Background())
	if err != nil {
		return model.TrafficCounters{}
	}
	eligible := make(map[int][2]int64)
	parts := model.TrafficCounters{
		Users: make(map[int][2]int64), Relay: candidates.Relay, RelayUsers: candidates.RelayUsers,
	}
	for id, value := range candidates.Users {
		wg := m.state.totals[id]
		current := [2]int64{base[id][0] + wg[0], base[id][1] + wg[1]}
		if current == value && m.state.users[id] == nil {
			eligible[id] = value
			parts.Users[id] = base[id]
		}
	}
	out := m.ProxyKernel.RetireTraffic(parts)
	if out.Users == nil {
		out.Users = make(map[int][2]int64)
	}
	for id, value := range eligible {
		_, removed := out.Users[id]
		if base[id] != [2]int64{} && !removed {
			continue
		}
		delete(m.state.totals, id)
		out.Users[id] = value
	}
	return out
}

func (m *Managed) Start(ctx context.Context, n *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.IsDirectWireGuard() {
		if err := model.ValidateDirectWireGuard(n); err != nil {
			return err
		}
		if err := validateUsers(model.WithHealthProbeUsers(n, users), n.WireGuard.Address); err != nil {
			return err
		}
	}
	if m.runtime != nil {
		m.runtime.Close()
		m.runtime = nil
	}
	m.direct = n.IsDirectWireGuard()
	m.node = n
	if !m.direct {
		return m.ProxyKernel.Start(ctx, n, users, tls)
	}
	router, ok := m.ProxyKernel.(Router)
	if !ok {
		return fmt.Errorf("核心未提供普通 WG 路由接口")
	}
	if err := m.ProxyKernel.Start(ctx, n, nil, tls); err != nil {
		return err
	}
	runtime, err := start(n, model.WithHealthProbeUsers(n, users), m.state, router)
	if err != nil {
		m.ProxyKernel.Stop()
		return err
	}
	m.runtime, m.users = runtime, cloneUsers(users)
	return nil
}

func (m *Managed) Reload(ctx context.Context, n *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	direct := m.direct
	m.mu.Unlock()
	if direct || n.IsDirectWireGuard() {
		return m.Start(ctx, n, users, tls)
	}
	return m.ProxyKernel.Reload(ctx, n, users, tls)
}

func (m *Managed) Stop() {
	m.stop(false)
}

func (m *Managed) StopNow() { m.stop(true) }

func (m *Managed) stop(immediate bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runtime != nil {
		m.runtime.Close()
		m.runtime = nil
	}
	if immediate {
		m.ProxyKernel.StopNow()
	} else {
		m.ProxyKernel.Stop()
	}
}

func (m *Managed) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.direct {
		return m.runtime != nil && m.runtime.ctx.Err() == nil && m.ProxyKernel.IsRunning()
	}
	return m.ProxyKernel.IsRunning()
}

func (m *Managed) UpdateUsers(users []model.UserSpec) (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.direct {
		return m.ProxyKernel.UpdateUsers(users)
	}
	return m.updateLocked(users)
}

func (m *Managed) updateLocked(users []model.UserSpec) (int, int, error) {
	if m.runtime == nil {
		return 0, 0, fmt.Errorf("WireGuard 未运行")
	}
	add, remove := kernel.UserDiff(m.users, users)
	if err := m.runtime.updateUsers(model.WithHealthProbeUsers(m.node, users)); err != nil {
		return 0, 0, err
	}
	m.users = cloneUsers(users)
	return len(add), len(remove), nil
}

func (m *Managed) GetUserTraffic(ctx context.Context) (map[int][2]int64, map[int]map[string]bool, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	traffic, alive, count, err := m.ProxyKernel.GetUserTraffic(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	wgTraffic, wgAlive, wgCount := m.state.snapshot()
	if traffic == nil {
		traffic = make(map[int][2]int64, len(wgTraffic))
	}
	for id, value := range wgTraffic {
		current := traffic[id]
		traffic[id] = [2]int64{current[0] + value[0], current[1] + value[1]}
	}
	if m.direct {
		alive, count = wgAlive, wgCount
	}
	return traffic, alive, count, nil
}

func (m *Managed) SetSpeedLimitFunc(fn func(string) *rate.Limiter) {
	m.state.mu.Lock()
	m.state.speed = fn
	m.state.mu.Unlock()
	// 普通 WG 的限速由外层处理，底层路由没有用户身份；关闭限速时也不给核心传入空函数。
	m.ProxyKernel.SetSpeedLimitFunc(func(uuid string) *rate.Limiter {
		if fn == nil || uuid == "" {
			return nil
		}
		return fn(uuid)
	})
}

func (m *Managed) SetConnLimiter(l model.ConnLimiter) {
	m.state.mu.Lock()
	m.state.connLimiter = l
	m.state.mu.Unlock()
	m.ProxyKernel.SetConnLimiter(l)
}

func (m *Managed) SetDeviceGate(gate *devicegate.Manager) {
	m.state.mu.Lock()
	m.state.deviceGate = gate
	m.state.mu.Unlock()
	m.ProxyKernel.SetDeviceGate(gate)
}

func (m *Managed) GetRelayTraffic(ctx context.Context) (map[int][2]int64, error) {
	if v, ok := m.ProxyKernel.(kernel.RelayTelemetry); ok {
		return v.GetRelayTraffic(ctx)
	}
	return nil, nil
}

func (m *Managed) GetRelayUserTraffic(ctx context.Context) (map[int]map[int][2]int64, error) {
	if v, ok := m.ProxyKernel.(kernel.RelayTelemetry); ok {
		return v.GetRelayUserTraffic(ctx)
	}
	return nil, nil
}

func (m *Managed) GetRelayUserAlive(ctx context.Context) (map[int]map[int]map[string]bool, error) {
	if v, ok := m.ProxyKernel.(kernel.RelayTelemetry); ok {
		return v.GetRelayUserAlive(ctx)
	}
	return nil, nil
}

func cloneUsers(users []model.UserSpec) []model.UserSpec {
	copyUsers := append([]model.UserSpec(nil), users...)
	for i := range copyUsers {
		copyUsers[i].WireGuard = model.CloneWireGuardPeer(copyUsers[i].WireGuard)
	}
	return copyUsers
}

// ProbeDial 透传诊断请求，保持包装后的双核心检查能力。
func (m *Managed) ProbeDial(ctx context.Context, tag, network, address string) (net.Conn, error) {
	m.mu.Lock()
	base := m.ProxyKernel
	m.mu.Unlock()
	if probe, ok := base.(kernel.HealthProber); ok {
		return probe.ProbeDial(ctx, tag, network, address)
	}
	return nil, fmt.Errorf("核心不支持链路检查")
}

func (m *Managed) BeginHealthProbe(
	ctx context.Context, destinations, sources []string,
) (func(), error) {
	m.mu.Lock()
	direct, runtime, node := m.direct, m.runtime, m.node
	if direct {
		defer m.mu.Unlock()
		if runtime == nil || runtime.ctx.Err() != nil || node.HealthProbeIdentity() == nil {
			return nil, probeauth.ErrDenied
		}
		return m.state.probe.Begin(ctx, destinations, sources)
	}
	m.mu.Unlock()
	if probe, ok := m.ProxyKernel.(kernel.HealthProber); ok {
		return probe.BeginHealthProbe(ctx, destinations, sources)
	}
	return nil, probeauth.ErrDenied
}

// 来源跟随每条转发连接，不用最近一次握手地址代替已有连接的来源。
func (m *Managed) GetIPConnectionSnapshot(ctx context.Context) (map[int]map[string]int, error) {
	m.mu.Lock()
	direct := m.direct
	m.mu.Unlock()
	if !direct {
		return m.ProxyKernel.GetIPConnectionSnapshot(ctx)
	}
	m.state.mu.Lock()
	defer m.state.mu.Unlock()
	counts := make(map[int]map[string]int)
	for id, user := range m.state.users {
		if id <= 0 {
			continue
		}
		for conn := range user.connections {
			if ip := deviceip.PublicAddress(user.connectionIPs[conn]); ip != "" {
				if counts[id] == nil {
					counts[id] = make(map[string]int)
				}
				counts[id][ip]++
			}
		}
	}
	return counts, nil
}

var (
	_ kernel.ProxyKernel    = (*Managed)(nil)
	_ kernel.RelayTelemetry = (*Managed)(nil)
	_ kernel.HealthProber   = (*Managed)(nil)
)
