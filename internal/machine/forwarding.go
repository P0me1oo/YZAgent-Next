package machine

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/portforward"
)

// A single loop owns the manager and its children. Startup requires online authorization.
func (o *Orchestrator) forwardingLoop(ctx context.Context, m *portforward.Manager, startup <-chan struct{}) {
	defer func() {
		if err := m.Close(); err != nil {
			o.logger().Error("forwarding cleanup failed", "error", err)
		}
	}()
	// Stale desired files never authorize a new process. Clean owned residual
	// NAT before waiting for the first authenticated policy from the panel.
	policy := portforward.Policy{Version: 1}
	statuses := m.Apply(ctx, policy)
	if startup != nil {
		select {
		case <-startup:
		case <-ctx.Done():
			return
		}
	}
	var requests sync.WaitGroup
	defer requests.Wait()
	timer := time.NewTimer(0)
	defer timer.Stop()
	type reply struct {
		policy     portforward.Policy
		reported   []portforward.Status
		err        error
		generation uint64
	}
	replies := make(chan reply, 1)
	var requesting bool
	var resyncPending bool
	var saveFailed bool
	var reportedStatuses []portforward.Status
	var hasReported bool
	exited := m.Exited()
	stopTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	for {
		persist := false
		hadReplyErr := false
		retryDelay := 5 * time.Second
		select {
		case <-ctx.Done():
			return
		case <-o.forwardingWake:
			// Revoke the previous grant even if the quota was raised again before this wakeup.
			policy = portforward.Policy{Version: 1}
			persist = true
		case pushed := <-o.forwardingPushCh:
			if o.trafficBlocked.Load() {
				policy = portforward.Policy{Version: 1}
			} else {
				policy = pushed
			}
			persist = true
		case <-o.forwardingSyncWake:
			if !requesting {
				stopTimer()
				timer.Reset(0)
			} else {
				resyncPending = true
			}
			continue
		case <-exited:
			if len(policy.Rules) == 0 {
				continue
			}
			// Reconcile crashed child processes immediately and report updated status.
			persist = saveFailed
		case <-timer.C:
			generation := o.trafficGeneration.Load()
			report := slices.Clone(statuses)
			requesting = true
			requests.Go(func() {
				requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				desired, err := o.client.ExchangeForwarding(requestCtx, report)
				replies <- reply{policy: desired, reported: report, err: err, generation: generation}
			})
			continue
		case r := <-replies:
			requesting = false
			if r.err == nil {
				reportedStatuses = r.reported
				hasReported = true
			}
			switch {
			case r.generation != o.trafficGeneration.Load() || o.trafficBlocked.Load():
				policy = portforward.Policy{Version: 1}
				hadReplyErr = true
				retryDelay = time.Second
			case r.err == nil:
				policy = r.policy
				persist = true
			case errors.Is(r.err, panel.ErrForwardingUnauthorized):
				policy = portforward.Policy{Version: 1}
				persist = true
				hadReplyErr = true
			case errors.Is(r.err, panel.ErrForwardingUnsupported):
				hadReplyErr = true
				retryDelay = time.Minute
			default:
				hadReplyErr = true
			}
		}
		applyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		statuses = m.Apply(applyCtx, policy)
		cancel()
		if persist {
			if err := m.Save(policy); err != nil {
				saveFailed = true
				o.logger().Error("cannot persist forwarding policy", "error", err)
				if len(statuses) == 0 {
					statuses = append(statuses, portforward.Status{ID: 0, State: "stopped"})
				}
				for i := range statuses {
					statuses[i].Warning = strings.TrimSpace(statuses[i].Warning + " 转发策略未能保存；重启后等待面板重新授权")
				}
			} else {
				saveFailed = false
			}
		}
		if resyncPending {
			resyncPending = false
			if !requesting {
				stopTimer()
				timer.Reset(0)
			} else {
				resyncPending = true
			}
			continue
		}
		needsReport := !saveFailed && (!hasReported || !slices.Equal(statuses, reportedStatuses))
		if needsReport && !hadReplyErr {
			if !requesting {
				stopTimer()
				timer.Reset(0)
			} else {
				resyncPending = true
			}
			continue
		}
		healthy := !saveFailed && !hadReplyErr
		if healthy {
			for _, st := range statuses {
				if st.State != "running" || st.Warning != "" {
					healthy = false
					break
				}
			}
		}
		if healthy {
			if ws := o.currentWebSocket(); ws != nil && ws.IsConnected() {
				stopTimer()
				continue
			}
		}
		if !requesting {
			stopTimer()
			timer.Reset(retryDelay)
		}
	}
}
func (o *Orchestrator) newForwardingManager() (*portforward.Manager, error) {
	targets := make([]portforward.TargetPermission, 0, len(o.cfg.Forwarding.AllowedTargets))
	for _, target := range o.cfg.Forwarding.AllowedTargets {
		prefix, err := netip.ParsePrefix(target.CIDR)
		if err != nil {
			return nil, err
		}
		targets = append(targets, portforward.TargetPermission{Prefix: prefix, Ports: target.Ports})
	}
	return portforward.New(o.cfg.Kernel.ConfigDir, fmt.Sprintf("%s|%d", o.cfg.Panel.URL, o.cfg.Machine.MachineID), targets...)
}
