package devicegate

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Model a panel boundary that preserves source baselines and fixed deadlines;
// exercise the real scheduler and connection lifecycle with virtual time.
type syncRemote struct {
	mu       sync.Mutex
	sources  map[string]Source
	leases   map[string]Lease
	base     uint64
	requests []Snapshot
	loseBase bool
}

func (*syncRemote) DeviceHandoverSupported() bool { return true }
func (*syncRemote) BeginDeviceSession(_ context.Context, run string) (BeginReply, error) {
	return BeginReply{Run: run, LeaseCache: 1}, nil
}
func (r *syncRemote) AdmitDeviceSource(_ context.Context, req AdmissionRequest) (AdmissionReply, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.leases == nil {
		r.leases = map[string]Lease{}
	}
	lease := testLease(req.UserID, req.IP, time.Hour)
	lease.ConfirmedSequence = req.Snapshot.Sequence
	r.leases[lease.Lease] = lease
	r.base = req.Snapshot.Sequence
	return AdmissionReply{Status: "allowed", Lease: lease.Lease, ConfirmedAt: lease.ConfirmedAt, ExpiresAt: lease.ExpiresAt, ServerTime: lease.ConfirmedAt, ConfirmedSequence: lease.ConfirmedSequence,
		Sync: &SyncReply{Run: req.Run, Sequence: req.Snapshot.Sequence, Base: r.base}}, nil
}
func (r *syncRemote) SyncDeviceSession(_ context.Context, s Snapshot) (SyncReply, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, s)
	if r.loseBase && s.Mode != "full" {
		r.loseBase = false
		return SyncReply{}, ErrSnapshotRequired
	}
	if s.Mode == "full" {
		r.sources = map[string]Source{}
		for _, v := range s.Sources {
			r.sources[v.Lease] = v
		}
		r.base = s.Sequence
	}
	if s.Mode == "delta" {
		for _, v := range s.Sources {
			r.sources[v.Lease] = v
		}
		for _, v := range s.Removed {
			delete(r.sources, v)
		}
		r.base = s.Sequence
	}
	for _, v := range s.Retired {
		delete(r.leases, v.Lease)
	}
	now := time.Now().UnixMilli()
	reply := SyncReply{Policy: PermissionVersion{Config: 1, Users: 1}, Run: s.Run, Sequence: s.Sequence, Base: r.base, LeaseCache: 1, ServerTime: now, Partial: s.Mode == "check" || s.Mode == "observe" || s.Mode == "delta"}
	for key, v := range r.leases {
		_, active := r.sources[key]
		if s.Mode == "renew" && active {
			v.ConfirmedAt = now
			v.ExpiresAt = now + time.Hour.Milliseconds()
			v.ConfirmedSequence = s.Sequence
			r.leases[key] = v
		}
		if !reply.Partial || !active {
			reply.Leases = append(reply.Leases, v)
		}
		if !active {
			reply.Idle = append(reply.Idle, Revocation{UserID: v.UserID, IP: v.IP, Lease: v.Lease})
		}
	}
	return reply, nil
}

func TestStableSourceUsesRenewalAndImmediateIdleReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &syncRemote{}
		m := New(r, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := m.Start(ctx); err != nil {
			t.Fatal(err)
		}
		p, err := m.Acquire(ctx, 1, "8.8.8.8")
		if err != nil {
			t.Fatal(err)
		}
		p.Bind(p.Release)
		time.Sleep(time.Second)
		synctest.Wait()
		deadline := permitDeadline(p)
		p2, err := m.Acquire(ctx, 1, "8.8.8.8")
		if err != nil {
			t.Fatal(err)
		}
		p2.Release()
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		r.mu.Lock()
		full, checks := 0, 0
		for _, s := range r.requests {
			if s.Mode == "full" {
				full++
			}
			if s.Mode == "check" {
				checks++
				if len(s.Sources) != 0 {
					t.Error("check sent full source list")
				}
			}
		}
		r.mu.Unlock()
		t.Logf("stable four-minute window: full=%d permission_checks=%d", full, checks)
		if full != 1 || checks == 0 || !p.Valid() || !permitDeadline(p).Equal(deadline) {
			t.Fatalf("stable source resynced or moved deadline: full=%d checks=%d", full, checks)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !p.Valid() || !permitDeadline(p).After(deadline) {
			t.Fatal("scheduled renewal did not extend live permit")
		}
		p.Release()
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		r.mu.Lock()
		held := len(r.leases)
		r.mu.Unlock()
		if held != 0 {
			t.Fatal("last connection exit waited for periodic renewal")
		}
		if err := m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
	})
}

func TestEmptyNodeDoesNotSendEverySecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &syncRemote{}
		m := New(r, nil)
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(9 * time.Minute)
		synctest.Wait()
		r.mu.Lock()
		calls := len(r.requests)
		r.mu.Unlock()
		if calls != 1 {
			t.Fatalf("empty node sent %d requests", calls)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		r.mu.Lock()
		calls = len(r.requests)
		r.mu.Unlock()
		if calls != 2 {
			t.Fatal("periodic complete reconciliation missing")
		}
		if err := m.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCompactSchedulerRebuildsFullSnapshotWhenBaselineIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &syncRemote{}
		m := New(r, nil)
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		p, err := m.Acquire(t.Context(), 1, "8.8.8.8")
		if err != nil {
			t.Fatal(err)
		}
		p.Bind(p.Release)
		time.Sleep(time.Second)
		synctest.Wait()
		r.mu.Lock()
		r.loseBase = true
		start := len(r.requests)
		r.mu.Unlock()
		m.CheckPermissions()
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		r.mu.Lock()
		requests := append([]Snapshot{}, r.requests[start:]...)
		r.mu.Unlock()
		if len(requests) != 2 || requests[0].Mode != "check" || len(requests[0].Sources) != 0 || requests[1].Mode != "full" || len(requests[1].Sources) != 1 || requests[0].Sequence != requests[1].Sequence || !p.Valid() {
			t.Fatal("compact baseline recovery failed", requests)
		}
		if err := m.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPartialReplyAndBaselineRecovery(t *testing.T) {
	r := &leaseRemote{leases: []Lease{testLease(1, "8.8.8.8", time.Hour)}}
	m := cachedManager(t, r)
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p := acquire(t, m, 1, "8.8.8.8")
	before := permitDeadline(p)
	s := m.Snapshot()
	if err := m.acceptLeases(SyncReply{Run: s.Run, Sequence: s.Sequence, Partial: true, LeaseCache: 1, ServerTime: time.Now().UnixMilli()}, s.Sequence, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !p.Valid() || !permitDeadline(p).Equal(before) {
		t.Fatal("partial reply omission revoked or renewed unchanged connection")
	}
	m.mu.Lock()
	m.baseline = s
	m.mu.Unlock()
	calls := []Snapshot{}
	r.sync = func(_ context.Context, s Snapshot) (SyncReply, error) {
		calls = append(calls, s)
		if len(calls) == 1 {
			return SyncReply{}, ErrSnapshotRequired
		}
		return SyncReply{Run: s.Run, Sequence: s.Sequence, Base: s.Sequence, LeaseCache: 1, ServerTime: time.Now().UnixMilli(), Leases: r.leases}, nil
	}
	if err := m.sendSnapshot(t.Context(), m.Snapshot(), "renew"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Mode != "renew" || calls[1].Mode != "full" || calls[0].Sequence != calls[1].Sequence || len(calls[1].Sources) != 1 || !p.Valid() {
		t.Fatal("baseline recovery changed request identity or dropped source")
	}
}

func TestFailedSyncDoesNotDelayExpiration(t *testing.T) {
	r := &leaseRemote{leases: []Lease{testLease(1, "8.8.8.8", time.Hour)}}
	m := cachedManager(t, r)
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	p := acquire(t, m, 1, "8.8.8.8")
	before := permitDeadline(p)
	r.sync = func(context.Context, Snapshot) (SyncReply, error) { return SyncReply{}, errors.New("offline") }
	if err := m.syncDue(t.Context(), time.Now()); err == nil {
		t.Fatal("expected failure")
	}
	if !permitDeadline(p).Equal(before) {
		t.Fatal("failed sync extended local permit")
	}
}

func TestDeviceDeltaIgnoresConnectionAgeAndAdditionalConnections(t *testing.T) {
	before := Snapshot{Run: "run", Sequence: 4, Sources: []Source{{UserID: 1, IP: "8.8.8.8", Lease: "lease", ConnectSequence: 2, AgeMS: 10}}}
	after := before
	after.Sequence = 6
	after.Sources = append([]Source{}, before.Sources...)
	after.Sources[0].ConnectSequence = 5
	after.Sources[0].AgeMS = 100
	delta := deviceDelta(after, before)
	if len(delta.Sources) != 0 || len(delta.Removed) != 0 {
		t.Fatal("unchanged source identity created a delta")
	}
}

func TestAdmissionInvalidationSurvivesLateSyncAcknowledgement(t *testing.T) {
	r := &leaseRemote{}
	m := cachedManager(t, r)
	r.sync = func(_ context.Context, s Snapshot) (SyncReply, error) {
		// Admission starts and completes while the periodic request is in flight.
		m.mu.Lock()
		m.invalidateBaselineLocked()
		m.invalidateBaselineLocked()
		m.mu.Unlock()
		return SyncReply{Run: s.Run, Sequence: s.Sequence, Base: s.Sequence, LeaseCache: 1, ServerTime: time.Now().UnixMilli()}, nil
	}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.baseline.Run != "" || m.syncedChange == m.change {
		t.Fatal("late sync acknowledgement restored obsolete admission baseline")
	}
}

func TestPermissionChangeWakesCheckWithoutRenewing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &syncRemote{}
		m := New(r, nil)
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		p, err := m.Acquire(t.Context(), 1, "8.8.8.8")
		if err != nil {
			t.Fatal(err)
		}
		p.Bind(p.Release)
		time.Sleep(time.Second)
		synctest.Wait()
		before := permitDeadline(p)
		m.CheckPermissions()
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		r.mu.Lock()
		last := r.requests[len(r.requests)-1]
		r.mu.Unlock()
		if last.Mode != "check" || !p.Valid() || !permitDeadline(p).Equal(before) {
			t.Fatal("permission change did not independently wake a compact check")
		}
		if err := m.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func permitDeadline(p *Permit) time.Time {
	p.manager.mu.Lock()
	defer p.manager.mu.Unlock()
	return p.source.deadline
}

func TestMachinePermissionConfirmationDefersOnlyMatchedCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remote := &syncRemote{}
		m := New(remote, nil)
		if err := m.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		permit, err := m.Acquire(t.Context(), 1, "8.8.8.8")
		if err != nil {
			t.Fatal(err)
		}
		permit.Bind(permit.Release)
		time.Sleep(11 * time.Second)
		synctest.Wait()
		started := time.Now()
		probe, ok := m.PermissionProbe(started)
		if !ok {
			t.Fatal("missing batch probe")
		}
		deadline := permitDeadline(permit)
		m.ConfirmPermissionProbe(probe, probe, started)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		remote.mu.Lock()
		for _, req := range remote.requests {
			if req.Mode == "check" {
				t.Error("matched heartbeat still issued an individual check")
			}
		}
		remote.mu.Unlock()
		if !permitDeadline(permit).Equal(deadline) {
			t.Fatal("heartbeat extended a lease")
		}
		changed := probe
		changed.Version.Users++
		m.ConfirmPermissionProbe(probe, changed, started)
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		remote.mu.Lock()
		last := remote.requests[len(remote.requests)-1]
		remote.mu.Unlock()
		if last.Mode != "check" || last.Policy != probe.Version {
			t.Fatal("missed change was not fetched from last applied version", last)
		}
		m.CheckPermissions()
		m.ConfirmPermissionProbe(probe, probe, started)
		m.mu.Lock()
		pending := m.nextCheck.IsZero()
		m.mu.Unlock()
		if !pending {
			t.Fatal("late heartbeat hid a newer policy notification")
		}
		if err = m.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}
