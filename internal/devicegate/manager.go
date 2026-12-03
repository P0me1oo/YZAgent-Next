package devicegate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
)

type sourceKey struct {
	user int
	ip   string
}

type sourceState struct {
	run               string
	leaseSequence     uint64 // 面板核验身份；与本地用于乱序保护的序号分开。
	key               sourceKey
	lease             string
	connected         time.Time
	sequence          uint64
	revoked           bool
	permits           map[*Permit]struct{}
	confirmedAt       int64
	expiresAt         int64
	confirmedSequence uint64
	omissionSequence  uint64
	deadline          time.Time
	expiry            *time.Timer
}

type flight struct {
	sequence  uint64
	done      chan struct{}
	err       error
	cancel    context.CancelFunc
	waiters   map[*admissionWaiter]struct{}
	abandoned bool
}

type admissionWaiter struct {
	ctx    context.Context
	permit *Permit
}

type retiredSource struct {
	item     Revocation
	sequence uint64
}

type revokedLease struct {
	until    time.Time
	barrier  uint64 // 撤销时已采样的请求不能恢复许可。
	sequence uint64 // 已处理的远端撤销序号；零表示本地撤销。
}

// Manager 持有实际连接的来源引用，只有关闭回调释放后才向面板确认来源离线。
type Manager struct {
	exclusionBarrier   uint64
	exclusionFilter    *deviceip.Filter
	remote             Remote
	enabled            atomic.Bool
	mu                 sync.Mutex
	syncMu             chan struct{}
	run                string
	ready              bool
	users              map[int]bool
	permissionBarriers map[int]uint64
	closing            bool
	seq                uint64
	ctx                context.Context
	cancel             context.CancelFunc
	sources            map[sourceKey]*sourceState
	flights            map[sourceKey]*flight
	revoked            map[string]revokedLease
	retired            map[string]retiredSource
	loopWG             sync.WaitGroup
	callWG             sync.WaitGroup
	stopOnce           sync.Once
	stopDone           chan struct{}
	onError            func(error)
	wake               chan struct{}
	change             uint64
	syncedChange       uint64
	generation         uint64
	baseline           Snapshot
	nextRenew          time.Time
	nextFull           time.Time
	nextCheck          time.Time
	retryAfter         time.Time
}

func New(remote Remote, onError func(error)) *Manager {
	return &Manager{remote: remote, stopDone: make(chan struct{}), wake: make(chan struct{}, 1), syncMu: make(chan struct{}, 1), sources: make(map[sourceKey]*sourceState),
		flights: make(map[sourceKey]*flight), revoked: make(map[string]revokedLease), retired: make(map[string]retiredSource), onError: onError}
}

func (m *Manager) Enabled() bool { return m != nil && m.enabled.Load() }

func (m *Manager) Start(ctx context.Context) error {
	if m.remote == nil || !m.remote.DeviceHandoverSupported() {
		return nil
	}
	m.mu.Lock()
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.enabled.Store(true)
	m.mu.Unlock()
	err := m.begin(ctx)
	m.loopWG.Go(func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		batch := time.NewTimer(time.Hour)
		batch.Stop()
		defer batch.Stop()
		var batchC <-chan time.Time
		var lastError time.Time
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-m.wake:
				if batchC == nil {
					batch.Reset(200 * time.Millisecond)
					batchC = batch.C
				}
				continue
			case <-batchC:
				batchC = nil
			case <-ticker.C:
			}
			m.mu.Lock()
			ready := m.ready
			m.mu.Unlock()
			var err error
			if ready {
				err = m.syncDue(m.ctx, time.Now())
			} else {
				err = m.begin(m.ctx)
			}
			if err != nil && m.onError != nil && time.Since(lastError) >= 30*time.Second {
				m.onError(err)
				lastError = time.Now()
			}
		}
	})
	return err
}

func (m *Manager) begin(ctx context.Context) error {
	if err := m.lockSync(ctx); err != nil {
		return err
	}
	defer m.unlockSync()
	m.mu.Lock()
	if m.closing || len(m.sources) != 0 || len(m.flights) != 0 {
		m.mu.Unlock()
		return ErrNotReady
	}
	if m.run == "" {
		var run [16]byte
		if _, err := rand.Read(run[:]); err != nil {
			m.mu.Unlock()
			return err
		}
		m.run = hex.EncodeToString(run[:])
		m.permissionBarriers = nil
	}
	run := m.run
	m.mu.Unlock()
	reply, err := m.remote.BeginDeviceSession(ctx, run)
	if err != nil {
		return err
	}
	if reply.Version != SyncVersion || reply.Run != run || reply.LeaseCache != 1 {
		return fmt.Errorf("设备来源握手结果无效")
	}
	m.mu.Lock()
	m.ready = !m.closing
	m.invalidateBaselineLocked()
	m.mu.Unlock()
	return nil
}

