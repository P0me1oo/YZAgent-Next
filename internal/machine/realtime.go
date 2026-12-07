package machine

import (
	"context"
	"time"
)

const machineReportInterval = 3 * time.Second

func (o *Orchestrator) wakeMachineReport() {
	if o.stateActive.Load() {
		o.reportPending.Store(true)
	}
	if o.reportWake != nil {
		select {
		case o.reportWake <- struct{}{}:
		default:
		}
	}
}

func (o *Orchestrator) publishRuntimeState(ctx context.Context) {
	if o.client == nil || !o.client.MachineReportDue() || !o.stateActive.CompareAndSwap(false, true) {
		return
	}
	o.reportPending.Store(false)
	o.runJob(func() {
		defer func() {
			o.stateActive.Store(false)
			if o.reportPending.Swap(false) && o.reportWake != nil {
				select {
				case o.reportWake <- struct{}{}:
				default:
				}
			}
		}()
		reportCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := o.client.FlushMachineReport(reportCtx, o.agentVersion, o.bootID); err != nil && ctx.Err() == nil {
			o.logger().Warn("machine realtime report failed", "error", err)
		}
	})
}
