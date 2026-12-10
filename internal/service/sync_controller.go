package service

import (
	"context"
	cryptorand "crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// pullResult carries the outcome of an async pullViaAPI back to the main goroutine.
type pullResult struct {
	fromPoll       bool
	config         *model.NodeSpec
	users          []model.UserSpec
	configHash     string
	userHash       string
	generation     uint64
	controlVersion panel.StateVersion
}

// apiBackoff implements simple exponential backoff for API failures.
type apiBackoff struct {
	mu            sync.Mutex
	skipRemaining int
	level         int
}

func (b *apiBackoff) shouldSkip() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.skipRemaining > 0 {
		b.skipRemaining--
		return true
	}
	return false
}

func (b *apiBackoff) onSuccess() {
	b.mu.Lock()
	b.skipRemaining = 0
	b.level = 0
	b.mu.Unlock()
}

func (b *apiBackoff) onFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.level = min(b.level+1, 4)
	b.skipRemaining = 1 << (b.level - 1)
	// 后两级增加不超过四分之一周期的偏移，避免多个节点同时重试。
	if b.skipRemaining >= 4 {
		var jitter [1]byte
		if _, err := cryptorand.Read(jitter[:]); err == nil {
			b.skipRemaining += int(jitter[0]) % (b.skipRemaining/4 + 1)
		}
	}
}

// syncController 维护控制面轮询退避、单飞状态、版本门禁、NodeMailbox 唤醒与共享 WS 同步态。
type syncController struct {
	pullInterval int
	pullBackoff  apiBackoff
	pullActive   atomic.Bool
	pullPending  atomic.Bool
	pullAgain    atomic.Bool
	pullResults  chan pullResult

	wsStatusCh        chan controlplane.StatusChange
	wsResyncPending   atomic.Bool
	wsSynchronized    bool
	initialSyncFresh  bool
	initialSyncedAt   time.Time
	controlVersion    panel.VersionGate
	controlGeneration uint64
	mailbox           *controlplane.NodeMailbox
	mailboxCh         <-chan struct{}
}

func (s *Service) wsConnected() bool {
	return s.cp != nil && s.cp.WSConnected()
}

func (s *Service) markMailboxReadyAndDrain(ctx context.Context) {
	if s.sync.mailbox == nil {
		return
	}
	s.sync.mailbox.MarkReady()
	s.drainMachineMailbox(ctx)
}

func (s *Service) drainMachineMailbox(ctx context.Context) bool {
	if s.sync.mailbox == nil {
		return false
	}
	appliedSnapshot := false
	for {
		event := s.sync.mailbox.DrainIfReady()
		if event == nil {
			return appliedSnapshot
		}
		if event.Type == controlplane.EventSyncSnapshot && event.Config != nil && event.Users != nil {
			appliedSnapshot = true
		}
		if s.handleWSEventWithRequeue(ctx, *event) {
			return appliedSnapshot
		}
	}
}

func (s *Service) requestWSResync(ctx context.Context, reason string) {
	s.sync.wsResyncPending.Store(true)
	s.sync.wsSynchronized = false
	s.sync.initialSyncFresh = false
	if s.nodeLog != nil {
		s.nodeLog.Warn("ws state may be stale, scheduling REST reconciliation", "reason", reason)
	} else {
		s.logger().Warn("ws state may be stale, scheduling REST reconciliation", "reason", reason)
	}
	s.pullViaAPIAsync(ctx)
}

