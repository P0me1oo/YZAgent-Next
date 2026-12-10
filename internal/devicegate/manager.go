package devicegate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"iter"
	"maps"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
)

const fastSourceShards = 64

type sourceKey struct {
	user int
	ip   string
}

func fastSourceShardIndex(key sourceKey) uint32 {
	h := uint32(key.user)*2654435761 ^ 2166136261
	for i := 0; i < len(key.ip); i++ {
		h ^= uint32(key.ip[i])
		h *= 16777619
	}
	return h & (fastSourceShards - 1)
}

type fastMeta struct {
	ready   bool
	closing bool
	ctx     context.Context
	users   map[int]bool
}

type sourceState struct {
	run               string
	leaseSequence     uint64 // 面板核验身份；与本地用于乱序保护的序号分开。
	key               sourceKey
	lease             string
	connectSeq        atomic.Uint64
	connectedNano     atomic.Int64
	revoked           atomic.Bool
	retired           atomic.Bool
	refs              atomic.Int64
	permitsMu         sync.Mutex
	head              *Permit
	confirmedAt       int64
	expiresAt         int64
	confirmedSequence uint64
	omissionSequence  uint64
	deadline          time.Time
	deadlineRef       atomic.Pointer[time.Time]
	expiry            *time.Timer
}

func storeMaxUint64(dst *atomic.Uint64, val uint64) {
	for {
		cur := dst.Load()
		if val <= cur || dst.CompareAndSwap(cur, val) {
			return
		}
	}
}

