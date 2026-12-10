package service

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/controlplane"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/tracker"
)

type reportBatch struct {
	id      string
	payload controlplane.ReportPayload
	stored  *pendingBatch // immutable; initialized while reportMu is held
}

// trafficReporter 聚合流量追踪器、幂等批次锁、上报退避、增量持久化队列与计量健康标记。
type trafficReporter struct {
	tracker      *tracker.Tracker
	pushInterval int
	pushBackoff  apiBackoff
	pushActive   atomic.Bool

	// 关闭时先禁止新报告，再等待已登记的后台报告，避免批次相互覆盖。
	pushMu      sync.Mutex
	pushClosing bool
	pushWG      sync.WaitGroup

	// reportMu 保护失败的报告批次；persistMu 串行化快照截取与磁盘发布，不阻塞采样。
	reportMu              sync.Mutex
	persistMu             sync.Mutex
	retryReport           *reportBatch
	persistedBatch        *reportBatch
	persistedRevision     uint64
	pendingPersisted      bool
	rates                 pendingRates
	rateRevision          uint64
	persistedRateRevision uint64

	meterRole          string
	meterSwitchPending bool
	reportBoot         string
	reportSeq          atomic.Uint64

	pendingStore *pendingReportStore
	persistWake  chan struct{}

	meterReadFailed   atomic.Bool
	meterWriteFailed  atomic.Bool
	meterReportFailed atomic.Bool
	relayReadFailed   atomic.Bool
}

func (r *trafficReporter) warning() string {
	switch {
	case r.meterWriteFailed.Load():
		return "proxy_write_failed"
	case r.meterReadFailed.Load() || r.relayReadFailed.Load():
		return "proxy_read_failed"
	case r.meterReportFailed.Load():
		return "proxy_report_failed"
	default:
		return ""
	}
}

// PendingTrafficBytes is used by the machine heartbeat; a starting node has no fresh sample yet.
func (s *Service) PendingTrafficBytes() (int64, bool) {
	sample := s.telemetry.operations.snapshot.Load()
	if sample == nil || time.Now().Unix()-sample.SampledAt >= 35 || s.report.meterWriteFailed.Load() {
		return 0, false
	}
	return sample.PendingBytes, true
}

func (r *trafficReporter) pendingUserBytes() int64 {
	r.reportMu.Lock()
	defer r.reportMu.Unlock()
	total := r.tracker.PendingUserBytes()
	for _, b := range r.rates.Sealed {
		for _, counters := range []map[int][2]int64{b.Direct, b.Entry} {
			for _, v := range counters {
				total += v[0] + v[1]
			}
		}
	}
	if r.retryReport != nil {
		for _, v := range r.retryReport.payload.DirectTraffic {
			total += v[0] + v[1]
		}
		for _, v := range r.retryReport.payload.EntryTraffic {
			total += v[0] + v[1]
		}
	}
	return total
}

