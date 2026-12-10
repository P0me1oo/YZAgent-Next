package devicegate

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

const deviceFullInterval = 10 * time.Minute
const deviceCheckInterval = 15 * time.Second

func (m *Manager) changedLocked() {
	m.change++
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) invalidateBaselineLocked() {
	m.generation++
	m.baseline = Snapshot{}
	m.changedLocked()
}

// User/config pushes request an independent permissions check. HTTP-only nodes
// also check every 15 seconds, without extending or rewriting their leases.
func (m *Manager) CheckPermissions() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.policyWake++
	m.nextCheck = time.Time{}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	m.mu.Unlock()
}

// A machine heartbeat can confirm an unchanged policy for several active nodes.
// Only a normal sync may install changes or extend a device lease.
type PermissionProbe struct {
	Run     string            `json:"run"`
	Version PermissionVersion `json:"permission_version"`
	wake    uint64
}

func (m *Manager) PermissionProbe(now time.Time) (PermissionProbe, bool) {
	if m == nil || !m.mu.TryLock() {
		return PermissionProbe{}, false
	}
	defer m.mu.Unlock()
	if !m.ready || m.closing || len(m.sources) == 0 || m.policy.Config == 0 || now.Add(5*time.Second).Before(m.nextCheck) {
		return PermissionProbe{}, false
	}
	return PermissionProbe{Run: m.run, Version: m.policy, wake: m.policyWake}, true
}

func (m *Manager) ConfirmPermissionProbe(sent, current PermissionProbe, started time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ready || m.closing || m.run != sent.Run || m.policy != sent.Version || m.policyWake != sent.wake {
		return
	}
	if current.Run != sent.Run || current.Version != m.policy {
		m.nextCheck = time.Time{}
		select {
		case m.wake <- struct{}{}:
		default:
		}
		return
	}
	if !m.nextCheck.IsZero() && m.nextCheck.Before(started.Add(deviceCheckInterval)) {
		m.nextCheck = started.Add(deviceCheckInterval)
	}
}

func (m *Manager) syncDue(ctx context.Context, now time.Time) error {
	if err := m.lockSync(ctx); err != nil {
		return err
	}
	defer m.unlockSync()
	m.mu.Lock()
	if !m.ready || m.closing || now.Before(m.retryAfter) {
		m.mu.Unlock()
		return nil
	}
	mode := ""
	switch {
	case m.baseline.Run != m.run || !now.Before(m.nextFull):
		mode = "full"
	case len(m.sources) > 0 && !now.Before(m.nextRenew):
		if m.change != m.syncedChange {
			mode = "full"
		} else {
			mode = "renew"
		}
	case m.change != m.syncedChange:
		mode = "delta"
	case len(m.sources) > 0 && !m.nextObserve.IsZero() && !now.Before(m.nextObserve):
		mode = "observe"
	case len(m.sources) > 0 && !now.Before(m.nextCheck):
		mode = "check"
	}
	if mode == "" {
		m.mu.Unlock()
		return nil
	}
	var snapshot Snapshot
	if mode == "renew" || mode == "check" || mode == "observe" {
		// A stable source set needs no enumeration, sorting or JSON allocation.
		seq := m.seq.Add(1)
		snapshot = Snapshot{Run: m.run, Sequence: seq, LeaseCache: 1, change: m.change, generation: m.generation}
	} else {
		snapshot = m.snapshotLocked()
	}
	m.mu.Unlock()
	err := m.sendSnapshot(ctx, snapshot, mode)
	if err != nil {
		m.mu.Lock()
		m.retryAfter = time.Now().Add(time.Second + time.Duration(rand.IntN(1000))*time.Millisecond)
		m.mu.Unlock()
	}
	return err
}