// Acquire 优先复用已核验且未到期的许可，账号与节点权限仍由本地用户名单约束。
func (m *Manager) Acquire(ctx context.Context, userID int, rawIP string) (*Permit, error) {
	if !m.Enabled() || userID <= 0 {
		return nil, nil
	}
	ip := deviceip.PublicAddress(rawIP)
	if ip == "" {
		return nil, nil
	}
	key := sourceKey{user: userID, ip: ip}
	// 每个连接独立计算等待时限，重新申请也不能重置已消耗的时间。
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	waiting := false
	for {
		m.mu.Lock()
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return nil, err
		}
		if !m.ready || m.closing || m.ctx.Err() != nil {
			m.mu.Unlock()
			return nil, ErrNotReady
		}
		if m.users != nil && !m.users[userID] {
			m.mu.Unlock()
			return nil, ErrRevoked
		}
		if m.exclusionFilter != nil && m.exclusionFilter.CountKey(ip) == "" {
			m.mu.Unlock()
			return nil, nil
		}
		if source := m.sources[key]; source != nil {
			if !source.revoked && time.Now().Before(source.deadline) {
				p := m.permitLocked(source)
				m.mu.Unlock()
				return p, nil
			}
		}
		if !waiting {
			// 停止时同时等待连接领取或归还预留引用，不能只等远端任务。
			m.callWG.Add(1)
			defer m.callWG.Done()
			waiting = true
		}
		current := m.flights[key]
		if current == nil {
			m.seq++
			requestCtx, cancel := context.WithTimeout(m.ctx, 8*time.Second)
			current = &flight{sequence: m.seq, done: make(chan struct{}), cancel: cancel,
				waiters: make(map[*admissionWaiter]struct{})}
			m.flights[key] = current
			m.changedLocked()
			run := m.run
			m.callWG.Add(1)
			go m.admit(requestCtx, key, run, current)
		}
		waiter := &admissionWaiter{ctx: ctx}
		current.waiters[waiter] = struct{}{}
		m.mu.Unlock()

		select {
		case <-ctx.Done():
		case <-m.ctx.Done():
		case <-current.done:
		}
		m.mu.Lock()
		delete(current.waiters, waiter)
		if len(current.waiters) == 0 && m.flights[key] == current {
			// 全部连接已退出，取消共享任务。新连接等它清理后重新申请，
			// 不与尚未结束的旧序号并行，也不继承它的取消结果。
			current.abandoned = true
			current.cancel()
		}
		permit, err, abandoned := waiter.permit, current.err, current.abandoned
		stopped := m.closing || m.ctx.Err() != nil
		m.mu.Unlock()
		if ctxErr := ctx.Err(); ctxErr != nil {
			permit.Release()
			return nil, ctxErr
		}
		if stopped {
			permit.Release()
			return nil, ErrNotReady
		}
		if abandoned {
			continue
		}
		return permit, err
	}
}

// 共享申请归属于来源，单个连接取消只移除自己的等待和预留授权。
func (m *Manager) admit(ctx context.Context, key sourceKey, run string, current *flight) {
	defer m.callWG.Done()
	defer current.cancel()
	reply, err := m.request(ctx, AdmissionRequest{Run: run, Sequence: current.sequence, UserID: key.user, IP: key.ip})
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		if m.users != nil && !m.users[key.user] {
			err = ErrRevoked
		}
	}
	if err == nil {
		switch {
		case !m.ready || m.closing || m.run != run || m.ctx.Err() != nil:
			err = ErrNotReady
		case ctx.Err() != nil:
			err = ctx.Err()
		case current.abandoned:
			err = context.Canceled
		}
	}
	if err == nil {
		// 核验返回到分配连接之间可能发生到期或撤销，不能据迟到结果重建空许可。
		source := m.sources[key]
		if source == nil || source.lease != reply.Lease || source.revoked || !time.Now().Before(source.deadline) {
			err = ErrRevoked
		}
	}
	if err == nil {
		for waiter := range current.waiters {
			if waiter.ctx.Err() != nil {
				continue
			}
			source := m.sources[key]
			// 在唤醒前为每个有效连接保留引用，先醒来的短连接释放时
			// 不会让其他仍在领取授权的连接重新请求面板。
			waiter.permit = m.permitLocked(source)
		}
	}
	delete(m.flights, key)
	m.changedLocked()
	current.err = err
	close(current.done)
}

