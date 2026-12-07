package devicegate

import (
	"context"
	"errors"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testRemote struct {
	calls atomic.Int64
	admit func(context.Context, AdmissionRequest) (AdmissionReply, error)
	sync  func(context.Context, Snapshot) (SyncReply, error)
}

func (*testRemote) DeviceHandoverSupported() bool { return true }
func (*testRemote) BeginDeviceSession(_ context.Context, run string) (BeginReply, error) {
	return BeginReply{Version: 3, Run: run, LeaseCache: 1}, nil
}
func (r *testRemote) AdmitDeviceSource(ctx context.Context, request AdmissionRequest) (AdmissionReply, error) {
	n := r.calls.Add(1)
	reply := AdmissionReply{Status: "allowed", Lease: fmt.Sprintf("%032x", n)}
	var err error
	if r.admit != nil {
		reply, err = r.admit(ctx, request)
	}
	reply.Sync = &SyncReply{Run: request.Run, Sequence: request.Snapshot.Sequence}
	reply.ConfirmedAt = time.Now().UnixMilli()
	reply.ServerTime, reply.ExpiresAt = reply.ConfirmedAt, reply.ConfirmedAt+60000
	return reply, err
}
func (r *testRemote) SyncDeviceSession(ctx context.Context, s Snapshot) (SyncReply, error) {
	reply := SyncReply{Run: s.Run, Sequence: s.Sequence}
	var err error
	if r.sync != nil {
		reply, err = r.sync(ctx, s)
	}
	reply.LeaseCache, reply.ServerTime = 1, time.Now().UnixMilli()
	return reply, err
}

func testManager(t *testing.T, r *testRemote) *Manager {
	t.Helper()
	m := New(r, nil)
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})
	return m
}

func acquire(t *testing.T, m *Manager, user int, ip string) *Permit {
	t.Helper()
	p, err := m.Acquire(t.Context(), user, ip)
	if err != nil || p == nil {
		t.Fatalf("来源准入失败：%v", err)
	}
	t.Cleanup(p.Release)
	return p
}

func TestRevocationWaitsForCloseAndIsScopedToAccountAndLease(t *testing.T) {
	r := &testRemote{}
	m := testManager(t, r)
	a := acquire(t, m, 1, "8.8.8.8")
	b := acquire(t, m, 1, "8.8.8.8")
	other := acquire(t, m, 2, "8.8.8.8")
	if r.calls.Load() != 2 {
		t.Fatal("已有来源的新连接不应再次请求面板")
	}
	var closed atomic.Int64
	a.Bind(func() { closed.Add(1) })
	b.Bind(func() { closed.Add(1) })
	other.Bind(func() { t.Error("误关了共用出口的另一个账号") })
	item := Revocation{UserID: 1, IP: "8.8.8.8", Lease: a.source.lease}
	m.ApplyRevocations([]Revocation{item, item})
	if closed.Load() != 2 || len(m.Snapshot().Sources) != 2 {
		t.Fatal("关闭请求应幂等，回调尚未释放时不能提前清空来源")
	}
	a.Release()
	if len(m.Snapshot().Sources) != 2 {
		t.Fatal("同一来源还有一条连接，不能提前确认关闭")
	}
	b.Release()
	s := m.Snapshot()
	if len(s.Sources) != 1 || s.Sources[0].UserID != 2 || !other.Valid() {
		t.Fatal("关闭结果未按账号隔离")
	}
}

func TestLateGrantCannotResurrectRevokedSource(t *testing.T) {
	started, proceed := make(chan AdmissionRequest, 1), make(chan struct{})
	lease := strings.Repeat("a", 32)
	r := &testRemote{admit: func(ctx context.Context, request AdmissionRequest) (AdmissionReply, error) {
		started <- request
		select {
		case <-proceed:
			return AdmissionReply{Status: "allowed", Lease: lease}, nil
		case <-ctx.Done():
			return AdmissionReply{}, ctx.Err()
		}
	}}
	m := testManager(t, r)
	done := make(chan error, 1)
	go func() { _, err := m.Acquire(t.Context(), 1, "8.8.8.8"); done <- err }()
	request := <-started
	s := m.Snapshot()
	if len(s.Pending) != 1 || s.Pending[0] != request.Sequence || len(s.Sources) != 0 {
		t.Fatal("尚未完成的授权必须在快照中保留，不能误认为已关闭")
	}
	m.ApplyRevocations([]Revocation{{UserID: 1, IP: "8.8.8.8", Lease: lease}})
	close(proceed)
	if err := <-done; !errors.Is(err, ErrRevoked) {
		t.Fatalf("迟到的旧授权应拒绝，得到 %v", err)
	}
	s = m.Snapshot()
	if len(s.Pending) != 0 || len(s.Sources) != 0 {
		t.Fatal("被撤销的迟到请求遗留了来源")
	}
}