func (s *sourceState) tryIncActive() bool {
	for {
		cur := s.refs.Load()
		if cur <= 0 {
			return false
		}
		if s.refs.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (s *sourceState) tryDecNotLast() bool {
	for {
		cur := s.refs.Load()
		if cur <= 1 {
			return false
		}
		if s.refs.CompareAndSwap(cur, cur-1) {
			return true
		}
	}
}

func (s *sourceState) validDeadlineAt(now time.Time) bool {
	deadline := s.deadlineRef.Load()
	return deadline != nil && now.Before(*deadline)
}

func (s *sourceState) attachPermit(p *Permit, now time.Time) bool {
	s.permitsMu.Lock()
	if s.revoked.Load() || s.retired.Load() || !s.validDeadlineAt(now) {
		s.permitsMu.Unlock()
		return false
	}
	p.inList = true
	p.next = s.head
	if s.head != nil {
		s.head.prev = p
	}
	s.head = p
	s.permitsMu.Unlock()
	return true
}

func (s *sourceState) attachPermitLocked(p *Permit) {
	s.permitsMu.Lock()
	p.inList = true
	p.next = s.head
	if s.head != nil {
		s.head.prev = p
	}
	s.head = p
	s.permitsMu.Unlock()
}

func (s *sourceState) detachPermit(p *Permit) {
	s.permitsMu.Lock()
	if p.inList {
		if p.prev != nil {
			p.prev.next = p.next
		} else {
			s.head = p.next
		}
		if p.next != nil {
			p.next.prev = p.prev
		}
		p.prev, p.next, p.inList = nil, nil, false
	}
	s.permitsMu.Unlock()
}

func (s *sourceState) drainPermits() []*Permit {
	s.permitsMu.Lock()
	var out []*Permit
	for p := s.head; p != nil; {
		next := p.next
		p.prev, p.next, p.inList = nil, nil, false
		out = append(out, p)
		p = next
	}
	s.head = nil
	s.permitsMu.Unlock()
	return out
}

// Records are owned by account. A new source only needs that account's snapshot.
// Full synchronization iterates all buckets under the same manager lock.
type userRecords[V any] map[int]map[string]V

func (r userRecords[V]) put(user int, key string, value V) {
	if r[user] == nil {
		r[user] = make(map[string]V)
	}
	r[user][key] = value
}

func (r userRecords[V]) remove(user int, key string) {
	delete(r[user], key)
	if len(r[user]) == 0 {
		delete(r, user)
	}
}

func (r userRecords[V]) records(user int) iter.Seq2[string, V] {
	if user != 0 {
		return maps.All(r[user])
	}
	return func(yield func(string, V) bool) {
		for _, bucket := range r {
			for key, value := range bucket {
				if !yield(key, value) {
					return
				}
			}
		}
	}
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
	remote             Remote
	enabled            atomic.Bool
	fastMeta           atomic.Pointer[fastMeta]
	fastSources        [fastSourceShards]atomic.Pointer[map[sourceKey]*sourceState]
	mu                 sync.Mutex
	syncMu             chan struct{}
	run                string
	ready              bool
	users              map[int]bool
	permissionBarriers map[int]uint64
	closing            bool
	seq                atomic.Uint64
	ctx                context.Context
	cancel             context.CancelFunc
	sources            userRecords[*sourceState]
	flights            userRecords[*flight]
	revoked            map[string]revokedLease
	retired            userRecords[retiredSource]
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
	nextObserve        time.Time
	policy             PermissionVersion
	policyWake         uint64
	retryAfter         time.Time
}

func New(remote Remote, onError func(error)) *Manager {
	return &Manager{remote: remote, stopDone: make(chan struct{}), wake: make(chan struct{}, 1), syncMu: make(chan struct{}, 1), sources: make(userRecords[*sourceState]),
		flights: make(userRecords[*flight]), revoked: make(map[string]revokedLease), retired: make(userRecords[retiredSource]), onError: onError}
}

func (m *Manager) publishFastLocked() {
	m.fastMeta.Store(&fastMeta{
		ready:   m.ready,
		closing: m.closing,
		ctx:     m.ctx,
		users:   m.users,
	})
}

func (m *Manager) lookupFastSource(key sourceKey) *sourceState {
	ptr := m.fastSources[fastSourceShardIndex(key)].Load()
	if ptr == nil {
		return nil
	}
	return (*ptr)[key]
}

func (m *Manager) putFastSourceLocked(source *sourceState) {
	idx := fastSourceShardIndex(source.key)
	old := m.fastSources[idx].Load()
	size := 1
	if old != nil {
		size += len(*old)
	}
	next := make(map[sourceKey]*sourceState, size)
	if old != nil {
		for k, v := range *old {
			next[k] = v
		}
	}
	next[source.key] = source
	m.fastSources[idx].Store(&next)
}

func (m *Manager) deleteFastSourceLocked(key sourceKey, expected *sourceState) {
	idx := fastSourceShardIndex(key)
	old := m.fastSources[idx].Load()
	if old == nil || (*old)[key] != expected {
		return
	}
	if len(*old) <= 1 {
		m.fastSources[idx].Store(nil)
		return
	}
	next := make(map[sourceKey]*sourceState, len(*old)-1)
	for k, v := range *old {
		if k != key {
			next[k] = v
		}
	}
	m.fastSources[idx].Store(&next)
}

func (m *Manager) Enabled() bool { return m != nil && m.enabled.Load() }

func (m *Manager) Start(ctx context.Context) error {
	if m.remote == nil || !m.remote.DeviceHandoverSupported() {
		return nil
	}
	m.mu.Lock()
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.enabled.Store(true)
	m.publishFastLocked()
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
	if reply.Run != run || reply.LeaseCache != 1 {
		return fmt.Errorf("设备来源握手结果无效")
	}
	m.mu.Lock()
	m.ready = !m.closing
	m.publishFastLocked()
	m.invalidateBaselineLocked()
	m.mu.Unlock()
	return nil
}

// tryAcquireFast 在来源已有生效引用时无锁完成复用，不获取管理器互斥锁，也不分配超时上下文。
func (m *Manager) tryAcquireFast(userID int, ip string) (*Permit, error, bool) {
	meta := m.fastMeta.Load()
	if meta == nil || !meta.ready || meta.closing || meta.ctx == nil || meta.ctx.Err() != nil {
		return nil, nil, false
	}
	if meta.users != nil && !meta.users[userID] {
		return nil, ErrRevoked, true
	}
	key := sourceKey{user: userID, ip: ip}
	source := m.lookupFastSource(key)
	now := time.Now()
	if source == nil || source.revoked.Load() || source.retired.Load() || !source.validDeadlineAt(now) {
		return nil, nil, false
	}
	if !source.tryIncActive() {
		return nil, nil, false
	}
	p := &Permit{manager: m, source: source}
	if !source.attachPermit(p, now) {
		m.releaseRef(source)
		return nil, nil, false
	}
	metaAfter := m.fastMeta.Load()
	if metaAfter == nil || !metaAfter.ready || metaAfter.closing || metaAfter.ctx == nil || metaAfter.ctx.Err() != nil {
		p.Release()
		return nil, ErrNotReady, true
	}
	if metaAfter.users != nil && !metaAfter.users[userID] {
		p.Release()
		return nil, ErrRevoked, true
	}
	seq := m.seq.Add(1)
	storeMaxUint64(&source.connectSeq, seq)
	source.connectedNano.Store(now.UnixNano())
	return p, nil, true
}

// Acquire 优先复用已核验且未到期的许可，账号与节点权限仍由本地用户名单约束。
func (m *Manager) Acquire(ctx context.Context, userID int, rawIP string) (*Permit, error) {
	if !m.Enabled() || userID <= 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ip := deviceip.PublicAddress(rawIP)
	if ip == "" {
		return nil, nil
	}
	if p, err, ok := m.tryAcquireFast(userID, ip); ok {
		return p, err
	}
	key := sourceKey{user: userID, ip: ip}
	var waitCtx context.Context
	waiting := false
	for {
		m.mu.Lock()
		checkCtx := ctx
		if waitCtx != nil {
			checkCtx = waitCtx
		}
		if err := checkCtx.Err(); err != nil {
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
		if source := m.sources[key.user][key.ip]; source != nil {
			if !source.revoked.Load() && time.Now().Before(source.deadline) {
				p := m.permitLocked(source)
				m.mu.Unlock()
				return p, nil
			}
		}
		// 每个需要等待核验的连接独立计算等待时限，重新申请也不能重置已消耗的时间。
		if waitCtx == nil {
			var cancel context.CancelFunc
			waitCtx, cancel = context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			if err := waitCtx.Err(); err != nil {
				m.mu.Unlock()
				return nil, err
			}
		}
		if !waiting {
			// 停止时同时等待连接领取或归还预留引用，不能只等远端任务。
			m.callWG.Add(1)
			defer m.callWG.Done()
			waiting = true
		}
		current := m.flights[key.user][key.ip]
		if current == nil {
			seq := m.seq.Add(1)
			requestCtx, reqCancel := context.WithTimeout(m.ctx, 8*time.Second)
			current = &flight{sequence: seq, done: make(chan struct{}), cancel: reqCancel,
				waiters: make(map[*admissionWaiter]struct{})}
			m.flights.put(key.user, key.ip, current)
			m.changedLocked()
			run := m.run
			m.callWG.Add(1)
			go m.admit(requestCtx, key, run, current)
		}
		waiter := &admissionWaiter{ctx: waitCtx}
		current.waiters[waiter] = struct{}{}
		m.mu.Unlock()

		select {
		case <-waitCtx.Done():
		case <-m.ctx.Done():
		case <-current.done:
		}
		m.mu.Lock()
		delete(current.waiters, waiter)
		if len(current.waiters) == 0 && m.flights[key.user][key.ip] == current {
			// 全部连接已退出，取消共享任务。新连接等它清理后重新申请，
			// 不与尚未结束的旧序号并行，也不继承它的取消结果。
			current.abandoned = true
			current.cancel()
		}
		permit, err, abandoned := waiter.permit, current.err, current.abandoned
		stopped := m.closing || m.ctx.Err() != nil
		m.mu.Unlock()
		if ctxErr := waitCtx.Err(); ctxErr != nil {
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
		source := m.sources[key.user][key.ip]
		if source == nil || source.lease != reply.Lease || source.revoked.Load() || !time.Now().Before(source.deadline) {
			err = ErrRevoked
		}
	}
	if err == nil {
		for waiter := range current.waiters {
			if waiter.ctx.Err() != nil {
				continue
			}
			source := m.sources[key.user][key.ip]
			// 在唤醒前为每个有效连接保留引用，先醒来的短连接释放时
			// 不会让其他仍在领取授权的连接重新请求面板。
			waiter.permit = m.permitLocked(source)
		}
	}
	m.flights.remove(key.user, key.ip)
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
	if source.refs.Add(1) == 1 {
		m.changedLocked()
	}
	seq := m.seq.Add(1)
	storeMaxUint64(&source.connectSeq, seq)
	source.connectedNano.Store(time.Now().UnixNano())
	p := &Permit{manager: m, source: source}
	source.attachPermitLocked(p)
	return p
}

func (m *Manager) releaseRef(source *sourceState) {
	if source.tryDecNotLast() {
		return
	}
	m.mu.Lock()
	if source.refs.Add(-1) == 0 && m.sources[source.key.user][source.key.ip] == source {
		m.changedLocked()
		if source.revoked.Load() || m.closing || !time.Now().Before(source.deadline) {
			m.removeSourceLocked(source)
		}
	}
	m.mu.Unlock()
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
	seq := m.seq.Add(1)
	snapshot := Snapshot{Run: m.run, Sequence: seq, Pending: []uint64{}, Sources: []Source{}, Retired: []Revocation{}}
	snapshot.change, snapshot.generation = m.change, m.generation
	snapshot.LeaseCache = 1
	for _, retired := range m.retired.records(user) {
		snapshot.Retired = append(snapshot.Retired, retired.item)
	}
	for _, f := range m.flights.records(user) {
		snapshot.Pending = append(snapshot.Pending, f.sequence)
	}
	nowNano := time.Now().UnixNano()
	for _, s := range m.sources.records(user) {
		if s.refs.Load() > 0 {
			ageMS := max(int64(0), (nowNano-s.connectedNano.Load())/int64(time.Millisecond))
			snapshot.Sources = append(snapshot.Sources, Source{UserID: s.key.user, IP: s.key.ip, Lease: s.lease,
				ConnectSequence: s.connectSeq.Load(), AgeMS: ageMS})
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
	for lease, retired := range m.retired.records(userID) {
		if retired.sequence <= snapshot.Sequence {
			m.retired.remove(retired.item.UserID, lease)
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
	m.policy = PermissionVersion{}
	m.publishFastLocked()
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
	for _, item := range items {
		if item.UserID <= 0 || !validLease(item.Lease) {
			continue
		}
		source := m.sources[item.UserID][item.IP]
		previous, seen := m.revoked[item.Lease]
		if sequence != 0 && ((seen && sequence <= previous.sequence) ||
			(source != nil && source.lease == item.Lease && sequence < source.confirmedSequence)) {
			continue
		}
		seq := m.seq.Add(1)
		m.revoked[item.Lease] = revokedLease{until: now.Add(leaseGrace + time.Minute), barrier: seq,
			sequence: max(sequence, previous.sequence)}
		if source == nil || source.lease != item.Lease {
			m.retireLocked(item)
			continue
		}
		source.revoked.Store(true)
		if source.expiry != nil {
			source.expiry.Stop()
		}
		permits = append(permits, source.drainPermits()...)
		if source.refs.Load() == 0 {
			m.removeSourceLocked(source)
		}
	}
	return permits
}

func (m *Manager) closeAll() {
	var permits []*Permit
	m.mu.Lock()
	for _, source := range m.sources.records(0) {
		source.revoked.Store(true)
		if source.expiry != nil {
			source.expiry.Stop()
		}
		permits = append(permits, source.drainPermits()...)
		if source.refs.Load() == 0 {
			m.removeSourceLocked(source)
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
		m.publishFastLocked()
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
	prev     *Permit
	next     *Permit
	inList   bool
	mu       sync.Mutex
	closing  atomic.Bool
	close    func()
	released atomic.Bool
}

// Bind 可先绑定取消拨号，再绑定真实关闭。迟到的绑定同样执行已收到的撤销。
func (p *Permit) Bind(close func()) {
	if p == nil {
		return
	}
	p.mu.Lock()
	closing := p.closing.Load() || p.released.Load() || p.source.revoked.Load() || p.source.retired.Load()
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
	p.closing.Store(true)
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
	if p.closing.Load() || p.released.Load() {
		return false
	}
	s := p.source
	if s.revoked.Load() || s.retired.Load() {
		return false
	}
	return s.validDeadlineAt(time.Now())
}

func (p *Permit) Release() {
	if p == nil || !p.released.CompareAndSwap(false, true) {
		return
	}
	p.source.detachPermit(p)
	p.manager.releaseRef(p.source)
}

// NewConnection 用于共享同一授权的隧道，仅新建内部连接时更新时间，收发数据不会续期排序。
func (p *Permit) NewConnection() bool {
	if p == nil {
		return true
	}
	if !p.Valid() {
		return false
	}
	s := p.source
	seq := p.manager.seq.Add(1)
	storeMaxUint64(&s.connectSeq, seq)
	s.connectedNano.Store(time.Now().UnixNano())
	return p.Valid()
}
