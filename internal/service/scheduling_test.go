package service

import (
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/scheduling"
	"testing"
)

func TestProbeTargetsDoNotReloadKernelAndCopyPanelInput(t *testing.T) {
	wire := &model.NodeSpec{Protocol: "vless", SchedulingTargets: []scheduling.Target{{NodeID: 1, Address: "127.0.0.1", Port: 443, Token: "test"}}}
	spec := func() *model.NodeSpec {
		c := (wire).Clone()
		if c != nil {
			c.PanelManaged = true
		}
		return c
	}()
	baseline := computeConfigHash(spec)
	spec.SchedulingTargets[0].Port = 8443
	if wire.SchedulingTargets[0].Port != 443 {
		t.Fatal("panel conversion shares mutable targets")
	}
	if computeConfigHash(spec) != baseline {
		t.Fatal("probe targets must not change kernel configuration hash")
	}
}