func TestRevocationBeforeConnectionBindingClosesLateConnection(t *testing.T) {
	m := testManager(t, &testRemote{})
	p := acquire(t, m, 1, "8.8.8.8")
	m.ApplyRevocations([]Revocation{{UserID: 1, IP: "8.8.8.8", Lease: p.source.lease}})
	if len(m.Snapshot().Sources) != 1 {
		t.Fatal("拨号尚未结束，不能伪造关闭确认")
	}
	closed := false
	p.Bind(func() { closed = true; p.Release() })
	if !closed || p.Valid() || len(m.Snapshot().Sources) != 0 {
		t.Fatal("迟到的连接必须立即关闭并释放")
	}
}

func TestStaleRevocationDoesNotCloseReturnedSource(t *testing.T) {
	m := testManager(t, &testRemote{})
	old := acquire(t, m, 1, "8.8.8.8")
	item := Revocation{UserID: 1, IP: "8.8.8.8", Lease: old.source.lease}
	m.ApplyRevocations([]Revocation{item})
	old.Release()
	current := acquire(t, m, 1, "8.8.8.8")
	current.Bind(func() { t.Error("迟到的撤销误关了重新获准的来源") })
	m.ApplyRevocations([]Revocation{item})
	if !current.Valid() || len(m.Snapshot().Sources) != 1 || current.source.lease == item.Lease {
		t.Fatal("重新接入必须使用独立授权")
	}
}

func TestSnapshotAndTrafficDoNotChangeLastNewConnection(t *testing.T) {
	m := testManager(t, &testRemote{})
	p := acquire(t, m, 1, "8.8.8.8")
	first := m.Snapshot().Sources[0]
	second := m.Snapshot().Sources[0]
	if first.ConnectSequence != second.ConnectSequence {
		t.Fatal("重复上报不能让长连接变成最近新建")
	}
	if !p.NewConnection() || m.Snapshot().Sources[0].ConnectSequence <= first.ConnectSequence {
		t.Fatal("真正新建连接后必须更新排序依据")
	}
}

func TestDeniedAndMalformedAdmissionsNeverCreateSource(t *testing.T) {
	for _, reply := range []AdmissionReply{
		{Status: "denied", Limit: 2, Observed: 2, Reason: "cooldown"},
		{Status: "allowed", Lease: "invalid"},
		{Status: "unexpected"},
	} {
		t.Run(reply.Status, func(t *testing.T) {
			r := &testRemote{admit: func(context.Context, AdmissionRequest) (AdmissionReply, error) { return reply, nil }}
			m := testManager(t, r)
			if p, err := m.Acquire(t.Context(), 1, "8.8.8.8"); p != nil || err == nil {
				t.Fatal("失败授权不应创建来源")
			}
			if len(m.Snapshot().Sources) != 0 || len(m.Snapshot().Pending) != 0 {
				t.Fatal("失败请求遗留了名额")
			}
		})
	}
}

func TestDeniedAdmissionCarriesPanelSnapshot(t *testing.T) {
	expected := &model.LimitSnapshot{OccurredAt: time.Now().Unix(), SourceIP: "8.8.8.8", ActiveIPs: []string{"1.1.1.1"}, ActiveKnown: true, ActiveTotal: 1}
	m := testManager(t, &testRemote{admit: func(context.Context, AdmissionRequest) (AdmissionReply, error) {
		return AdmissionReply{Status: "denied", Limit: 1, Observed: 1, Reason: "cooldown", LimitSnapshot: expected}, nil
	}})
	_, err := m.Acquire(t.Context(), 1, "8.8.8.8")
	var denied *DeniedError
	if !errors.As(err, &denied) || denied.Snapshot != expected {
		t.Fatalf("拒绝快照未传递：%v", err)
	}
}

