package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

type roleMeterKernel struct {
	*fakeKernel
	raw, tail, relayed int64
	readErr            error
}

func (k *roleMeterKernel) Stop() {
	k.raw += k.tail
	k.tail = 0
	k.fakeKernel.Stop()
}

func (k *roleMeterKernel) GetUserTraffic(context.Context) (map[int][2]int64, map[int]map[string]bool, int, error) {
	return map[int][2]int64{1: {k.raw, 0}}, nil, 0, k.readErr
}

func (k *roleMeterKernel) GetRelayTraffic(context.Context) (map[int][2]int64, error) {
	return map[int][2]int64{-17: {k.relayed, 0}}, nil
}

func (k *roleMeterKernel) GetRelayUserTraffic(context.Context) (map[int]map[int][2]int64, error) {
	return map[int]map[int][2]int64{1: {8: {k.relayed, 0}}}, nil
}

func (k *roleMeterKernel) GetRelayUserAlive(context.Context) (map[int]map[int]map[string]bool, error) {
	return nil, nil
}

var _ kernel.RelayTelemetry = (*roleMeterKernel)(nil)

func (k *roleMeterKernel) ReadUserUsage(ctx context.Context, ids []int) kernel.UsageSample {
	s := kernel.NewUsageSample(ids)
	s.Traffic.Users, _, _, _ = k.GetUserTraffic(ctx)
	s.Traffic.Relay, _ = k.GetRelayTraffic(ctx)
	s.Traffic.RelayUsers, _ = k.GetRelayUserTraffic(ctx)
	return s
}

func meterConfigs() (*model.NodeSpec, *model.NodeSpec) {
	direct := &model.NodeSpec{Protocol: "vless", ServerPort: 8443}
	entry := *direct
	entry.Relay = &model.RelayConfig{Mode: model.RelayModeEntry, Accounting: "routes", RouteID: 3}
	return direct, &entry
}

func TestScopedTrafficSamplesRunningRoleAndFinalCounters(t *testing.T) {
	for _, compact := range []bool{false, true} {
		t.Run(map[bool]string{true: "compact", false: "ordinary"}[compact], func(t *testing.T) {
			s, cp := newShutdownReportService()
			core := &roleMeterKernel{fakeKernel: &fakeKernel{}}
			s.runtime.kernel = core
			if compact {
				s.cp = &usageTestPlane{stateTestPublisher: &stateTestPublisher{shutdownReportPlane: cp}}
			}
			s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "11111111-1111-1111-1111-111111111111"}}
			direct, entry := meterConfigs()
			apply := func(c *model.NodeSpec) {
				t.Helper()
				if !s.applyConfigUpdate(t.Context(), c, computeConfigHash(c)) {
					t.Fatalf("could not apply runtime: %v", s.runtime.err)
				}
			}
			sample := func() {
				t.Helper()
				if _, _, err := s.collectTraffic(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			apply(direct)
			core.raw, core.tail = 10, 5
			sample()
			apply(entry)
			core.raw += 20
			core.relayed = 11
			sample()
			core.tail = 3
			apply(direct)
			core.raw += 7
			sample()
			b := s.takeReportBatch().payload
			if b.DirectTraffic[1][0] != 22 || b.EntryTraffic[1][0] != 23 ||
				b.RelayTraffic[-17][0] != 11 || b.RelayUserTraffic[1][8][0] != 11 {
				t.Fatalf("wrong direct, entry or relay counters: %+v", b)
			}
		})
	}
}

func TestScopedTrafficFailedRoleBoundaryRetainsOldRole(t *testing.T) {
	for _, failure := range []string{"read", "persist"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := newPersistentReportService(t, t.TempDir())
			core := &roleMeterKernel{fakeKernel: &fakeKernel{}, raw: 21, tail: 4}
			s.runtime.kernel = core
			s.runtime.lastUsers = []model.UserSpec{{ID: 1, UUID: "11111111-1111-1111-1111-111111111111"}}
			direct, entry := meterConfigs()
			if !s.applyConfigUpdate(t.Context(), direct, computeConfigHash(direct)) {
				t.Fatal(s.runtime.err)
			}
			if failure == "read" {
				core.readErr = errors.New("read failure")
			} else {
				s.report.pendingStore.loadErr = errors.New("storage unavailable")
			}
			if s.applyConfigUpdate(t.Context(), entry, computeConfigHash(entry)) || core.IsRunning() || !s.report.meterSwitchPending {
				t.Fatal("started a new role before the old counters were durable")
			}
			core.readErr, s.report.pendingStore.loadErr = nil, nil
			s.trackAndEnforce(t.Context())
			if !core.IsRunning() || s.report.meterSwitchPending {
				t.Fatal("did not recover the same desired role")
			}
			core.raw += 30
			if _, _, err := s.collectTraffic(t.Context()); err != nil {
				t.Fatal(err)
			}
			b := s.takeReportBatch().payload
			if b.DirectTraffic[1][0] != 25 || b.EntryTraffic[1][0] != 30 {
				t.Fatal("recovery changed the billing role", b.DirectTraffic, b.EntryTraffic)
			}
		})
	}
}