// handleWSStatus 响应共享 WS 在线状态变化：
// 若冷启动初始同步刚完成或当前连接已通过 NodeMailbox 收到完整 sync.snapshot，则直接标记同步就绪，
// 避免紧随 sync.ready 再盲目发起第二次 HTTP /api/v2/server/realtime/sync。
func (s *Service) handleWSStatus(ctx context.Context, status controlplane.StatusChange) {
	if status.ReadCurrent {
		if s.cp == nil {
			return
		}
		status.Connected = s.wsConnected()
	}
	if status.NeedsResync {
		s.requestWSResync(ctx, "drop_detected")
		return
	}
	if status.Connected {
		if s.nodeLog != nil {
			s.nodeLog.Info("ws connected")
		} else {
			s.logger().Info("ws connected")
		}
		drained := s.drainMachineMailbox(ctx)
		freshInitial := s.sync.initialSyncFresh && time.Since(s.sync.initialSyncedAt) < 10*time.Second
		s.sync.initialSyncFresh = false
		if (drained || freshInitial) && !s.sync.wsResyncPending.Load() {
			s.sync.wsSynchronized = true
			return
		}
		s.sync.wsSynchronized = false
		s.pullViaAPIAsync(ctx)
		return
	}

	s.sync.initialSyncFresh = false
	s.sync.wsSynchronized = false
	if s.nodeLog != nil {
		s.nodeLog.Info("ws disconnected")
	} else {
		s.logger().Info("ws disconnected")
	}
	s.pullViaAPIAsync(ctx)
}

func (s *Service) handleWSEvent(ctx context.Context, event controlplane.Event) {
	_ = s.handleWSEventWithRequeue(ctx, event)
}

func (s *Service) handleWSEventWithRequeue(ctx context.Context, event controlplane.Event) bool {
	switch event.Type {
	case controlplane.EventSyncSnapshot:
		if event.Config == nil || event.Users == nil {
			return false
		}
		s.sync.controlGeneration++
		s.applyPullResult(ctx, pullResult{
			config: event.Config, users: event.Users,
			configHash: computeConfigHash(event.Config), userHash: computeUserHash(event.Users),
			controlVersion: event.Version, generation: s.sync.controlGeneration,
		})
		return false

	case controlplane.EventSyncUsersDelta:
		cur := s.sync.controlVersion.Current()
		if cur.Epoch != "" && cur.Epoch == event.Version.Epoch && event.Version.Sequence <= cur.Sequence {
			return false
		}
		if s.runtime.lastConfig == nil || cur.Epoch == "" || cur.Epoch != event.Version.Epoch || cur.Sequence != event.BaseSequence {
			requeued := false
			if (s.sync.pullActive.Load() || s.sync.pullPending.Load()) && s.sync.mailbox != nil {
				s.sync.mailbox.RequeueDelta(event)
				requeued = true
			}
			s.requestWSResync(ctx, "user_delta_base_mismatch")
			return requeued
		}
		prevUsers := model.CloneUsers(s.runtime.lastUsers)
		merged := controlplane.MergeUsersDelta(prevUsers, event.Users, event.RemovedUsers)
		nextHash := computeUserHash(merged)
		if nextHash != s.runtime.lastUserHash {
			if !s.applyUserUpdate(ctx, merged, nextHash) {
				s.prepareUserState(prevUsers)
				s.requestWSResync(ctx, "user_delta_apply_failed")
				return false
			}
		} else if s.policy.deviceGate != nil {
			// Account deadlines can change without changing the kernel user fields.
			s.policy.deviceGate.CheckPermissions()
		}
		if !s.sync.controlVersion.Accept(event.Version) {
			return false
		}
		s.sync.controlGeneration++
		s.sync.wsResyncPending.Store(false)
		s.sync.wsSynchronized = s.wsConnected()
		return false

	case controlplane.EventSyncSnapshotResync:
		s.requestWSResync(ctx, "snapshot_expired")
		return false

	default:
		s.logger().Debug(fmt.Sprintf("unknown ws event: %v", event.Type))
		return false
	}
}

