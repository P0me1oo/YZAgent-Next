package machine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

func (o *Orchestrator) initTraffic(ctx context.Context, p *machinetraffic.Policy) error {
	identity := sha256.Sum256([]byte(fmt.Sprintf("%s|%d", o.cfg.Panel.URL, o.cfg.Machine.MachineID)))
	o.trafficMeter = machinetraffic.New(privacy.StatePath(o.cfg.Kernel.ConfigDir, privacy.MachineTrafficState, fmt.Sprintf("%x.json", identity[:8])), nil)
	return o.activateTraffic(ctx, p, true)
}

func (o *Orchestrator) activateTraffic(ctx context.Context, p *machinetraffic.Policy, initial bool) error {
	if p == nil && !o.trafficMeter.HasPolicy() {
		return nil
	}
	o.trafficDecisionMu.Lock()
	defer o.trafficDecisionMu.Unlock()
	o.trafficEnabled.Store(true)
	setBlocked := o.setTrafficBlocked
	if initial {
		setBlocked = o.trafficBlocked.Store
	}
	setBlocked(true)
	if p != nil {
		if err := o.trafficMeter.Apply(*p); err != nil {
			return err
		}
	}
	sample, blocked := o.trafficMeter.Tick(time.Now())
	setBlocked(blocked)
	if next, err := o.client.ExchangeMachineTraffic(ctx, &sample); err == nil {
		if err = o.trafficMeter.Apply(*next); err != nil {
			return err
		}
		_, blocked = o.trafficMeter.Snapshot()
		setBlocked(blocked)
	}
	return nil
}

// 与节点发现共用启动门禁，只取消代理服务的上下文，管理长连接持续工作。
func (o *Orchestrator) setTrafficBlocked(blocked bool) {
	o.mu.Lock()
	changed := o.trafficBlocked.Swap(blocked) != blocked
	if blocked {
		for _, h := range o.nodes {
			if h.protect != nil {
				h.protect()
			} else {
				h.cancel()
			}
		}
	}
	o.mu.Unlock()
	if changed {
		o.trafficGeneration.Add(1)
		select {
		case o.forwardingWake <- struct{}{}:
		default:
		}
		o.logger().Info("machine traffic protection changed", "blocked", blocked)
		if !blocked && o.runCtx != nil {
			o.runJob(func() { o.rediscover(o.runCtx) })
		}
	}
}

func (o *Orchestrator) trafficLoop(ctx context.Context) {
	if o.trafficMeter == nil {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// 请求在独立协程发送，网络超时不能阻塞本机额度检查。
	reports := make(chan machinetraffic.Sample, 1)
	var ackMu sync.Mutex
	var lastAck machinetraffic.Sample
	var hasAck bool
	var lastErr bool
	var sender sync.WaitGroup
	defer sender.Wait()
	sender.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sample := <-reports:
				if sample.Mode == "proxy" {
					sample.ProxyWarning = o.proxyMeterWarning()
				}
				p, err := o.client.ExchangeMachineTraffic(ctx, &sample)
				o.failures.Report(o.logger(), "machine traffic exchange failed", err)
				if err != nil {
					ackMu.Lock()
					lastErr = true
					ackMu.Unlock()
					continue
				}
				ackMu.Lock()
				lastAck = sample
				hasAck = true
				lastErr = false
				ackMu.Unlock()
				o.trafficDecisionMu.Lock()
				err = o.trafficMeter.Apply(*p)
				o.failures.Report(o.logger(), "machine traffic policy update failed", err)
				_, blocked := o.trafficMeter.Snapshot()
				o.setTrafficBlocked(blocked || (err != nil && p.Limit != 0))
				o.trafficDecisionMu.Unlock()
			}
		}
	})
	enqueue := func(sample machinetraffic.Sample) bool {
		select {
		case <-reports:
		default:
		}
		select {
		case reports <- sample:
			return true
		case <-ctx.Done():
			return false
		}
	}
	count := 0
	for {
		select {
		case <-ctx.Done():
			return
		case pushed := <-o.trafficPushCh:
			if pushed == nil {
				continue
			}
			if !o.trafficEnabled.Load() {
				if err := o.activateTraffic(ctx, pushed, false); err != nil {
					o.logger().Error("machine traffic activation failed", "error", err)
				}
				continue
			}
			o.trafficDecisionMu.Lock()
			err := o.trafficMeter.Apply(*pushed)
			o.failures.Report(o.logger(), "machine traffic policy update failed", err)
			sample, blocked := o.trafficMeter.Tick(time.Now())
			changed := o.trafficBlocked.Load() != (blocked || (err != nil && pushed.Limit != 0))
			o.setTrafficBlocked(blocked || (err != nil && pushed.Limit != 0))
			o.trafficDecisionMu.Unlock()
			if changed && !enqueue(sample) {
				return
			}
		case <-o.trafficSyncWake:
			if !o.trafficEnabled.Load() {
				continue
			}
			o.trafficDecisionMu.Lock()
			sample, blocked := o.trafficMeter.Tick(time.Now())
			o.setTrafficBlocked(blocked)
			o.trafficDecisionMu.Unlock()
			if !enqueue(sample) {
				return
			}
		case now := <-ticker.C:
			if !o.trafficEnabled.Load() {
				continue
			}
			o.trafficDecisionMu.Lock()
			sample, blocked := o.trafficMeter.Tick(now)
			changed := o.trafficBlocked.Load() != blocked
			o.setTrafficBlocked(blocked)
			o.trafficDecisionMu.Unlock()
			count++
			if changed {
				if !enqueue(sample) {
					return
				}
				continue
			}
			if count%5 != 0 {
				continue
			}
			proxyWarn := ""
			if sample.Mode == "proxy" {
				proxyWarn = o.proxyMeterWarning()
			}
			ackMu.Lock()
			acked, prev, hadErr := hasAck, lastAck, lastErr
			ackMu.Unlock()
			sampleChanged := !acked || hadErr ||
				sample.RX != prev.RX || sample.TX != prev.TX ||
				sample.PeriodStart != prev.PeriodStart ||
				sample.Initialized != prev.Initialized ||
				sample.Error != prev.Error ||
				sample.Mode != prev.Mode ||
				sample.Epoch != prev.Epoch ||
				sample.Revision != prev.Revision ||
				proxyWarn != prev.ProxyWarning
			wsConnected := false
			if ws := o.currentWebSocket(); ws != nil && ws.IsConnected() {
				wsConnected = true
			}
			if sampleChanged || (!wsConnected && count%15 == 0) {
				if !enqueue(sample) {
					return
				}
			}
		}
	}
}

func (o *Orchestrator) proxyMeterWarning() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, h := range o.nodes {
		if h.proxyWarning != nil {
			if warning := h.proxyWarning(); warning != "" {
				return warning
			}
		}
	}
	return ""
}