func validLease(value string) bool {
	if len(value) != 32 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (m *Manager) permitLocked(source *sourceState) *Permit {
	if len(source.permits) == 0 {
		m.changedLocked()
	}
	m.seq++
	source.sequence, source.connected = m.seq, time.Now()
	p := &Permit{manager: m, source: source}
	source.permits[p] = struct{}{}
	return p
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *Manager) snapshotLocked() Snapshot {
	return m.userSnapshotLocked(0)
}

func (m *Manager) userSnapshotLocked(user int) Snapshot {
	m.seq++
	snapshot := Snapshot{Run: m.run, Sequence: m.seq, Pending: []uint64{}, Sources: []Source{}, Retired: []Revocation{}}
	snapshot.change, snapshot.generation = m.change, m.generation
	snapshot.LeaseCache = 1
	for _, retired := range m.retired {
		if user != 0 && retired.item.UserID != user {
			continue
		}
		snapshot.Retired = append(snapshot.Retired, retired.item)
	}
	for key, f := range m.flights {
		if user != 0 && key.user != user {
			continue
		}
		snapshot.Pending = append(snapshot.Pending, f.sequence)
	}
	for _, s := range m.sources {
		if user != 0 && s.key.user != user {
			continue
		}
		if len(s.permits) > 0 {
			snapshot.Sources = append(snapshot.Sources, Source{UserID: s.key.user, IP: s.key.ip, Lease: s.lease,
				ConnectSequence: s.sequence, AgeMS: max(0, time.Since(s.connected).Milliseconds())})
		}
	}
	sort.Slice(snapshot.Pending, func(i, j int) bool { return snapshot.Pending[i] < snapshot.Pending[j] })
	sort.Slice(snapshot.Sources, func(i, j int) bool { return snapshot.Sources[i].Lease < snapshot.Sources[j].Lease })
	sort.Slice(snapshot.Retired, func(i, j int) bool { return snapshot.Retired[i].Lease < snapshot.Retired[j].Lease })
	return snapshot
}

func (m *Manager) Sync(ctx context.Context) error {
	if !m.Enabled() {
		return nil
	}
	if err := m.lockSync(ctx); err != nil {
		return err
	}
	defer m.unlockSync()
	return m.sendSnapshot(ctx, m.Snapshot(), "full")
}

func (m *Manager) confirmSnapshot(snapshot Snapshot, userID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ready || m.run != snapshot.Run {
		return
	}
	for lease, retired := range m.retired {
		if retired.sequence <= snapshot.Sequence && (userID == 0 || retired.item.UserID == userID) {
			delete(m.retired, lease)
		}
	}
}

func (m *Manager) loseSession(run string) {
	m.mu.Lock()
	if m.run != run {
		m.mu.Unlock()
		return
	}
	m.ready, m.run = false, ""
	m.invalidateBaselineLocked()
	m.mu.Unlock()
	m.closeAll()
}

func (m *Manager) lockSync(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m.syncMu <- struct{}{}:
		if err := ctx.Err(); err != nil {
			m.unlockSync()
			return err
		}
		return nil
	}
}

func (m *Manager) unlockSync() { <-m.syncMu }

func (m *Manager) ApplyRevocations(items []Revocation) {
	m.applyRevocations(items, 0, "")
}

func (m *Manager) applyRevocations(items []Revocation, sequence uint64, run string) {
	m.mu.Lock()
	if run != "" && m.run != run {
		m.mu.Unlock()
		return
	}
	permits := m.revokeLocked(items, sequence)
	m.mu.Unlock()
	revokePermits(permits)
}