func (s *Service) pullViaAPIAsync(ctx context.Context) {
	if s.cp == nil || !s.cp.SupportsPolling() {
		return
	}
	if s.sync.pullPending.Load() || !s.sync.pullActive.CompareAndSwap(false, true) {
		s.sync.pullAgain.Store(true)
		s.logger().Debug("pull already in progress, marking follow-up pull")
		return
	}
	s.sync.pullAgain.Store(false)
	if s.sync.pullBackoff.shouldSkip() {
		s.logger().Debug("skipping pull due to backoff")
		s.sync.pullActive.Store(false)
		return
	}

	startedGeneration := s.sync.controlGeneration

	go func() {
		snapshot, err := s.cp.Poll(ctx)
		if err != nil {
			s.sync.pullActive.Store(false)
			s.logger().Error("poll control plane failed", "error", err)
			s.sync.pullBackoff.onFailure()
			if s.sync.pullAgain.Swap(false) && ctx.Err() == nil {
				s.pullViaAPIAsync(ctx)
			}
			return
		}
		s.sync.pullBackoff.onSuccess()

		result := pullResult{
			fromPoll: true, generation: startedGeneration,
			controlVersion: snapshot.ControlVersion,
		}
		if snapshot.Config != nil {
			result.config = snapshot.Config
			result.configHash = computeConfigHash(snapshot.Config)
		}
		if snapshot.Users != nil {
			result.users = snapshot.Users
			result.userHash = computeUserHash(snapshot.Users)
		}

		s.sync.pullPending.Store(true)
		s.sync.pullActive.Store(false)
		select {
		case s.sync.pullResults <- result:
		case <-ctx.Done():
			s.sync.pullPending.Store(false)
			s.sync.pullActive.Store(false)
		}
	}()
}

func (s *Service) applyPullResult(ctx context.Context, result pullResult) {
	followUp := false
	if result.fromPoll {
		s.sync.pullPending.Store(false)
		followUp = s.sync.pullAgain.Swap(false)
	}
	if result.generation != s.sync.controlGeneration {
		s.requestWSResync(ctx, "discarded_snapshot")
		return
	}
	if !s.sync.controlVersion.Accept(result.controlVersion) {
		// 面板副本可能暂时落后于推送；保留完整对账需求，按轮询周期重试，避免紧密请求循环。
		s.sync.wsSynchronized = false
		s.sync.wsResyncPending.Store(true)
		if followUp {
			s.pullViaAPIAsync(ctx)
		}
		return
	}
	s.sync.wsResyncPending.Store(false)
	if result.config != nil {
		s.applySchedulingTargets(result.config)
		if result.configHash != "" && result.configHash == s.runtime.lastConfigHash {
			result.config = nil
		}
	}
	s.sync.wsSynchronized = s.wsConnected()

	needsReload := result.config != nil
	usersChanged := result.users != nil && result.userHash != s.runtime.lastUserHash
	if !needsReload {
		if usersChanged {
			s.applyUserUpdate(ctx, result.users, result.userHash)
		}
		s.drainFollowUpAfterPull(ctx, followUp, result.controlVersion)
		return
	}

	if usersChanged {
		s.prepareUserState(result.users)
	}

	applied := s.applyConfigUpdate(ctx, result.config, result.configHash)
	if !applied {
		s.drainFollowUpAfterPull(ctx, followUp, result.controlVersion)
		return
	}
	if usersChanged && !s.runtime.lastConfig.IsRelayLanding() {
		s.runtime.lastUserHash = result.userHash
	}
	s.drainFollowUpAfterPull(ctx, followUp, result.controlVersion)
}

func (s *Service) drainFollowUpAfterPull(ctx context.Context, followUp bool, appliedVersion panel.StateVersion) {
	s.drainMachineMailbox(ctx)
	if !followUp {
		return
	}
	cur := s.sync.controlVersion.Current()
	caughtUpViaDelta := !s.sync.wsResyncPending.Load() && cur.Epoch == appliedVersion.Epoch && cur.Sequence > appliedVersion.Sequence
	if !caughtUpViaDelta {
		s.sync.wsSynchronized = false
		s.pullViaAPIAsync(ctx)
	}
}
