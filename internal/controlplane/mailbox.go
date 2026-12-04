package controlplane

import (
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"sync"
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
	m.pending = &Event{Type: EventSyncSnapshot, Version: event.Version, Config: cloneNodeSpec(event.Config), Users: cloneUsers(event.Users)}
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

func cloneNodeSpec(spec *model.NodeSpec) *model.NodeSpec {
	if spec == nil {
		return nil
	}
	clone := *spec
	if spec.NetworkSettings != nil {
		clone.NetworkSettings = make(map[string]interface{}, len(spec.NetworkSettings))
		for k, v := range spec.NetworkSettings {
			clone.NetworkSettings[k] = v
		}
	}
	if spec.TLSSettings != nil {
		clone.TLSSettings = make(map[string]interface{}, len(spec.TLSSettings))
		for k, v := range spec.TLSSettings {
			clone.TLSSettings[k] = v
		}
	}
	// 保留空列表；改成 nil 会使同一配置与 HTTP 快照的摘要不同，触发误重载。
	if spec.Routes != nil {
		clone.Routes = append([]model.RouteRule{}, spec.Routes...)
	}
	if spec.CustomOutbounds != nil {
		clone.CustomOutbounds = append([]model.OutboundConfig{}, spec.CustomOutbounds...)
	}
	if spec.CustomRoutes != nil {
		clone.CustomRoutes = make([]map[string]any, len(spec.CustomRoutes))
		for i, route := range spec.CustomRoutes {
			if route == nil {
				continue
			}
			copied := make(map[string]any, len(route))
			for k, v := range route {
				copied[k] = v
			}
			clone.CustomRoutes[i] = copied
		}
	}
	if spec.CustomRouteRules != nil {
		clone.CustomRouteRules = append([]model.CustomRouteRule{}, spec.CustomRouteRules...)
	}
	if spec.CertConfig != nil {
		certCopy := *spec.CertConfig
		if spec.CertConfig.DNSEnv != nil {
			certCopy.DNSEnv = make(map[string]string, len(spec.CertConfig.DNSEnv))
			for k, v := range spec.CertConfig.DNSEnv {
				certCopy.DNSEnv[k] = v
			}
		}
		clone.CertConfig = &certCopy
	}
	if spec.Multiplex != nil {
		muxCopy := *spec.Multiplex
		if spec.Multiplex.Brutal != nil {
			brutalCopy := *spec.Multiplex.Brutal
			muxCopy.Brutal = &brutalCopy
		}
		clone.Multiplex = &muxCopy
	}
	return &clone
}

func cloneUsers(users []model.UserSpec) []model.UserSpec {
	if users == nil {
		return nil
	}
	cloned := make([]model.UserSpec, len(users))
	copy(cloned, users)
	for i := range cloned {
		cloned[i].RelayRoutes = model.CloneRelayRoutes(users[i].RelayRoutes)
	}
	return cloned
}
