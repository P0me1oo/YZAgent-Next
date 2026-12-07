package service

import (
	"os"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/privacy/privacytest"
)

func TestInflightBatchCacheSurvivesNewTrafficAndFailedWrite(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	s, _ := newPersistentReportService(t, dir)
	recordShutdownTraffic(s, 100)
	batch := s.takeReportBatch()
	journal := s.report.pendingStore.path + ".journal"
	if err := os.RemoveAll(journal); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("block directory"), 0600); err != nil {
		t.Fatal(err)
	}
	recordShutdownTraffic(s, 130)
	if err := s.persistPending(); err == nil {
		t.Fatal("expected blocked journal write")
	}
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	if err := s.persistPending(); err != nil {
		t.Fatal(err)
	}
	restored, _ := newPersistentReportService(t, dir)
	restored.restorePendingReports()
	old := restored.takeReportBatch()
	if old.id != batch.id || old.payload.DirectTraffic[1] != [2]int64{100, 100} {
		t.Fatal("fixed batch changed during new traffic or retry")
	}
	restored.forgetCompletedReport(old)
	next := restored.takeReportBatch()
	if next.id == old.id || next.payload.DirectTraffic[1] != [2]int64{30, 30} {
		t.Fatal("new traffic lost or mixed with fixed batch")
	}
}
