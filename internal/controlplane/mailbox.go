package controlplane

import (
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// NodeMailbox 保存尚未应用的最新完整快照；节点初始化期间也接收推送。
type NodeMailbox struct {
	mu       sync.Mutex
	ready    bool
	resync   bool
	pending  *Event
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
		m.resync = true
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
	if m.resync {
		m.resync = false
		return &Event{Type: EventSyncSnapshotResync}
	}
	return nil
}
