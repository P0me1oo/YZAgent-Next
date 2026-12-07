package kernel

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

// AdmissionRejection 描述一次本地连接准入被拒绝的原因与观测值。
type AdmissionRejection struct {
	Kind     string
	Limit    int
	Observed int
}

type relaySourceKey struct {
	userID int
	nodeID int
}

type userSession struct {
	admissionMu  sync.Mutex
	mu           sync.RWMutex
	ips          map[string]int
	activeConns  int
	pendingConns int
}

func (u *userSession) addActiveLocked(sourceIP string) {
	if u.ips == nil {
		u.ips = make(map[string]int)
	}
	u.ips[sourceIP]++
	u.activeConns++
}

func (u *userSession) removeActiveLocked(sourceIP string) {
	if len(u.ips) == 0 {
		return
	}
	key := sourceIP
	if u.ips[key] <= 0 && u.ips[""] > 0 {
		key = ""
	}
	n := u.ips[key]
	if n <= 0 {
		return
	}
	if n == 1 {
		delete(u.ips, key)
	} else {
		u.ips[key] = n - 1
	}
	if u.activeConns > 0 {
		u.activeConns--
	}
}

func (u *userSession) limitSnapshotLocked(sourceIP string, excludeOneSource bool) *model.LimitSnapshot {
	ips := make([]string, 0, len(u.ips))
	for ip, count := range u.ips {
		if excludeOneSource && ip == sourceIP {
			count--
		}
		if count > 0 && ip != "" {
			ips = append(ips, ip)
		}
	}
	return model.NewLimitSnapshot(sourceIP, ips, true)
}

// SessionTracker 统一管理双内核（sing-box 与 Xray）的用户连接准入、活跃公网 IP 引用计数（IPv6 /64 归一）、
// 并发连接数与新建速率门控、中转入口 (userID, landingNodeID) 来源集合以及跨节点 devicegate.Permit 状态机。
// 零值即可直接使用。
type SessionTracker struct {
	deviceGate  atomic.Pointer[devicegate.Manager]
	connLimiter atomic.Pointer[model.ConnLimiter]

	mu           sync.RWMutex
	users        map[int]*userSession
	relayMu      sync.Mutex
	relaySources map[relaySourceKey]map[string]int
}

// SetConnLimiter 配置每用户并发连接数与新建连接速率门控；传 nil 关闭门控。
func (s *SessionTracker) SetConnLimiter(limiter model.ConnLimiter) {
	if limiter == nil {
		s.connLimiter.Store(nil)
		return
	}
	s.connLimiter.Store(&limiter)
}

// ConnLimiter 返回当前配置的连接门控器。
func (s *SessionTracker) ConnLimiter() model.ConnLimiter {
	ptr := s.connLimiter.Load()
	if ptr == nil {
		return nil
	}
	return *ptr
}

// SetDeviceGate 配置跨节点设备协调器。
func (s *SessionTracker) SetDeviceGate(gate *devicegate.Manager) {
	s.deviceGate.Store(gate)
}

// DeviceGate 返回当前跨节点设备协调器。
func (s *SessionTracker) DeviceGate() *devicegate.Manager {
	return s.deviceGate.Load()
}

// DeviceGateEnabled 报告跨节点设备协调器是否处于启用状态。
func (s *SessionTracker) DeviceGateEnabled() bool {
	return s.deviceGate.Load().Enabled()
}

