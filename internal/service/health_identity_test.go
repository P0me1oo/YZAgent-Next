package service

import (
	"slices"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/healthcheck"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
)

func TestIndependentProbeKeepsEmptyNodeRunningAndStopsWhenDisabled(t *testing.T) {
	core := &fakeKernel{}
	s := newTestService(core)
	t.Cleanup(s.cert.Stop)
	node := &model.NodeSpec{
		Protocol: "vless", ServerPort: 10001,
		HealthCheck: &healthcheck.Config{
			Enabled: true, Identity: &probeauth.Identity{UUID: randomRelayTestID()},
		},
	}
	if !s.applyConfigUpdate(t.Context(), node, computeConfigHash(node)) || !core.IsRunning() {
		t.Fatal("empty node did not start for independent diagnostics", s.runtimeError)
	}
	if len(s.lastUsers) != 0 || len(s.appliedState.Users) != 0 {
		t.Fatal("system identity leaked into customer state")
	}
	disabled := *node
	disabled.HealthCheck = &healthcheck.Config{}
	if !s.applyConfigUpdate(t.Context(), &disabled, computeConfigHash(&disabled)) || core.IsRunning() {
		t.Fatal("empty node kept listening after diagnostics were disabled", s.runtimeError)
	}
}

func TestBrokenForwardingSourcePreservesLocalProbeSources(t *testing.T) {
	sources, err := healthProbeSources(t.Context(), "invalid forwarding name")
	if err != nil || !slices.Contains(sources, "127.0.0.1") || !slices.Contains(sources, "::1") {
		t.Fatal("broken forwarding DNS suppressed local diagnostics", err)
	}
}
