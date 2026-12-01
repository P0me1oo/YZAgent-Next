package service

import (
	"errors"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// A full snapshot can coalesce a health-policy update and an authorization change.
// Neither HTTP reconciliation nor replaying the WebSocket snapshot may lose it.
func TestSnapshotPolicyUpdateAppliesUsers(t *testing.T) {
	oldUser := model.UserSpec{ID: 1, UUID: "00000000-0000-4000-8000-000000000001"}
	for _, test := range []struct {
		name  string
		users []model.UserSpec
	}{
		{"new user", []model.UserSpec{oldUser, {ID: 2, UUID: "00000000-0000-4000-8000-000000000002"}}},
		{"credential rotation", []model.UserSpec{{ID: 1, UUID: "00000000-0000-4000-8000-000000000003"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			k := &fakeKernel{}
			s := newTestService(k)
			s.prepareUserState([]model.UserSpec{oldUser})
			old := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
			if !s.applyConfigUpdate(t.Context(), old, computeConfigHash(old)) {
				t.Fatal(s.runtimeError)
			}
			t.Cleanup(s.cert.Stop)
			version := panel.StateVersion{Epoch: "audit-control", Sequence: 1}
			s.controlVersion.Accept(version)
			next := *old
			next.HealthCheck = &healthcheck.Config{Enabled: true, URL: "https://example.com/", Interval: 60, Generation: "health-2"}
			version.Sequence++
			deliver := func() {
				s.applyPullResult(t.Context(), pullResult{
					config: &next, configHash: computeConfigHash(&next), users: test.users,
					userHash: computeUserHash(test.users), controlVersion: version, generation: s.controlGeneration,
				})
			}
			deliver()
			deliver()
			s.handleWSEvent(t.Context(), controlplane.Event{Type: controlplane.EventSyncSnapshot, Config: &next, Users: test.users, Version: version})
			if computeUserHash(s.appliedState.Users) != computeUserHash(test.users) {
				t.Fatal("core users differ from the desired snapshot after HTTP and WS replay")
			}
			if k.updateCalls != 1 || k.reloadCalls != 0 || k.startCalls != 1 {
				t.Fatalf("repeated snapshot reapplied runtime: updates=%d reloads=%d starts=%d",
					k.updateCalls, k.reloadCalls, k.startCalls)
			}
		})
	}
}

func TestSnapshotPolicyUserFailureStopsOldRuntime(t *testing.T) {
	k := &fakeKernel{}
	s := newTestService(k)
	t.Cleanup(s.cert.Stop)
	s.prepareUserState([]model.UserSpec{{ID: 1, UUID: "before"}})
	node := &model.NodeSpec{Protocol: "vless", ServerPort: 10001}
	if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) {
		t.Fatal(s.runtimeError)
	}
	next := *node
	next.HealthCheck = &healthcheck.Config{Enabled: true, Generation: "changed"}
	users := []model.UserSpec{{ID: 1, UUID: "after"}}
	k.updateErr = errors.New("fixture update failure")
	s.applyPullResult(t.Context(), pullResult{
		config: &next, configHash: computeConfigHash(&next), users: users,
		userHash: computeUserHash(users), generation: s.controlGeneration,
	})
	if k.IsRunning() || s.runtimeError == nil || len(s.appliedState.Users) != 0 {
		t.Fatal("failed credential update left old authentication running")
	}
	k.updateErr = nil
	users[0].UUID = "corrected"
	if !s.applyUserUpdate(t.Context(), users, computeUserHash(users)) || !k.IsRunning() {
		t.Fatal("corrected identity did not recover runtime", s.runtimeError)
	}
}