func TestSessionLossClosesExistingConnectionsBeforeReinitializing(t *testing.T) {
	var lost atomic.Bool
	r := &testRemote{sync: func(_ context.Context, s Snapshot) (SyncReply, error) {
		if lost.Load() {
			return SyncReply{}, ErrSessionLost
		}
		return SyncReply{Run: s.Run, Sequence: s.Sequence}, nil
	}}
	m := testManager(t, r)
	p := acquire(t, m, 1, "8.8.8.8")
	var closing atomic.Bool
	p.Bind(func() { closing.Store(true) })
	lost.Store(true)
	if err := m.Sync(t.Context()); !errors.Is(err, ErrSessionLost) || !closing.Load() {
		t.Fatal("会话失效必须停止旧连接的继续使用")
	}
	if err := m.begin(t.Context()); !errors.Is(err, ErrNotReady) {
		t.Fatal("旧连接尚未实际关闭时不能重建空会话")
	}
	p.Release()
	lost.Store(false)
	if err := m.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	acquire(t, m, 1, "1.1.1.1")
}

func TestCloseAcknowledgmentDoesNotDiscardLaterRelease(t *testing.T) {
	var hold atomic.Bool
	captured, resume := make(chan Snapshot, 1), make(chan struct{})
	r := &testRemote{sync: func(ctx context.Context, s Snapshot) (SyncReply, error) {
		if hold.CompareAndSwap(true, false) {
			captured <- s
			select {
			case <-resume:
			case <-ctx.Done():
				return SyncReply{}, ctx.Err()
			}
		}
		return SyncReply{Run: s.Run, Sequence: s.Sequence}, nil
	}}
	m := testManager(t, r)
	a := acquire(t, m, 1, "8.8.8.8")
	b := acquire(t, m, 1, "1.1.1.1")
	m.ApplyRevocations([]Revocation{{UserID: a.source.key.user, IP: a.source.key.ip, Lease: a.source.lease}})
	a.Release()
	hold.Store(true)
	done := make(chan error, 1)
	go func() { done <- m.Sync(t.Context()) }()
	first := <-captured
	if len(first.Retired) != 1 || first.Retired[0].Lease != a.source.lease {
		t.Fatal("关闭报告缺少已释放的来源")
	}
	m.ApplyRevocations([]Revocation{{UserID: b.source.key.user, IP: b.source.key.ip, Lease: b.source.lease}})
	b.Release()
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	remaining := m.Snapshot().Retired
	if len(remaining) != 1 || remaining[0].Lease != b.source.lease {
		t.Fatal("旧确认丢掉了稍后关闭的来源")
	}
}

func TestActiveLeaseHotPathAvoidsManagerMutex(t *testing.T) {
	m := testManager(t, &testRemote{})
	first := acquire(t, m, 1, "8.8.8.8")

	// 在持有管理器互斥锁期间，已生效租约的复用、有效性校验、多路复用子连接更新和非末次释放均不应阻塞。
	m.mu.Lock()
	done := make(chan error, 1)
	go func() {
		second, err := m.Acquire(t.Context(), 1, "8.8.8.8")
		if err != nil || second == nil {
			done <- fmt.Errorf("快路径复用失败: %v", err)
			return
		}
		if !second.Valid() || !second.NewConnection() {
			second.Release()
			done <- errors.New("快路径校验或子连接更新失败")
			return
		}
		second.Release()
		done <- nil
	}()
	select {
	case err := <-done:
		m.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		m.mu.Unlock()
		t.Fatal("已生效租约热路径仍抢占了管理器锁 m.mu")
	}
	if !first.Valid() {
		t.Fatal("首条连接许可应保持有效")
	}
}

func TestStopDeadlineCoversBlockedCloseAndPreservesReferences(t *testing.T) {
	m := testManager(t, &testRemote{})
	p := acquire(t, m, 1, "8.8.8.8")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	p.Bind(func() { close(entered); <-release; p.Release() })
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := m.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("退出未返回总期限错误: %v", err)
	}
	if time.Since(started) > 300*time.Millisecond {
		t.Fatal("退出期限未覆盖关闭回调")
	}
	<-entered
	if len(m.Snapshot().Sources) != 1 {
		t.Fatal("阻塞连接被虚报为已经关闭")
	}
	if err := m.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("重复退出未保留期限")
	}
	once.Do(func() { close(release) })
	final, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := m.Stop(final); err != nil {
		t.Fatal(err)
	}
	if len(m.Snapshot().Sources) != 0 {
		t.Fatal("真实关闭引用未释放")
	}
}
