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
