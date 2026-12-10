package service

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/privacy/privacytest"
)

func waitForPendingCapture(t *testing.T, s *Service, batch *reportBatch) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.report.reportMu.Lock()
		captured := batch.stored != nil
		s.report.reportMu.Unlock()
		if captured {
			return
		}
		runtime.Gosched()
	}
	t.Fatal("pending snapshot not captured")
}

func TestSamplingContinuesDuringPendingWrite(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	s, _ := newPersistentReportService(t, dir)
	recordShutdownTraffic(s, 100)
	batch := s.takeReportBatchWithPersist(false)
	s.runtime.kernel = &shutdownTrafficKernel{fakeKernel: &fakeKernel{}, traffic: map[int][2]int64{1: {140, 140}}}
	release := privacy.LockFileWrite(s.report.pendingStore.path)
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	saved := make(chan error, 1)
	go func() { saved <- s.persistPending() }()
	waitForPendingCapture(t, s, batch)
	sampled := make(chan error, 1)
	go func() { _, _, err := s.collectTrafficSample(context.Background()); sampled <- err }()
	select {
	case err := <-sampled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("sampling waited for the blocked file writer")
	}
	release()
	released = true
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if err := s.persistPending(); err != nil {
		t.Fatal(err)
	}
	restored, pending, _, err := newPendingReportStore(s.cfg).load()
	if err != nil || restored == nil || restored.ID != batch.id || restored.Direct[1] != [2]int64{100, 100} || pending.Direct[1] != [2]int64{40, 40} {
		t.Fatalf("concurrent sampling was lost or merged into an old batch: batch=%+v pending=%+v err=%v", restored, pending, err)
	}
}

func TestCompletedBatchCannotBeResurrectedByOlderSave(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	s, _ := newPersistentReportService(t, dir)
	recordShutdownTraffic(s, 100)
	batch := s.takeReportBatchWithPersist(false)
	release := privacy.LockFileWrite(s.report.pendingStore.path)
	saved := make(chan error, 1)
	go func() { saved <- s.persistPending() }()
	waitForPendingCapture(t, s, batch)
	recordShutdownTraffic(s, 130)
	acked := make(chan struct{})
	go func() { s.forgetCompletedReport(batch); close(acked) }()
	release()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	select {
	case <-acked:
	case <-time.After(2 * time.Second):
		t.Fatal("acknowledgement did not finish")
	}
	old, pending, _, err := newPendingReportStore(s.cfg).load()
	if err != nil || old != nil || pending.Direct[1] != [2]int64{30, 30} {
		t.Fatalf("stale durable state: batch=%+v pending=%+v err=%v", old, pending, err)
	}
	next := s.takeReportBatch()
	if next == nil || next.id == batch.id || next.payload.DirectTraffic[1] != [2]int64{30, 30} {
		t.Fatal("new traffic did not retain its own batch")
	}
}