// Delta removals only change the observed source set. The existing explicit
// idle/retired handshake still controls when a holder can release its slot.
func deviceDelta(current, previous Snapshot) Snapshot {
	delta := current
	delta.Mode, delta.Base = "delta", previous.Sequence
	delta.Sources, delta.Removed = []Source{}, []string{}
	old := make(map[string]Source, len(previous.Sources))
	for _, source := range previous.Sources {
		old[source.Lease] = source
	}
	for _, source := range current.Sources {
		prior, found := old[source.Lease]
		if !found || prior.UserID != source.UserID || prior.IP != source.IP {
			delta.Sources = append(delta.Sources, source)
		}
		delete(old, source.Lease)
	}
	for _, source := range previous.Sources {
		if _, found := old[source.Lease]; found {
			delta.Removed = append(delta.Removed, source.Lease)
		}
	}
	return delta
}

func (m *Manager) sendSnapshot(ctx context.Context, snapshot Snapshot, mode string) error {
	m.mu.Lock()
	base := m.baseline
	generation := m.generation
	policy, wake := m.policy, m.policyWake
	if base.Run != snapshot.Run || snapshot.generation != m.generation {
		mode = "full"
		if snapshot.Sources == nil {
			snapshot = m.snapshotLocked()
		}
	}
	m.mu.Unlock()
	payload := snapshot
	payload.Mode = mode
	if mode == "check" {
		payload.Policy = policy
	}
	if mode == "delta" {
		payload = deviceDelta(snapshot, base)
	}
	if mode == "renew" || mode == "check" || mode == "observe" {
		payload.Base = base.Sequence
		payload.Pending, payload.Sources, payload.Retired = nil, nil, nil
	}
	started := time.Now()
	reply, err := m.remote.SyncDeviceSession(ctx, payload)
	if errors.Is(err, ErrSnapshotRequired) && mode != "full" {
		// Same request identity: a missing acknowledgement cannot create a new
		// admission or extend the deadline of an already committed renewal.
		if snapshot.Sources == nil {
			// Reconstruct exactly the set sampled by this request; newer local
			// changes retain their dirty marker and follow in another request.
			snapshot.Pending, snapshot.Sources, snapshot.Retired = base.Pending, base.Sources, []Revocation{}
		}
		mode, payload = "full", snapshot
		payload.Mode = mode
		reply, err = m.remote.SyncDeviceSession(ctx, payload)
	}
	if errors.Is(err, ErrSessionLost) {
		m.loseSession(snapshot.Run)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		m.applyRevocations(reply.Revoked, snapshot.Sequence, snapshot.Run)
		return err
	}
	if reply.Run != snapshot.Run || reply.Sequence != snapshot.Sequence || reply.LeaseCache != 1 {
		return fmt.Errorf("设备来源快照未被确认")
	}
	if (mode == "full" || mode == "renew") && reply.Partial {
		return fmt.Errorf("设备完整核对缺少许可名单")
	}
	if err := m.acceptLeases(reply, snapshot.Sequence, started); err != nil {
		return err
	}
	if mode != "check" && mode != "observe" {
		m.confirmSnapshot(snapshot, 0)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run != snapshot.Run {
		return ErrNotReady
	}
	now := time.Now()
	m.retryAfter = time.Time{}
	if mode == "full" || mode == "renew" || mode == "check" {
		m.policy = reply.Policy
		if wake == m.policyWake {
			if m.policy.Config > 0 {
				m.nextCheck = now.Add(deviceCheckInterval)
			} else {
				m.nextCheck = time.Time{}
			}
		}
	}
	if mode == "full" || mode == "renew" || mode == "observe" {
		m.nextObserve = now.Add(time.Minute)
		midnight := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 16, 0, 0, 0, time.UTC)
		if midnight.After(now) && midnight.Before(m.nextObserve) {
			m.nextObserve = midnight
		}
	}
	if mode == "full" {
		m.nextFull = now.Add(deviceFullInterval)
	}
	if mode == "full" || mode == "renew" {
		m.nextRenew = now.Add(5*time.Minute + time.Duration(rand.IntN(60001)-30000)*time.Millisecond)
	}
	if snapshot.generation != m.generation || generation != m.generation {
		return nil
	}
	if mode == "full" || mode == "delta" {
		if reply.Base != snapshot.Sequence {
			m.invalidateBaselineLocked()
			return nil
		}
		m.baseline = snapshot
	}
	if mode != "check" && mode != "observe" {
		m.syncedChange = snapshot.change
	}
	return nil
}