func newReportBootID() string {
	buf := make([]byte, 12)
	if _, err := cryptorand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func meterRole(config *model.NodeSpec) string {
	switch {
	case config.IsRelayEntry():
		return "entry"
	case config.IsRelayLanding():
		return "landing"
	default:
		return "direct"
	}
}

func (s *Service) setMeterRole(ctx context.Context, next *model.NodeSpec) error {
	role := meterRole(next)
	if s.report.meterRole != "" && s.report.meterRole != role {
		s.stopKernel()
		if _, _, err := s.collectTraffic(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.report.meterRole == "entry" && s.report.relayReadFailed.Load() {
			return errors.New("旧前置流量明细读取失败")
		}
		if err := s.persistPending(); err != nil {
			return err
		}
	}
	if err := s.applyRateVersion(ctx, next.RateVersion); err != nil {
		return err
	}
	s.report.tracker.SetEntryRuntime(role == "entry")
	s.report.meterRole = role
	s.report.meterSwitchPending = false
	return nil
}

// Samples already accumulated under the previous version retain their own report ID on disk.
func (s *Service) applyRateVersion(ctx context.Context, version string) error {
	r := &s.report
	r.reportMu.Lock()
	old := r.rates.Version
	r.reportMu.Unlock()
	if old == version {
		if r.meterWriteFailed.Load() {
			return s.persistPending()
		}
		return nil
	}
	if old != "" && s.runtime.kernel != nil && s.runtime.kernel.IsRunning() {
		if _, _, err := s.collectTrafficSample(ctx); err != nil {
			return err
		}
		if r.meterRole == "entry" && r.relayReadFailed.Load() {
			return errors.New("切换倍率前读取中转流量失败")
		}
	}
	r.reportMu.Lock()
	if r.tracker.HasPendingTraffic() {
		direct, entry := r.tracker.FlushScopedTraffic()
		batch := &pendingBatch{ID: s.nextReportIDLocked(), RateVersion: r.rates.Version, pendingTraffic: pendingTraffic{Direct: direct, Entry: entry, Relay: r.tracker.FlushRelayTraffic(), RelayUser: r.tracker.FlushRelayUserTraffic()}}
		r.rates.Sealed = append(r.rates.Sealed, batch)
	}
	r.rates.Version = version
	r.rateRevision++
	r.reportMu.Unlock()
	return s.persistPending()
}

// collectTraffic 采样并同步落盘；用于角色切换、退出排空及直接测试调用。
func (s *Service) collectTraffic(ctx context.Context) (connCount, userCount int, err error) {
	connCount, userCount, err = s.collectTrafficSample(ctx)
	if err != nil {
		return 0, 0, err
	}
	if persistErr := s.persistPending(); persistErr == nil {
		s.retireConfirmedIfPersisted()
	}
	return connCount, userCount, nil
}

// collectTrafficSample 只在内存中采样内核计数并通知后台合并落盘，避免每秒主循环阻塞于加密与 fsync。
func (s *Service) collectTrafficSample(ctx context.Context) (connCount, userCount int, err error) {
	defer func() { s.report.meterReadFailed.Store(err != nil) }()
	var traffic map[int][2]int64
	ids, compact := s.userUsageDemand()
	now := time.Now()
	s.telemetry.usageBatch = nil
	if compact && !s.telemetry.usageMode {
		s.report.tracker.ProcessIPConnectionCounts(nil)
		s.report.tracker.ProcessRelayAlive(nil)
	}
	s.telemetry.usageMode = compact
	pk, isProxy := s.proxyKernel()
	if compact && isProxy {
		detailIDs := ids
		if len(ids) > 0 && !s.usageDetailsDue() {
			detailIDs = nil
		}
		sample := pk.ReadUserUsage(ctx, detailIDs)
		connCount = sample.Connections
		traffic = sample.Traffic.Users
		s.report.relayReadFailed.Store(false)
		s.report.tracker.ProcessSummary(traffic, sample.OnlineUsers, connCount)
		s.report.tracker.ProcessRelay(sample.Traffic.Relay)
		s.report.tracker.ProcessRelayUser(sample.Traffic.RelayUsers)
		s.sampleRequestedUsage(ids, sample, now)
	} else {
		var aliveIPs map[int]map[string]bool
		if isProxy {
			traffic, aliveIPs, connCount, err = pk.GetUserTraffic(ctx)
			if err != nil {
				s.policy.userSpeed = userSpeedSampler{maxGap: s.policy.userSpeed.maxGap, scoped: true}
				return 0, 0, err
			}
		}
		if len(s.policy.autoSpeed.rules) > 0 {
			selected := make(map[int][2]int64, len(s.policy.autoSpeed.rules))
			for id := range s.policy.autoSpeed.rules {
				selected[id] = traffic[id]
			}
			s.policy.userSpeed.sampleSelection(selected, now, true)
		} else {
			s.policy.userSpeed = userSpeedSampler{maxGap: s.policy.userSpeed.maxGap, scoped: true}
		}
		s.updateAutoSpeed(now)
		s.report.tracker.Process(traffic, aliveIPs, connCount)
		s.trackRelayTraffic(ctx)
		s.trackRelayAlive(ctx)
		s.trackConnectionCounts(ctx)
	}
	s.retireConfirmedIfPersisted()
	if s.report.pendingStore != nil && s.report.persistWake != nil {
		s.report.reportMu.Lock()
		dirty := !s.report.pendingPersisted || s.report.tracker.PendingRevision() != s.report.persistedRevision || s.report.meterWriteFailed.Load()
		s.report.reportMu.Unlock()
		if dirty {
			select {
			case s.report.persistWake <- struct{}{}:
			default:
			}
		}
	}
	return connCount, len(traffic), nil
}

func (s *Service) retireConfirmedIfPersisted() {
	s.report.reportMu.Lock()
	defer s.report.reportMu.Unlock()
	if s.report.retryReport != nil {
		return
	}
	if s.report.pendingStore != nil && (!s.report.pendingPersisted || s.report.tracker.PendingRevision() != s.report.persistedRevision) {
		return
	}
	if pk, ok := s.proxyKernel(); ok {
		s.report.tracker.RetireConfirmed(pk.RetireTraffic)
	}
}

func (s *Service) runPendingPersister(ctx context.Context) {
	if s.report.pendingStore == nil {
		<-ctx.Done()
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.report.persistWake:
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		_ = s.persistPending()
	}
}

func (s *Service) pushReportAsync() {
	if s.cp == nil || !s.cp.SupportsReporting() {
		return
	}
	s.report.pushMu.Lock()
	defer s.report.pushMu.Unlock()
	if s.report.pushClosing {
		return
	}
	if !s.report.pushActive.CompareAndSwap(false, true) {
		s.logger().Debug("push already in progress, skipping")
		return
	}
	if s.report.pushBackoff.shouldSkip() {
		s.logger().Debug("skipping report due to backoff")
		s.report.pushActive.Store(false)
		return
	}

	batch := s.takeReportBatchWithPersist(false)
	if batch == nil {
		s.report.pushActive.Store(false)
		return
	}
	s.report.pushWG.Add(1)

	go func() {
		defer s.report.pushWG.Done()
		defer s.report.pushActive.Store(false)
		if err := s.sendReport(batch); err != nil {
			s.rememberFailedReport(batch)
			s.report.pushBackoff.onFailure()
			return
		}
		s.forgetCompletedReport(batch)
		s.report.pushBackoff.onSuccess()
		nlog.ReportPushed(len(batch.payload.DirectTraffic) + len(batch.payload.EntryTraffic))
	}()
}

var finalReportBudget = 90 * time.Second
var finalReportRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

func (s *Service) pushReportSync() {
	if s.cp == nil || !s.cp.SupportsReporting() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), finalReportBudget)
	defer cancel()
	defer func() {
		_ = s.persistPending()
		if err := s.report.pendingStore.compact(); err != nil {
			s.logger().Warn("failed to compact pending traffic on shutdown", "error", err)
		}
	}()
	s.report.pushMu.Lock()
	s.report.pushClosing = true
	s.report.pushMu.Unlock()
	finished := make(chan struct{})
	go func() {
		s.report.pushWG.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
		s.logger().Warn("in-flight report exceeded shutdown budget; pending traffic saved")
		return
	}

	if _, _, err := s.collectTraffic(ctx); err != nil {
		s.logger().Warn("failed to collect final traffic", "error", err)
	}

	s.report.reportMu.Lock()
	sealed := len(s.report.rates.Sealed)
	hasRetry := s.report.retryReport != nil
	s.report.reportMu.Unlock()
	batchCount := 1 + sealed
	if hasRetry {
		batchCount++
	}
	for range batchCount {
		if ctx.Err() != nil {
			return
		}
		batch := s.takeReportBatch()
		if batch == nil {
			return
		}
		if !s.pushFinalBatch(ctx, batch) {
			return
		}
	}
}

