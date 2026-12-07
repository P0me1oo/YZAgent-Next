// Package agentlog 为运行日志提供限量、独立上报和固定批次重试。
package agentlog

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

const capacity = 4096

type collector struct {
	mu          sync.Mutex
	queue       []nlog.Event
	pending     *panel.AgentLogBatch
	path        string
	enabled     bool
	dropped     uint64
	failures    nlog.Failures
	logger      *nlog.NodeLog
	scope       string
	key         *privacy.State
	acceptLevel func(string) bool
	revision    uint64
	cache       nlog.BatchCache
	wake        chan struct{}
}

func (c *collector) add(event nlog.Event) {
	c.mu.Lock()
	if len(c.queue) >= capacity {
		c.dropped++
		c.mu.Unlock()
		return
	}
	c.queue = append(c.queue, event)
	c.revision++
	wake := c.wake
	c.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (c *collector) isIdle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending == nil && len(c.queue) == 0 && c.dropped == 0 && c.revision == c.cache.SavedRevision()
}

func (c *collector) next() *panel.AgentLogBatch {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acceptLevel != nil {
		previous := len(c.queue)
		c.queue = slices.DeleteFunc(c.queue, func(event nlog.Event) bool {
			return !c.acceptLevel(event.Level)
		})
		if len(c.queue) != previous {
			c.revision++
		}
	}
	// 已固定的批次不删减记录，保留重试位置和面板防重编号。
	if c.pending != nil {
		return c.pending
	}
	if c.dropped > 0 && len(c.queue) < capacity {
		if c.acceptLevel == nil || c.acceptLevel("warn") {
			c.queue = append(c.queue, nlog.Event{
				Source: "agent", Level: "warn",
				Message:    fmt.Sprintf("日志队列已满，未保存 %d 条运行日志", c.dropped),
				OccurredAt: time.Now().Unix(),
			})
			c.revision++
		}
		c.dropped = 0
	}
	if len(c.queue) == 0 {
		return nil
	}
	id, err := nlog.NewBatchID()
	if err != nil {
		return nil
	}
	count := min(128, len(c.queue))
	c.pending = &panel.AgentLogBatch{ID: id, Records: append([]nlog.Event(nil), c.queue[:count]...)}
	c.queue = append([]nlog.Event(nil), c.queue[count:]...)
	c.revision++
	return c.pending
}

type saved struct {
	Pending *panel.AgentLogBatch `json:"pending,omitempty"`
	Queue   []nlog.Event         `json:"queue,omitempty"`
}

func (c *collector) cacheOptions() nlog.BatchCacheOptions {
	return nlog.BatchCacheOptions{
		Path:          c.path,
		Scope:         c.scope,
		Key:           c.key,
		MaxPlainBytes: 12 << 20,
		TempPattern:   ".agent-log-*",
	}
}

func (c *collector) save() error {
	return c.cache.Save(c.cacheOptions(), func(canSkip bool, savedRevision uint64) (uint64, bool, bool, any) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if canSkip && c.revision == savedRevision {
			return c.revision, true, false, nil
		}
		empty := c.pending == nil && len(c.queue) == 0
		return c.revision, false, empty, saved{
			Pending: c.pending,
			Queue:   append([]nlog.Event(nil), c.queue...),
		}
	})
}

func (c *collector) restore() error {
	var state saved
	found, err := c.cache.Restore(c.cacheOptions(), &state)
	if err != nil || !found {
		return err
	}
	valid := func(event nlog.Event) bool {
		validKind := event.Event == "" || event.Event == "xray.crash" && event.Source == "xray" && (event.Level == "error" || event.Level == "fatal")
		return validKind && event.NodeID >= 0 && event.OccurredAt > 0 && event.OccurredAt <= time.Now().Add(5*time.Minute).Unix() &&
			(event.Source == "agent" || event.Source == "xray" || event.Source == "singbox") &&
			(event.Level == "debug" || event.Level == "info" || event.Level == "warn" || event.Level == "error" || event.Level == "fatal") &&
			len(event.Message) <= 1600
	}
	if len(state.Queue) > capacity || state.Pending != nil && (!nlog.ValidBatchID(state.Pending.ID) || len(state.Pending.Records) == 0 || len(state.Pending.Records) > 128) {
		return fmt.Errorf("日志缓存格式无效")
	}
	if state.Pending != nil {
		for _, event := range state.Pending.Records {
			if !valid(event) {
				return fmt.Errorf("日志缓存条目无效")
			}
		}
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour).Unix()
	for _, event := range state.Queue {
		if !valid(event) {
			return fmt.Errorf("日志缓存条目无效")
		}
		if event.OccurredAt >= cutoff {
			c.queue = append(c.queue, event)
		}
	}
	// 不删减 pending 内的位置，过期项由面板确认并丢弃，保持幂等键一致。
	c.pending = state.Pending
	c.revision++
	return nil
}

