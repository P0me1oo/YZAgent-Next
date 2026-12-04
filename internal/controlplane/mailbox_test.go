package controlplane

import (
	"encoding/json"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"testing"
)

func TestMailboxKeepsLatestCompleteSnapshot(t *testing.T) {
	m := NewNodeMailbox()
	event := func(seq uint64, users []model.UserSpec) Event {
		return Event{
			Type: EventSyncSnapshot, Version: panel.StateVersion{Epoch: "first", Sequence: seq},
			Config: &model.NodeSpec{Protocol: "vless", ServerPort: int(seq)}, Users: users,
		}
	}
	m.Apply(event(1, []model.UserSpec{{ID: 1}}))
	m.Apply(event(2, []model.UserSpec{{ID: 2}}))
	if m.DrainIfReady() != nil {
		t.Fatal("初始化完成前不能取走快照")
	}
	m.MarkReady()
	m.Apply(event(1, []model.UserSpec{{ID: 1}}))
	state := m.DrainIfReady()
	if state == nil || state.Config.ServerPort != 2 || len(state.Users) != 1 || state.Users[0].ID != 2 {
		t.Fatal("没有保留同版本的完整配置和用户", state)
	}
	if m.DrainIfReady() != nil {
		t.Fatal("快照重复消费")
	}
	m.Apply(event(3, []model.UserSpec{}))
	state = m.DrainIfReady()
	if state == nil || state.Users == nil || len(state.Users) != 0 {
		t.Fatal("空名单不能丢失", state)
	}
	m.Apply(Event{Type: EventSyncSnapshot, Version: panel.StateVersion{Epoch: "second", Sequence: 1}, Config: &model.NodeSpec{Protocol: "socks"}, Users: []model.UserSpec{}})
	m.Apply(event(99, []model.UserSpec{{ID: 1}}))
	if state = m.DrainIfReady(); state == nil || state.Version.Epoch != "second" {
		t.Fatal("旧基线重新覆盖了新基线", state)
	}
}

func TestMailboxRejectsIncompleteSnapshotWithoutAdvancingVersion(t *testing.T) {
	m := NewNodeMailbox()
	m.MarkReady()
	m.Apply(Event{Type: EventSyncSnapshot, Version: panel.StateVersion{Epoch: "first", Sequence: 9}, Config: &model.NodeSpec{Protocol: "vless"}})
	if m.DrainIfReady() != nil {
		t.Fatal("接受不完整快照")
	}
	m.Apply(Event{Type: EventSyncSnapshot, Version: panel.StateVersion{Epoch: "first", Sequence: 1}, Config: &model.NodeSpec{Protocol: "vless"}, Users: []model.UserSpec{}})
	if m.DrainIfReady() == nil {
		t.Fatal("无效消息改变了版本保护")
	}
}

func TestMailboxResyncPreservesSnapshotOrderAndClearsOnNewerSnapshot(t *testing.T) {
	m := NewNodeMailbox()
	m.MarkReady()

	m.Apply(Event{
		Type:    EventSyncSnapshot,
		Version: panel.StateVersion{Epoch: "e1", Sequence: 1},
		Config:  &model.NodeSpec{Protocol: "vless", ServerPort: 10001},
		Users:   []model.UserSpec{{ID: 1}},
	})
	m.Apply(Event{Type: EventSyncSnapshotResync})
	first := m.DrainIfReady()
	if first == nil || first.Type != EventSyncSnapshot || first.Config.ServerPort != 10001 {
		t.Fatalf("expected pending snapshot before trailing resync, got %+v", first)
	}
	second := m.DrainIfReady()
	if second == nil || second.Type != EventSyncSnapshotResync {
		t.Fatalf("expected trailing resync event, got %+v", second)
	}
	if m.DrainIfReady() != nil {
		t.Fatal("unexpected extra event after draining resync")
	}

	// A newer complete snapshot supersedes an earlier expired transfer.
	m.Apply(Event{Type: EventSyncSnapshotResync})
	m.Apply(Event{
		Type:    EventSyncSnapshot,
		Version: panel.StateVersion{Epoch: "e1", Sequence: 2},
		Config:  &model.NodeSpec{Protocol: "vless", ServerPort: 10002},
		Users:   []model.UserSpec{{ID: 2}},
	})
	latest := m.DrainIfReady()
	if latest == nil || latest.Type != EventSyncSnapshot || latest.Config.ServerPort != 10002 {
		t.Fatalf("expected newer snapshot, got %+v", latest)
	}
	if m.DrainIfReady() != nil {
		t.Fatal("newer snapshot should clear stale resync flag")
	}
}

func TestMailboxPreservesConfigurationAndOwnsPendingLists(t *testing.T) {
	for _, empty := range []bool{false, true} {
		name := "nil"
		cfg := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
		if empty {
			name = "empty"
			cfg.Routes = []model.RouteRule{}
			cfg.CustomOutbounds = []model.OutboundConfig{}
			cfg.CustomRouteRules = []model.CustomRouteRule{}
		}
		t.Run(name, func(t *testing.T) {
			before, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			users := []model.UserSpec{{ID: 1}}
			m := NewNodeMailbox()
			m.MarkReady()
			m.Apply(Event{Type: EventSyncSnapshot, Config: cfg, Users: users})
			cfg.ServerPort = 20000
			users[0].ID = 2
			state := m.DrainIfReady()
			after, err := json.Marshal(state.Config)
			if err != nil || string(before) != string(after) || state.Users[0].ID != 1 {
				t.Fatal("快照被调用方修改或序列化结果改变")
			}
		})
	}
}
