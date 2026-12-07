package machine

import (
	"context"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

func (o *Orchestrator) publishRuntimeState(ctx context.Context) {
	if !o.client.RealtimeEnabled() || !o.client.StateDue() || !o.stateActive.CompareAndSwap(false, true) {
		return
	}
	o.runJob(func() {
		defer o.stateActive.Store(false)
		reportCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := o.client.PublishState(reportCtx, panel.StatePayload{}); err != nil && ctx.Err() == nil {
			o.logger().Warn("machine realtime state report failed", "error", err)
		}
	})
}