func (s *SessionTracker) getOrCreateUser(userID int) *userSession {
	if userID <= 0 {
		return nil
	}
	s.mu.RLock()
	if s.users != nil {
		if us := s.users[userID]; us != nil {
			s.mu.RUnlock()
			return us
		}
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users == nil {
		s.users = make(map[int]*userSession)
	}
	us := s.users[userID]
	if us == nil {
		us = &userSession{ips: make(map[string]int)}
		s.users[userID] = us
	}
	return us
}

func (s *SessionTracker) getUser(userID int) *userSession {
	if userID <= 0 {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.users == nil {
		return nil
	}
	return s.users[userID]
}

// EnsureUsers 预先初始化给定用户集合的会话槽位，保留仍在线的旧用户槽位直至排空。
func (s *SessionTracker) EnsureUsers(userIDs ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users == nil {
		s.users = make(map[int]*userSession, len(userIDs))
	}
	for _, uid := range userIDs {
		if uid > 0 && s.users[uid] == nil {
			s.users[uid] = &userSession{ips: make(map[string]int)}
		}
	}
}

// DeleteIdleUser 在用户无活跃连接且无待准入预留时移除其会话槽位。
func (s *SessionTracker) DeleteIdleUser(userID int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	us := s.users[userID]
	if us == nil {
		return true
	}
	us.mu.RLock()
	busy := us.activeConns > 0 || us.pendingConns > 0
	us.mu.RUnlock()
	if busy {
		return false
	}
	delete(s.users, userID)
	return true
}

// Reset 清空全部用户连接与中转来源记录。
func (s *SessionTracker) Reset() {
	s.mu.Lock()
	s.users = nil
	s.mu.Unlock()

	s.relayMu.Lock()
	s.relaySources = nil
	s.relayMu.Unlock()
}

func (s *SessionTracker) reportLimit(userID int, kind string, limit, observed int, sourceIP string, build func() *model.LimitSnapshot) {
	if userID <= 0 {
		return
	}
	cl := s.ConnLimiter()
	if cl == nil {
		return
	}
	model.ReportLimit(cl, userID, kind, limit, observed, sourceIP, build)
}

func (s *SessionTracker) checkLocalDeviceLocked(us *userSession, userID int, sourceIP string, limit int) (AdmissionRejection, bool) {
	if s.DeviceGateEnabled() || us == nil || limit <= 0 {
		return AdmissionRejection{}, true
	}
	newKey := deviceip.Normalize(sourceIP)
	if newKey == "" {
		return AdmissionRejection{}, true
	}

	us.mu.RLock()
	if us.ips[sourceIP] > 0 {
		us.mu.RUnlock()
		return AdmissionRejection{}, true
	}
	seen := make(map[string]bool, len(us.ips))
	for ip, count := range us.ips {
		if count > 0 {
			if key := deviceip.Normalize(ip); key != "" {
				seen[key] = true
			}
		}
	}
	us.mu.RUnlock()

	if seen[newKey] || len(seen) < limit {
		return AdmissionRejection{}, true
	}

	observed := len(seen)
	s.reportLimit(userID, model.ConnLimitKindDevice, limit, observed, sourceIP, func() *model.LimitSnapshot {
		return model.NewLimitSnapshot(sourceIP, model.DeviceLimitSources(seen), true)
	})
	return AdmissionRejection{
		Kind:     model.ConnLimitKindDevice,
		Limit:    limit,
		Observed: observed,
	}, false
}

// AdmitLocal 在同一用户准入互斥锁内依次执行本地设备数检查（IPv6 /64 归一）与并发/新建速率门控。
// 放行后：若启用了跨节点 deviceGate，则预留一个 pendingConns 并发名额供后续 AcquireDevice 转正；
// 否则直接登记为活跃连接。userID <= 0（内部匿名/落地连接）直接放行且不计入用户表。
func (s *SessionTracker) AdmitLocal(userID int, sourceIP string, deviceLimit int, hasDeviceLimit bool) (AdmissionRejection, bool) {
	if userID <= 0 {
		return AdmissionRejection{}, true
	}
	us := s.getOrCreateUser(userID)
	us.admissionMu.Lock()
	defer us.admissionMu.Unlock()

	if hasDeviceLimit && deviceLimit > 0 {
		if rej, ok := s.checkLocalDeviceLocked(us, userID, sourceIP, deviceLimit); !ok {
			return rej, false
		}
	}

	us.mu.Lock()
	defer us.mu.Unlock()

	if cl := s.ConnLimiter(); cl != nil {
		current := us.activeConns + us.pendingConns
		if maxConn, ok := cl.MaxConnByUserID(userID); ok && current >= maxConn {
			s.reportLimit(userID, model.ConnLimitKindConcurrent, maxConn, current, sourceIP, func() *model.LimitSnapshot {
				return us.limitSnapshotLocked(sourceIP, false)
			})
			return AdmissionRejection{
				Kind:     model.ConnLimitKindConcurrent,
				Limit:    maxConn,
				Observed: current,
			}, false
		}
		if !cl.AllowNewConn(userID) {
			s.reportLimit(userID, model.ConnLimitKindRate, 0, 0, sourceIP, func() *model.LimitSnapshot {
				return us.limitSnapshotLocked(sourceIP, false)
			})
			return AdmissionRejection{Kind: model.ConnLimitKindRate}, false
		}
	}

	if s.DeviceGateEnabled() {
		us.pendingConns++
	} else {
		us.addActiveLocked(sourceIP)
	}
	return AdmissionRejection{}, true
}

// AcquireDevice 向跨节点协调器申请设备租约，并在返回后校验用户身份是否仍然有效。
// 成功时将预留的 pendingConns 转为活跃连接；失败时释放预留名额并上报 DeniedError 快照。
func (s *SessionTracker) AcquireDevice(ctx context.Context, userID int, sourceIP string, validate func() bool) (*devicegate.Permit, error) {
	gate := s.DeviceGate()
	if !gate.Enabled() || userID <= 0 {
		return nil, nil
	}
	us := s.getOrCreateUser(userID)
	var permit *devicegate.Permit
	var err error
	if deviceip.Normalize(sourceIP) != "" {
		permit, err = gate.Acquire(ctx, userID, sourceIP)
	}
	if err == nil && validate != nil && !validate() {
		permit.Release()
		err = errors.New("设备来源用户已变更")
	}

	us.mu.Lock()
	if us.pendingConns > 0 {
		us.pendingConns--
	}
	if err == nil {
		us.addActiveLocked(sourceIP)
	}
	us.mu.Unlock()

	if err != nil {
		var denied *devicegate.DeniedError
		if errors.As(err, &denied) {
			s.reportLimit(userID, model.ConnLimitKindDevice, denied.Limit, denied.Observed, sourceIP, func() *model.LimitSnapshot {
				if denied.Snapshot != nil {
					return denied.Snapshot
				}
				return model.NewLimitSnapshot(sourceIP, nil, false)
			})
		}
	}
	return permit, err
}

// AdmitDeviceOnly 仅执行本地设备上限检查并在放行时登记活跃来源（供单步设备测试与独立入口使用）。
// 返回 true 表示超限被拒绝。
func (s *SessionTracker) AdmitDeviceOnly(userID int, sourceIP string, deviceLimit int, hasDeviceLimit bool) bool {
	if userID <= 0 {
		return false
	}
	us := s.getOrCreateUser(userID)
	us.admissionMu.Lock()
	defer us.admissionMu.Unlock()

	if hasDeviceLimit && deviceLimit > 0 {
		if _, ok := s.checkLocalDeviceLocked(us, userID, sourceIP, deviceLimit); !ok {
			return true
		}
	}
	us.mu.Lock()
	us.addActiveLocked(sourceIP)
	us.mu.Unlock()
	return false
}

// AdmitConnOnly 仅执行并发连接数与新建速率门控。
// preRegisteredIP=true 表示调用方已提前登记了一次 sourceIP，构建快照时将扣除本次试探计数；
// preRegisteredIP=false 时放行会自动登记一次活跃连接。
func (s *SessionTracker) AdmitConnOnly(userID int, sourceIP string, preRegisteredIP bool) (string, int, int, bool) {
	cl := s.ConnLimiter()
	if cl == nil || userID <= 0 {
		return "", 0, 0, false
	}
	us := s.getOrCreateUser(userID)
	us.admissionMu.Lock()
	defer us.admissionMu.Unlock()

	us.mu.Lock()
	defer us.mu.Unlock()

	current := us.activeConns + us.pendingConns
	if preRegisteredIP && current > 0 {
		current--
	}
	if maxConn, ok := cl.MaxConnByUserID(userID); ok && current >= maxConn {
		s.reportLimit(userID, model.ConnLimitKindConcurrent, maxConn, current, sourceIP, func() *model.LimitSnapshot {
			return us.limitSnapshotLocked(sourceIP, preRegisteredIP)
		})
		return model.ConnLimitKindConcurrent, maxConn, current, true
	}
	if !cl.AllowNewConn(userID) {
		s.reportLimit(userID, model.ConnLimitKindRate, 0, 0, sourceIP, func() *model.LimitSnapshot {
			return us.limitSnapshotLocked(sourceIP, preRegisteredIP)
		})
		return model.ConnLimitKindRate, 0, 0, true
	}
	if !preRegisteredIP {
		us.addActiveLocked(sourceIP)
	}
	return "", 0, 0, false
}

// AddConn 直接登记一条活跃连接。
func (s *SessionTracker) AddConn(userID int, sourceIP string) {
	if userID <= 0 {
		return
	}
	us := s.getOrCreateUser(userID)
	us.mu.Lock()
	us.addActiveLocked(sourceIP)
	us.mu.Unlock()
}

// ReleaseConn 在连接关闭或下游调度失败时归还活跃连接与来源 IP 引用计数。
func (s *SessionTracker) ReleaseConn(userID int, sourceIP string) {
	us := s.getUser(userID)
	if us == nil {
		return
	}
	us.mu.Lock()
	us.removeActiveLocked(sourceIP)
	us.mu.Unlock()
}

// TrackRelaySource 在中转入口记录 (userID, landingNodeID) 的来源 IP 引用计数，返回幂等的释放闭包。
func (s *SessionTracker) TrackRelaySource(userID, nodeID int, sourceIP string) func() {
	if userID <= 0 {
		return nil
	}
	key := relaySourceKey{userID: userID, nodeID: nodeID}
	s.relayMu.Lock()
	if s.relaySources == nil {
		s.relaySources = make(map[relaySourceKey]map[string]int)
	}
	if s.relaySources[key] == nil {
		s.relaySources[key] = make(map[string]int)
	}
	s.relaySources[key][sourceIP]++
	s.relayMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.relayMu.Lock()
			defer s.relayMu.Unlock()
			ips := s.relaySources[key]
			if ips == nil {
				return
			}
			if ips[sourceIP]--; ips[sourceIP] <= 0 {
				delete(ips, sourceIP)
			}
			if len(ips) == 0 {
				delete(s.relaySources, key)
			}
		})
	}
}