func (s *Service) pushFinalBatch(ctx context.Context, batch *reportBatch) bool {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		err := s.sendReportContext(ctx, batch)
		if err == nil {
			s.forgetCompletedReport(batch)
			return true
		}
		s.rememberFailedReport(batch)
		deadline, _ := ctx.Deadline()
		if attempt >= len(finalReportRetryDelays) || time.Now().Add(finalReportRetryDelays[attempt]).After(deadline) {
			return false
		}
		s.logger().Debug("retrying final traffic report", "attempt", attempt+1)
		timer := time.NewTimer(finalReportRetryDelays[attempt])
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}

func (s *Service) takeReportBatch() *reportBatch {
	return s.takeReportBatchWithPersist(true)
}

func (s *Service) takeReportBatchWithPersist(persistNow bool) *reportBatch {
	s.report.reportMu.Lock()
	defer func() {
		s.report.reportMu.Unlock()
		if persistNow {
			_ = s.persistPending()
		}
	}()
	if s.report.retryReport != nil {
		return s.report.retryReport
	}
	if len(s.report.rates.Sealed) > 0 {
		s.report.retryReport = restoredReport(s.report.rates.Sealed[0])
		s.report.rates.Sealed[0] = nil
		s.report.rates.Sealed = s.report.rates.Sealed[1:]
		if len(s.report.rates.Sealed) == 0 {
			s.report.rates.Sealed = nil
		}
		s.report.rateRevision++
		return s.report.retryReport
	}
	events := s.collectLimitEvents()
	if !s.report.tracker.HasPendingTraffic() && len(events) == 0 {
		return nil
	}

	reportID := s.nextReportIDLocked()
	direct, entry := s.report.tracker.FlushScopedTraffic()
	batch := &reportBatch{id: reportID, payload: controlplane.ReportPayload{
		ReportID: reportID, RateVersion: s.report.rates.Version, DirectTraffic: direct, EntryTraffic: entry,
		RelayTraffic: s.report.tracker.FlushRelayTraffic(), RelayUserTraffic: s.report.tracker.FlushRelayUserTraffic(),
		LimitEvents: events,
	}}
	s.report.retryReport = batch
	return batch
}

