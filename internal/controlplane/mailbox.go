package controlplane

import (
	"cmp"
	"slices"
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// MergeUsersDelta applies upsert and remove onto an ID-sorted user baseline and returns a new sorted slice.
func MergeUsersDelta(base []model.UserSpec, upsert []model.UserSpec, remove []int) []model.UserSpec {
	removeSet := make(map[int]struct{}, len(remove))
	for _, id := range remove {
		if id > 0 {
			removeSet[id] = struct{}{}
		}
	}
	clonedUpsert := model.CloneUsers(upsert)
	upsertMap := make(map[int]model.UserSpec, len(clonedUpsert))
	for _, u := range clonedUpsert {
		if u.ID > 0 {
			delete(removeSet, u.ID)
			upsertMap[u.ID] = u
		}
	}
	clonedBase := model.CloneUsers(base)
	merged := make([]model.UserSpec, 0, len(clonedBase)+len(upsertMap))
	for _, u := range clonedBase {
		if _, removed := removeSet[u.ID]; removed {
			continue
		}
		if replacement, updated := upsertMap[u.ID]; updated {
			merged = append(merged, replacement)
			delete(upsertMap, u.ID)
			continue
		}
		merged = append(merged, u)
	}
	for _, u := range upsertMap {
		merged = append(merged, u)
	}
	slices.SortFunc(merged, func(a, b model.UserSpec) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return merged
}

// NodeMailbox 保存尚未应用的最新完整快照与有序用户增量事件；节点初始化期间也接收推送。
type NodeMailbox struct {
	mu       sync.Mutex
	ready    bool
	resync   bool
	pending  *Event
	deltas   []Event
	version  panel.VersionGate
	notifyCh chan struct{}
}

func NewNodeMailbox() *NodeMailbox { return &NodeMailbox{notifyCh: make(chan struct{}, 1)} }

func (m *NodeMailbox) MarkReady() {
	m.mu.Lock()
	m.ready = true
	m.mu.Unlock()
	m.notify()
}

// TakePending 在节点初始建立阶段直接取走共享长连接预先送达的最新完整快照，避免冷启动重复拉取 HTTP。
func (m *NodeMailbox) TakePending() *Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		return nil
	}
	event := m.pending
	m.pending = nil
	return event
}

func (m *NodeMailbox) Apply(event Event) {
	if event.Type == EventSyncSnapshotResync {
		m.mu.Lock()
		m.deltas = nil
		m.resync = true
		m.mu.Unlock()
		m.notify()
		return
	}
	if event.Type == EventSyncUsersDelta {
		m.mu.Lock()
		if !m.version.Accept(event.Version) {
			m.mu.Unlock()
			return
		}
		if m.pending != nil {
			if m.pending.Version.Epoch == event.Version.Epoch && m.pending.Version.Sequence == event.BaseSequence {
				m.pending.Users = MergeUsersDelta(m.pending.Users, event.Users, event.RemovedUsers)
				m.pending.Version = event.Version
			} else {
				m.pending = nil
				m.deltas = nil
				m.resync = true
			}
			m.mu.Unlock()
			m.notify()
			return
		}
		if !m.resync {
			m.deltas = append(m.deltas, Event{
				Type:         EventSyncUsersDelta,
				Version:      event.Version,
				BaseSequence: event.BaseSequence,
				Users:        model.CloneUsers(event.Users),
				RemovedUsers: append([]int(nil), event.RemovedUsers...),
			})
		}
		m.mu.Unlock()
		m.notify()
		return
	}
	if event.Type != EventSyncSnapshot || event.Config == nil || event.Users == nil {
		return
	}
	m.mu.Lock()
	if !m.version.Accept(event.Version) {
		m.mu.Unlock()
		return
	}
	m.pending = &Event{
		Type:    EventSyncSnapshot,
		Version: event.Version,
		Config:  event.Config.Clone(),
		Users:   model.CloneUsers(event.Users),
	}
	m.deltas = nil
	m.resync = false
	m.mu.Unlock()
	m.notify()
}

func (m *NodeMailbox) notify() {
	select {
	case m.notifyCh <- struct{}{}:
	default:
	}
}

func (m *NodeMailbox) NotifyCh() <-chan struct{} { return m.notifyCh }

// RequeueDelta prepends an incremental delta back into the mailbox while a full HTTP resync is in flight,
// allowing the resynced baseline to catch up seamlessly without dropping newer deltas.
func (m *NodeMailbox) RequeueDelta(event Event) {
	if event.Type != EventSyncUsersDelta {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending != nil || m.resync {
		return
	}
	cloned := Event{
		Type:         EventSyncUsersDelta,
		Version:      event.Version,
		BaseSequence: event.BaseSequence,
		Users:        model.CloneUsers(event.Users),
		RemovedUsers: append([]int(nil), event.RemovedUsers...),
	}
	m.deltas = append([]Event{cloned}, m.deltas...)
}

func (m *NodeMailbox) DrainIfReady() *Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ready {
		return nil
	}
	if m.pending != nil {
		event := m.pending
		m.pending = nil
		return event
	}
	if len(m.deltas) > 0 {
		event := m.deltas[0]
		m.deltas = m.deltas[1:]
		if len(m.deltas) == 0 {
			m.deltas = nil
		}
		return &event
	}
	if m.resync {
		m.resync = false
		return &Event{Type: EventSyncSnapshotResync}
	}
	return nil
}