func TestScopedTrafficRestartKeepsInFlightAndPendingSeparate(t *testing.T) {
	dir := t.TempDir()
	first, _ := newPersistentReportService(t, dir)
	saved := pendingReportFile{
		Version:  pendingReportVersion,
		Identity: first.report.pendingStore.identity,
		Batch:    &pendingBatch{ID: "already-sent", pendingTraffic: pendingTraffic{Direct: map[int][2]int64{1: {4, 5}}}},
		Pending:  pendingTraffic{Direct: map[int][2]int64{1: {3, 4}}},
	}
	raw, _ := json.Marshal(saved)
	if err := first.report.pendingStore.writeProtected(first.report.pendingStore.path, raw); err != nil {
		t.Fatal(err)
	}
	first.restorePendingReports()
	first.report.tracker.ProcessSummary(map[int][2]int64{1: {6, 8}}, 0, 0)
	if err := first.persistPending(); err != nil {
		t.Fatal(err)
	}
	first.report.tracker.SetEntryRuntime(true)
	first.report.tracker.ProcessSummary(map[int][2]int64{1: {12, 16}}, 0, 0)
	if err := first.persistPending(); err != nil {
		t.Fatal(err)
	}

	second, _ := newPersistentReportService(t, dir)
	second.restorePendingReports()
	batch := second.takeReportBatch()
	if batch.id != saved.Batch.ID || batch.payload.DirectTraffic[1] != [2]int64{4, 5} {
		t.Fatalf("old sent batch changed: %+v", batch)
	}
	second.forgetCompletedReport(batch)
	mixed := second.takeReportBatch().payload
	if mixed.DirectTraffic[1] != [2]int64{9, 12} || mixed.EntryTraffic[1] != [2]int64{6, 8} {
		t.Fatalf("pending journal lost the sample roles: %+v", mixed)
	}

	third, _ := newPersistentReportService(t, dir)
	third.restorePendingReports()
	retry := third.takeReportBatch().payload
	if retry.ReportID != mixed.ReportID || retry.DirectTraffic[1] != mixed.DirectTraffic[1] || retry.EntryTraffic[1] != mixed.EntryTraffic[1] {
		t.Fatalf("scoped retry changed after restart: %+v", retry)
	}
}

func TestSamplePricesSurviveRestartWithAnUnacknowledgedBatch(t *testing.T) {
	dir := t.TempDir()
	s, _ := newPersistentReportService(t, dir)
	ctx := t.Context()
	if err := s.applyRateVersion(ctx, "price-a"); err != nil {
		t.Fatal(err)
	}
	recordShutdownTraffic(s, 10)
	first := s.takeReportBatch()
	recordShutdownTraffic(s, 15)
	if err := s.applyRateVersion(ctx, "price-b"); err != nil {
		t.Fatal(err)
	}
	recordShutdownTraffic(s, 19)
	if err := s.persistPending(); err != nil {
		t.Fatal(err)
	}
	restored, _ := newPersistentReportService(t, dir)
	restored.restorePendingReports()
	if got := restored.report.pendingUserBytes(); got != 38 {
		t.Fatalf("pending bytes %d", got)
	}
	for i, tc := range []struct {
		version string
		bytes   int64
	}{{"price-a", 10}, {"price-a", 5}, {"price-b", 4}} {
		b := restored.takeReportBatch()
		if b == nil || b.payload.RateVersion != tc.version || b.payload.DirectTraffic[1] != [2]int64{tc.bytes, tc.bytes} {
			t.Fatalf("batch %d: %+v", i, b)
		}
		if i == 0 && b.id != first.id {
			t.Fatalf("retry id changed %s != %s", b.id, first.id)
		}
		restored.forgetCompletedReport(b)
	}
	if got := restored.report.pendingUserBytes(); got != 0 {
		t.Fatalf("remaining %d bytes", got)
	}
}