func restoredReport(batch *pendingBatch) *reportBatch {
	return &reportBatch{id: batch.ID, payload: controlplane.ReportPayload{
		ReportID: batch.ID, RateVersion: batch.RateVersion, DirectTraffic: batch.Direct, EntryTraffic: batch.Entry,
		RelayTraffic: batch.Relay, RelayUserTraffic: batch.RelayUser, LimitEvents: batch.LimitEvents,
	}}
}

func (s *Service) restorePendingReports() error {
	if s.report.pendingStore == nil {
		return nil
	}
	batch, pending, rates, err := s.report.pendingStore.load()
	if err != nil {
		s.report.meterWriteFailed.Store(true)
		return err
	}
	rates.Sealed = slices.Clone(rates.Sealed)
	s.report.rates = rates
	if batch != nil {
		s.report.retryReport = restoredReport(batch)
	}
	if len(pending.Direct) > 0 || len(pending.Entry) > 0 {
		s.report.tracker.RestoreScopedTraffic(pending.Direct, pending.Entry)
	}
	if len(pending.Relay) > 0 {
		s.report.tracker.RestoreRelayTraffic(pending.Relay)
	}
	if len(pending.RelayUser) > 0 {
		s.report.tracker.RestoreRelayUserTraffic(pending.RelayUser)
	}
	if batch != nil || !pending.empty() {
		users := len(pending.Direct) + len(pending.Entry)
		if batch != nil {
			users += len(batch.Direct) + len(batch.Entry)
		}
		s.logger().Info("restored pending traffic from previous run", "has_batch", batch != nil, "user_entries", users)
	}
	return nil
}

func (s *Service) persistPending() error {
	s.report.persistMu.Lock()
	defer s.report.persistMu.Unlock()
	return s.savePending(nil)
}

func (s *Service) savePending(completed *reportBatch) error {
	s.report.reportMu.Lock()
	batch := s.report.retryReport
	if completed != nil {
		if batch != completed {
			s.report.reportMu.Unlock()
			return nil
		}
		batch = nil
	}
	if s.report.pendingStore == nil {
		if completed != nil {
			s.report.retryReport = nil
		}
		s.report.reportMu.Unlock()
		return nil
	}
	revision := s.report.tracker.PendingRevision()
	rateRevision := s.report.rateRevision
	if s.report.pendingPersisted && revision == s.report.persistedRevision && rateRevision == s.report.persistedRateRevision && batch == s.report.persistedBatch {
		if completed != nil {
			s.report.retryReport = nil
		}
		s.report.reportMu.Unlock()
		return nil
	}
	var saved *pendingBatch
	if batch != nil {
		if batch.stored == nil {
			batch.stored = &pendingBatch{ID: batch.id, RateVersion: batch.payload.RateVersion, LimitEvents: batch.payload.LimitEvents, pendingTraffic: pendingTraffic{
				Direct:    batch.payload.DirectTraffic,
				Entry:     batch.payload.EntryTraffic,
				Relay:     batch.payload.RelayTraffic,
				RelayUser: batch.payload.RelayUserTraffic,
			}}
		}
		saved = batch.stored
	}
	direct, entry, relay, relayUser := s.report.tracker.ScopedPendingSnapshot()
	pending := pendingTraffic{Direct: direct, Entry: entry, Relay: relay, RelayUser: relayUser}
	rates := pendingRates{Version: s.report.rates.Version, Sealed: slices.Clone(s.report.rates.Sealed)}
	s.report.reportMu.Unlock()

	err := s.report.pendingStore.save(saved, pending, rates)
	s.report.meterWriteFailed.Store(err != nil)
	s.telemetry.failures.Report(s.logger(), "保存待报流量失败", err)
	if err != nil {
		return err
	}
	s.report.reportMu.Lock()
	s.report.persistedRateRevision = rateRevision
	s.report.persistedBatch, s.report.persistedRevision, s.report.pendingPersisted = batch, revision, true
	if completed != nil && s.report.retryReport == completed {
		s.report.retryReport = nil
	}
	s.report.reportMu.Unlock()
	return nil
}