// 调用方持有状态锁，先标记失效，再在锁外执行真实关闭。
func (m *Manager) revokeLocked(items []Revocation, sequence uint64) []*Permit {
	var permits []*Permit
	now := time.Now()
	for lease, record := range m.revoked {
		if now.After(record.until) {
			delete(m.revoked, lease)
		}
	}
	for _, item := range items {
		if item.UserID <= 0 || !validLease(item.Lease) {
			continue
		}
		source := m.sources[sourceKey{user: item.UserID, ip: item.IP}]
		previous, seen := m.revoked[item.Lease]
		if sequence != 0 && ((seen && sequence <= previous.sequence) ||
			(source != nil && source.lease == item.Lease && sequence < source.confirmedSequence)) {
			continue
		}
		m.seq++
		m.revoked[item.Lease] = revokedLease{until: now.Add(leaseGrace + time.Minute), barrier: m.seq,
			sequence: max(sequence, previous.sequence)}
		if source == nil || source.lease != item.Lease {
			m.retireLocked(item)
			continue
		}
		source.revoked = true
		if source.expiry != nil {
			source.expiry.Stop()
		}
		if len(source.permits) == 0 {
			m.removeSourceLocked(source)
		}
		for permit := range source.permits {
			permits = append(permits, permit)
		}
	}
	return permits
}

func (m *Manager) closeAll() {
	var permits []*Permit
	m.mu.Lock()
	for _, source := range m.sources {
		source.revoked = true
		if source.expiry != nil {
			source.expiry.Stop()
		}
		if len(source.permits) == 0 {
			m.removeSourceLocked(source)
		}
		for permit := range source.permits {
			permits = append(permits, permit)
		}
	}
	m.mu.Unlock()
	revokePermits(permits)
}

// 同时发起全部关闭，并保持调用返回前已执行回调的原有约定。
func revokePermits(permits []*Permit) {
	var closing sync.WaitGroup
	for _, permit := range permits {
		closing.Go(permit.revoke)
	}
	closing.Wait()
}

// Stop 在核心停止后调用，最后的空快照确认真实关闭；不会用清空计数代替关闭连接。
func (m *Manager) Stop(ctx context.Context) error {
	if !m.Enabled() {
		return nil
	}
	m.stopOnce.Do(func() {
		m.mu.Lock()
		m.closing, m.ready = true, false
		cancel := m.cancel
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		go func() {
			m.closeAll()
			m.callWG.Wait()
			m.loopWG.Wait()
			close(m.stopDone)
		}()
	})
	select {
	case <-ctx.Done():
		return fmt.Errorf("等待设备来源关闭: %w", ctx.Err())
	case <-m.stopDone:
	}
	return m.Sync(ctx)
}

type Permit struct {
	manager  *Manager
	source   *sourceState
	mu       sync.Mutex
	closing  bool
	close    func()
	released atomic.Bool
}

// Bind 可先绑定取消拨号，再绑定真实关闭。迟到的绑定同样执行已收到的撤销。
func (p *Permit) Bind(close func()) {
	if p == nil {
		return
	}
	p.mu.Lock()
	closing := p.closing || p.released.Load()
	if !closing {
		p.close = close
	}
	p.mu.Unlock()
	if closing && close != nil {
		close()
	}
}

func (p *Permit) revoke() {
	p.mu.Lock()
	p.closing = true
	close := p.close
	p.close = nil
	p.mu.Unlock()
	if close != nil {
		close()
	}
}

func (p *Permit) Valid() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	valid := !p.closing && !p.released.Load()
	p.mu.Unlock()
	if !valid {
		return false
	}
	m := p.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	return !p.source.revoked && time.Now().Before(p.source.deadline)
}

func (p *Permit) Release() {
	if p == nil || !p.released.CompareAndSwap(false, true) {
		return
	}
	m := p.manager
	m.mu.Lock()
	delete(p.source.permits, p)
	if len(p.source.permits) == 0 && m.sources[p.source.key] == p.source {
		m.changedLocked()
		if p.source.revoked || m.closing || !time.Now().Before(p.source.deadline) {
			m.removeSourceLocked(p.source)
		}
	}
	m.mu.Unlock()
}

// NewConnection 用于共享同一授权的隧道，仅新建内部连接时更新时间，收发数据不会续期排序。
func (p *Permit) NewConnection() bool {
	if p == nil {
		return true
	}
	if !p.Valid() {
		return false
	}
	m := p.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.released.Load() || p.source.revoked || m.sources[p.source.key] != p.source || !time.Now().Before(p.source.deadline) {
		return false
	}
	m.seq++
	p.source.sequence, p.source.connected = m.seq, time.Now()
	return true
}