// RelayUserAlive 返回中转入口按用户与实际出网逻辑节点拆分的在线来源集合（nodeID=0 表示入口直出）。
func (s *SessionTracker) RelayUserAlive() map[int]map[int]map[string]bool {
	s.relayMu.Lock()
	defer s.relayMu.Unlock()
	if len(s.relaySources) == 0 {
		return nil
	}
	out := make(map[int]map[int]map[string]bool)
	for key, ips := range s.relaySources {
		if len(ips) == 0 {
			continue
		}
		if out[key.userID] == nil {
			out[key.userID] = make(map[int]map[string]bool)
		}
		set := make(map[string]bool, len(ips))
		for ip, n := range ips {
			if n > 0 {
				set[ip] = true
			}
		}
		if len(set) > 0 {
			out[key.userID][key.nodeID] = set
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ActiveCount 返回当前所有已归属用户的活跃连接总数。
func (s *SessionTracker) ActiveCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := 0
	for _, us := range s.users {
		us.mu.RLock()
		total += us.activeConns
		us.mu.RUnlock()
	}
	return total
}

// UserActiveCount 返回指定用户的当前活跃连接数。
func (s *SessionTracker) UserActiveCount(userID int) int {
	us := s.getUser(userID)
	if us == nil {
		return 0
	}
	us.mu.RLock()
	defer us.mu.RUnlock()
	return us.activeConns
}

// UserPendingCount 返回指定用户正在等待跨节点准入的预留连接数。
func (s *SessionTracker) UserPendingCount(userID int) int {
	us := s.getUser(userID)
	if us == nil {
		return 0
	}
	us.mu.RLock()
	defer us.mu.RUnlock()
	return us.pendingConns
}

// UserAliveIPs 返回指定用户当前的活跃来源 IP 集合快照。
func (s *SessionTracker) UserAliveIPs(userID int) map[string]bool {
	us := s.getUser(userID)
	if us == nil {
		return nil
	}
	us.mu.RLock()
	defer us.mu.RUnlock()
	if len(us.ips) == 0 {
		return nil
	}
	out := make(map[string]bool, len(us.ips))
	for ip, n := range us.ips {
		if n > 0 && ip != "" {
			out[ip] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AliveSnapshot 返回全部在线用户的来源 IP 集合与活跃连接总数。
func (s *SessionTracker) AliveSnapshot() (aliveIPs map[int]map[string]bool, connCount int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	aliveIPs = make(map[int]map[string]bool, len(s.users))
	for uid, us := range s.users {
		us.mu.RLock()
		connCount += us.activeConns
		if len(us.ips) > 0 {
			set := make(map[string]bool, len(us.ips))
			for ip, n := range us.ips {
				if n > 0 && ip != "" {
					set[ip] = true
				}
			}
			if len(set) > 0 {
				aliveIPs[uid] = set
			}
		}
		us.mu.RUnlock()
	}
	return aliveIPs, connCount
}

// ConnectionCounts 返回按用户以及按 (用户, 出网节点) 聚合的真实活跃连接条数。
func (s *SessionTracker) ConnectionCounts() (map[int]int, map[int]map[int]int) {
	s.mu.RLock()
	counts := make(map[int]int)
	for uid, us := range s.users {
		us.mu.RLock()
		if us.activeConns > 0 {
			counts[uid] = us.activeConns
		}
		us.mu.RUnlock()
	}
	s.mu.RUnlock()

	s.relayMu.Lock()
	relay := make(map[int]map[int]int)
	for key, ips := range s.relaySources {
		n := 0
		for _, c := range ips {
			n += c
		}
		if n > 0 {
			if relay[key.userID] == nil {
				relay[key.userID] = make(map[int]int)
			}
			relay[key.userID][key.nodeID] += n
		}
	}
	s.relayMu.Unlock()
	return counts, relay
}

// BusyUsers 返回当前存在活跃连接或待准入预留连接的用户集合（供流量账本安全回收判断）。
func (s *SessionTracker) BusyUsers() map[int]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	busy := make(map[int]bool, len(s.users))
	for uid, us := range s.users {
		us.mu.RLock()
		if us.activeConns > 0 || us.pendingConns > 0 {
			busy[uid] = true
		}
		us.mu.RUnlock()
	}
	return busy
}

// IPConnectionSnapshot 返回按用户与完整公网 IP（保留完整 IPv6 地址）统计的活跃连接数。
func (s *SessionTracker) IPConnectionSnapshot() map[int]map[string]int {
	counts := make(map[int]map[string]int)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for uid, us := range s.users {
		us.mu.RLock()
		for source, n := range us.ips {
			if ip := deviceip.PublicAddress(source); ip != "" && n > 0 {
				if counts[uid] == nil {
					counts[uid] = make(map[string]int)
				}
				counts[uid][ip] += n
			}
		}
		us.mu.RUnlock()
	}
	return counts
}

// AppendUsageSample 将当前追踪器的在线用户与按需连接明细合并进 UsageSample，并返回活跃用户连接总数。
func (s *SessionTracker) AppendUsageSample(sample *UsageSample, online map[int]struct{}) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	totalConns := 0
	for uid, us := range s.users {
		us.mu.RLock()
		if us.activeConns > 0 {
			totalConns += us.activeConns
			if online != nil {
				online[uid] = struct{}{}
			}
			if row := sample.Users[uid]; row != nil {
				row.Count += us.activeConns
				for ip, n := range us.ips {
					if n > 0 {
						row.AddConnections(ip, n)
					}
				}
			}
		}
		us.mu.RUnlock()
	}
	return totalConns
}