func (s *Service) sendReport(batch *reportBatch) error {
	return s.sendReportContext(context.Background(), batch)
}

func (s *Service) sendReportContext(ctx context.Context, batch *reportBatch) (err error) {
	defer func() { s.report.meterReportFailed.Store(err != nil) }()
	if err := s.persistPending(); err != nil {
		return fmt.Errorf("save report before sending: %w", err)
	}
	defer func() { s.telemetry.failures.Report(s.logger(), "上报流量失败", err) }()
	return s.cp.Report(ctx, batch.payload)
}

func (s *Service) trackRelayTraffic(ctx context.Context) {
	reader, ok := s.runtime.kernel.(kernel.RelayTelemetry)
	if !ok {
		return
	}
	relay, err := reader.GetRelayTraffic(ctx)
	if err != nil {
		s.report.relayReadFailed.Store(true)
		s.telemetry.failures.Report(s.logger(), "get relay traffic failed", err)
		return
	}
	s.report.tracker.ProcessRelay(relay)
	s.telemetry.failures.Report(s.logger(), "get relay traffic failed", nil)

	relayUser, err := reader.GetRelayUserTraffic(ctx)
	if err != nil {
		s.report.relayReadFailed.Store(true)
		s.telemetry.failures.Report(s.logger(), "get per-user relay traffic failed", err)
		return
	}
	s.report.relayReadFailed.Store(false)
	s.report.tracker.ProcessRelayUser(relayUser)
	s.telemetry.failures.Report(s.logger(), "get per-user relay traffic failed", nil)
}

func (s *Service) trackRelayAlive(ctx context.Context) {
	reader, ok := s.runtime.kernel.(kernel.RelayTelemetry)
	if !ok {
		return
	}
	alive, err := reader.GetRelayUserAlive(ctx)
	if err != nil {
		s.telemetry.failures.Report(s.logger(), "get per-node relay alive failed", err)
		return
	}
	s.report.tracker.ProcessRelayAlive(alive)
	s.telemetry.failures.Report(s.logger(), "get per-node relay alive failed", nil)
}

func (s *Service) trackConnectionCounts(ctx context.Context) {
	var ipCounts map[int]map[string]int
	if pk, ok := s.proxyKernel(); ok {
		var err error
		ipCounts, err = pk.GetIPConnectionSnapshot(ctx)
		s.telemetry.failures.Report(s.logger(), "get IP connection snapshot failed", err)
		if err != nil {
			ipCounts = nil
		}
	}
	s.report.tracker.ProcessIPConnectionCounts(ipCounts)
}

func (s *Service) nextReportIDLocked() string {
	seq := s.report.reportSeq.Add(1)
	if s.report.reportBoot == "" {
		s.report.reportBoot = newReportBootID()
	}
	return fmt.Sprintf("%s-%d", s.report.reportBoot, seq)
}

func (s *Service) rememberFailedReport(batch *reportBatch) {
	s.report.reportMu.Lock()
	s.report.retryReport = batch
	s.report.reportMu.Unlock()
	_ = s.persistPending()
}

func (s *Service) forgetCompletedReport(batch *reportBatch) {
	s.report.persistMu.Lock()
	defer s.report.persistMu.Unlock()
	_ = s.savePending(batch)
}

func cloneTraffic(src map[int][2]int64) map[int][2]int64 {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[int][2]int64, len(src))
	for uid, value := range src {
		dst[uid] = value
	}
	return dst
}