func (c *collector) flush(ctx context.Context, client *panel.Client) {
	batch := c.next()
	if batch == nil {
		return
	}
	if err := c.save(); err != nil {
		c.failures.Local(c.logger, "Agent 日志缓存保存失败", err)
		return
	}
	c.failures.Local(c.logger, "Agent 日志缓存保存失败", nil)
	err := client.ReportAgentLog(ctx, batch)
	if !errors.Is(ctx.Err(), context.Canceled) {
		c.failures.Local(c.logger, "Agent 日志上报未确认", err)
	}
	if err != nil {
		return
	}
	c.mu.Lock()
	c.pending = nil
	c.revision++
	c.mu.Unlock()
	c.saveWithDiagnostic()
}

func (c *collector) saveWithDiagnostic() error {
	err := c.save()
	c.failures.Local(c.logger, "Agent 日志缓存保存失败", err)
	return err
}

func StartWithClient(ctx context.Context, cfg *config.Config, shared *panel.Client) func() {
	if cfg.IsStandalone() || shared == nil {
		return func() {}
	}
	panelCfg := cfg.Panel
	if cfg.Machine != nil {
		panelCfg.MachineID = cfg.Machine.MachineID
		panelCfg.Token = cfg.Machine.Token
		panelCfg.NodeID = 0
	}
	client := shared
	prefix := fmt.Sprintf("agent-log:node:%d", panelCfg.NodeID)
	if panelCfg.MachineID > 0 {
		prefix = fmt.Sprintf("agent-log:machine:%d", panelCfg.MachineID)
	}
	c := &collector{
		logger:      nlog.Scoped(cfg.LogScope(), panelCfg.NodeID, prefix),
		scope:       cfg.LogScope(),
		key:         cfg.RuntimeLogState(),
		acceptLevel: client.AgentLogLevelAllowed,
		wake:        make(chan struct{}, 1),
	}
	if cfg.Kernel.ConfigDir != "" {
		c.path = privacy.StatePath(cfg.Kernel.ConfigDir, privacy.PendingState, fmt.Sprintf("agent-%x.json", sha256.Sum256([]byte(cfg.LogScope()))))
	}
	restoreErr := c.restore()
	unsubscribe := func() {}
	if restoreErr == nil {
		unsubscribe = nlog.SubscribeFiltered(cfg.LogScope(), func(event nlog.Event) bool {
			return client.AgentLogLevelAllowed(event.Level)
		}, c.add)
	}
	policyCh, unsubPolicy := client.SubscribePolicyChanges()
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer unsubPolicy()
		saveFailed := false
		if restoreErr == nil && c.path != "" {
			// Ensure initial disk state is synced if restore loaded queued items.
			saveFailed = c.saveWithDiagnostic() != nil
		}
		timer := time.NewTimer(0)
		defer timer.Stop()
		first := true
		for {
			if !first {
				wait := 5 * time.Second
				if restoreErr == nil && !saveFailed && c.isIdle() && client.HandshakeReady() {
					wait = 60 * time.Second
				}
				timer.Reset(wait)
				select {
				case <-run.Done():
					return
				case <-policyCh:
				case <-c.wake:
					// Coalesce log bursts briefly before building a fixed batch.
					coalesce := time.NewTimer(500 * time.Millisecond)
					select {
					case <-run.Done():
						coalesce.Stop()
						return
					case <-coalesce.C:
					}
				case <-timer.C:
				}
			}
			first = false

			c.enabled = client.HandshakeReady() && client.AgentLogEnabled()
			if restoreErr != nil {
				// 恢复失败通常早于首次策略确认；机器握手确认策略后输出且绝不覆盖原文件。
				if client.HandshakeReady() {
					c.failures.Local(c.logger, "Agent 日志缓存恢复失败，保留原文件", restoreErr)
				}
				continue
			}
			if c.enabled {
				flush, stop := context.WithTimeout(run, 10*time.Second)
				c.flush(flush, client)
				stop()
			}
			// 即使面板暂时不可用也保存队列，不能等网络恢复后才落盘。
			if !c.isIdle() || saveFailed {
				saveFailed = c.saveWithDiagnostic() != nil
			}
		}
	}()
	return func() {
		cancel()
		<-done
		unsubscribe()
		if restoreErr != nil {
			return
		}
		if c.enabled {
			flush, stop := context.WithTimeout(context.Background(), 3*time.Second)
			c.flush(flush, client)
			stop()
		}
		_ = c.saveWithDiagnostic()
	}
}
