package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/gofrs/uuid/v5"
)

func TestMachineMailboxRemovesLastUserFromKernel(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	s.runtime.lastConfig = &model.NodeSpec{Protocol: "vless"}
	s.runtime.lastConfigHash = computeConfigHash(s.runtime.lastConfig)
	users := []model.UserSpec{{ID: 1}}
	s.updateUserState(users)
	s.sync.mailbox = controlplane.NewNodeMailbox()
	s.sync.mailbox.MarkReady()
	k.onUpdateUsers = func(got []model.UserSpec) {
		if got == nil || len(got) != 0 {
			t.Fatal("内核未收到明确的空用户集")
		}
	}
	for range 2 {
		s.sync.mailbox.Apply(controlplane.Event{
			Type: controlplane.EventSyncSnapshot, Config: s.runtime.lastConfig, Users: []model.UserSpec{},
		})
		s.drainMachineMailbox(context.Background())
	}
	if len(s.runtime.lastUsers) != 0 || k.updateCalls != 1 {
		t.Fatalf("删除最后一个用户未生效或重复应用: users=%d, updates=%d", len(s.runtime.lastUsers), k.updateCalls)
	}
}

// 完整快照在应用失败后仍可重新获取；重复失败配置不会被自动重新启动。
func TestUserApplyFailureRetriesRESTSnapshot(t *testing.T) {
	for _, mode := range []string{"update", "initial_start", "snapshot_add", "snapshot_uuid", "snapshot_remove"} {
		t.Run(mode, func(t *testing.T) {
			newUUID := func() string {
				id, err := uuid.NewV4()
				if err != nil {
					t.Fatal(err)
				}
				return id.String()
			}
			oldUsers := []model.UserSpec{{ID: 1, UUID: newUUID()}}
			newUsers := []model.UserSpec{{ID: 2, UUID: newUUID()}}
			if mode == "snapshot_uuid" {
				newUsers[0].ID = 1
			} else if mode == "snapshot_add" {
				newUsers = append(oldUsers[:1:1], newUsers...)
			} else if mode == "snapshot_remove" {
				newUsers = []model.UserSpec{}
			}
			correctedUsers := append([]model.UserSpec(nil), newUsers...)
			correctedUsers = append(correctedUsers, model.UserSpec{ID: 99, UUID: newUUID()})
			var version atomic.Int32
			version.Store(1)
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v2/server/realtime/sync", func(w http.ResponseWriter, r *http.Request) {
				v := version.Load()
				users := oldUsers
				if v == 2 {
					users = newUsers
				} else if v >= 3 {
					users = correctedUsers
				}
				rows := make([]map[string]any, 0, len(users))
				for _, u := range users {
					rows = append(rows, map[string]any{"id": u.ID, "uuid": u.UUID})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"control": map[string]any{"epoch": "test", "sequence": v, "node_id": 1, "config": map[string]any{"protocol": "vless", "server_port": 10001}, "users": rows}}})
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			cp := controlplane.NewMachinePanelControlPlane(panel.NewClient(config.PanelConfig{URL: server.URL, MachineID: 3, NodeID: 1}), nil)
			ctx := context.Background()
			baseline, err := cp.Poll(ctx)
			if err != nil {
				t.Fatal(err)
			}
			k := &fakeKernel{running: mode != "initial_start"}
			s := newTestService(k)
			s.cp = cp
			s.runtime.lastConfig = baseline.Config
			s.runtime.lastConfigHash = computeConfigHash(baseline.Config)
			s.updateUserState(baseline.Users)
			version.Store(2)
			next, err := cp.Poll(ctx)
			if err != nil || next.Config == nil || next.Users == nil {
				t.Fatalf("仅用户变化的请求失败: %v", err)
			}
			failure := errors.New("测试应用失败")
			k.startErr, k.updateErr = failure, failure
			switch mode {
			case "snapshot_add", "snapshot_uuid", "snapshot_remove":
				s.handleWSEvent(ctx, controlplane.Event{Type: controlplane.EventSyncSnapshot, Config: baseline.Config, Users: next.Users})
			default:
				s.applyPullResult(ctx, pullResult{generation: s.sync.controlGeneration, users: next.Users, userHash: computeUserHash(next.Users)})
			}
			if s.runtime.lastUserHash != computeUserHash(newUsers) {
				t.Fatalf("失败后未保留待修正用户状态: got=%q", s.runtime.lastUserHash)
			}
			calls := k.startCalls + k.updateCalls
			k.startErr, k.updateErr = nil, nil
			retry, err := cp.Poll(ctx)
			if err != nil {
				t.Fatalf("读取失败快照后的 REST 对账失败: %v", err)
			}
			if retry.Users != nil {
				s.applyPullResult(ctx, pullResult{generation: s.sync.controlGeneration, users: retry.Users, userHash: computeUserHash(retry.Users)})
			}
			if got := k.startCalls + k.updateCalls; got != calls {
				t.Fatalf("相同失败快照被后台再次应用: before=%d after=%d", calls, got)
			}

			version.Store(3)
			corrected, err := cp.Poll(ctx)
			if err != nil || corrected.Users == nil {
				t.Fatalf("修正后的用户快照未重新获取: err=%v", err)
			}
			s.applyPullResult(ctx, pullResult{generation: s.sync.controlGeneration, users: corrected.Users, userHash: computeUserHash(corrected.Users)})
			if s.runtime.lastUserHash != computeUserHash(correctedUsers) || !k.running {
				t.Fatalf("修正后的用户快照未恢复运行: hash=%q running=%v", s.runtime.lastUserHash, k.running)
			}
			unchanged, err := cp.Poll(ctx)
			if err != nil || computeUserHash(unchanged.Users) != computeUserHash(correctedUsers) {
				t.Fatalf("后续完整快照应保持已确认用户: err=%v", err)
			}
		})
	}
}
