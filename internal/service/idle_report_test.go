package service

import (
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/privacy/privacytest"
)

func TestIdleReportingSkipsBatchesAndStorage(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	s, sink := newPersistentReportService(t, dir)
	s.report.tracker.ProcessRelayUser(map[int]map[int][2]int64{1: {2: {0, 0}}})
	for range 3 {
		s.pushReportAsync()
		s.report.pushWG.Wait()
	}
	if len(sink.snapshot()) != 0 || s.report.reportSeq.Load() != 0 || s.report.pushActive.Load() {
		t.Fatal("idle ticks created accounting work")
	}
	if files := pendingFiles(t, dir); len(files) != 0 {
		t.Fatal("idle ticks created storage", files)
	}
	s.pushReportSync()
	if len(sink.snapshot()) != 0 {
		t.Fatal("idle shutdown sent an empty batch")
	}
}

func TestReportingRetainsEachAccountingScope(t *testing.T) {
	for _, scope := range []string{"direct", "entry", "relay", "relay-user", "limit"} {
		t.Run(scope, func(t *testing.T) {
			s, sink := newShutdownReportService()
			switch scope {
			case "direct":
				s.report.tracker.ProcessSummary(map[int][2]int64{1: {1, 2}}, 0, 0)
			case "entry":
				s.report.tracker.SetEntryRuntime(true)
				s.report.tracker.ProcessSummary(map[int][2]int64{1: {1, 2}}, 0, 0)
			case "relay":
				s.report.tracker.ProcessRelay(map[int][2]int64{-2: {1, 2}})
			case "relay-user":
				s.report.tracker.ProcessRelayUser(map[int]map[int][2]int64{1: {2: {1, 2}}})
			case "limit":
				s.policy.limiter.UpdateUsers([]model.UserSpec{{ID: 1}})
				s.policy.limiter.ReportLimited(1, model.ConnLimitKindConcurrent, 1, 2)
			}
			s.pushReportAsync()
			s.report.pushWG.Wait()
			s.pushReportAsync()
			s.report.pushWG.Wait()
			if len(sink.snapshot()) != 1 {
				t.Fatalf("expected one nonempty batch, got %d", len(sink.snapshot()))
			}
		})
	}
}
