package kernel

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate/gatetest"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestSessionTrackerDeviceNormalizationAndLimitSnapshots(t *testing.T) {
	var tracker SessionTracker
	cl := limiter.New()
	cl.UpdateUsers([]model.UserSpec{{ID: 1, UUID: "u-1", DeviceLimit: 1, ConnLimit: 2}})
	tracker.SetConnLimiter(cl)

	// IPv6 /64 prefix rotation shares a single device slot while retaining full addresses for IPConnectionSnapshot.
	if rej, ok := tracker.AdmitLocal(1, "2400:cb00:1:2::10", 1, true); !ok {
		t.Fatalf("first IPv6 connection rejected: %+v", rej)
	}
	if rej, ok := tracker.AdmitLocal(1, "2400:cb00:1:2::abcd", 1, true); !ok {
		t.Fatalf("same /64 IPv6 connection rejected: %+v", rej)
	}
	// Different /64 should hit device limit before concurrency limit.
	if rej, ok := tracker.AdmitLocal(1, "2400:cb00:1:3::1", 1, true); ok || rej.Kind != model.ConnLimitKindDevice {
		t.Fatalf("different /64 should fail device limit, got ok=%v rej=%+v", ok, rej)
	}
	// Same /64 third connection should hit concurrency limit (2).
	if rej, ok := tracker.AdmitLocal(1, "2400:cb00:1:2::10", 1, true); ok || rej.Kind != model.ConnLimitKindConcurrent || rej.Limit != 2 || rej.Observed != 2 {
		t.Fatalf("third connection should fail concurrent limit, got ok=%v rej=%+v", ok, rej)
	}

	ipSnapshot := tracker.IPConnectionSnapshot()
	if ipSnapshot[1]["2400:cb00:1:2::10"] != 1 || ipSnapshot[1]["2400:cb00:1:2::abcd"] != 1 || len(ipSnapshot[1]) != 2 {
		t.Fatalf("IPConnectionSnapshot lost full IPv6 addresses: %v", ipSnapshot)
	}

	events := cl.SnapshotLimitEvents()[1]
	if events.DeviceHits != 1 || events.ConnHits != 1 {
		t.Fatalf("unexpected limit events: %+v", events)
	}
	if events.ConnSnapshot == nil || !slices.Equal(events.ConnSnapshot.ActiveIPs, []string{"2400:cb00:1:2::10", "2400:cb00:1:2::abcd"}) {
		t.Fatalf("unexpected conn snapshot: %+v", events.ConnSnapshot)
	}

	tracker.ReleaseConn(1, "2400:cb00:1:2::10")
	tracker.ReleaseConn(1, "2400:cb00:1:2::abcd")
	if tracker.ActiveCount() != 0 || len(tracker.BusyUsers()) != 0 {
		t.Fatalf("active connections not cleared: active=%d busy=%v", tracker.ActiveCount(), tracker.BusyUsers())
	}
}

func TestSessionTrackerRelaySourceIdempotentRelease(t *testing.T) {
	var tracker SessionTracker
	rel1 := tracker.TrackRelaySource(1, 7, "198.51.100.1")
	rel2 := tracker.TrackRelaySource(1, 7, "198.51.100.1")
	relDirect := tracker.TrackRelaySource(1, 0, "198.51.100.2")

	alive := tracker.RelayUserAlive()
	if !alive[1][7]["198.51.100.1"] || !alive[1][0]["198.51.100.2"] {
		t.Fatalf("RelayUserAlive = %v", alive)
	}
	_, relayCounts := tracker.ConnectionCounts()
	if relayCounts[1][7] != 2 || relayCounts[1][0] != 1 {
		t.Fatalf("relayCounts = %v", relayCounts)
	}

	rel1()
	rel1() // idempotent
	_, relayCounts = tracker.ConnectionCounts()
	if relayCounts[1][7] != 1 {
		t.Fatalf("idempotent release double-decremented: %v", relayCounts)
	}
	rel2()
	relDirect()
	if got := tracker.RelayUserAlive(); len(got) != 0 {
		t.Fatalf("RelayUserAlive not empty after release: %v", got)
	}
}

func TestSessionTrackerPendingDeviceGateReservesConcurrencyAndRollsBackOnDeny(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	remote := &gatetest.Remote{Admit: func(ctx context.Context, _ devicegate.AdmissionRequest) (devicegate.AdmissionReply, error) {
		close(started)
		select {
		case <-ctx.Done():
			return devicegate.AdmissionReply{}, ctx.Err()
		case <-finish:
		}
		return devicegate.AdmissionReply{Status: "denied", Limit: 1, Observed: 1}, nil
	}}
	gate := gatetest.Manager(t, remote)

	var tracker SessionTracker
	cl := limiter.New()
	cl.UpdateUsers([]model.UserSpec{{ID: 1, ConnLimit: 1}})
	tracker.SetConnLimiter(cl)
	tracker.SetDeviceGate(gate)

	if _, ok := tracker.AdmitLocal(1, "8.8.8.8", 1, true); !ok {
		t.Fatal("pending admission should reserve concurrency slot")
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if permit, err := tracker.AcquireDevice(t.Context(), 1, "8.8.8.8", func() bool { return true }); err == nil || permit != nil {
			t.Errorf("expected denied permit, got (%v, %v)", permit, err)
		}
	}()

	<-started
	if tracker.ActiveCount() != 0 || tracker.UserPendingCount(1) != 1 || !tracker.BusyUsers()[1] {
		t.Fatal("pending slot should not report active online yet, but must mark user busy")
	}
	if rej, ok := tracker.AdmitLocal(1, "8.8.4.4", 1, true); ok || rej.Kind != model.ConnLimitKindConcurrent {
		t.Fatalf("concurrent connection while pending should be rejected, got ok=%v rej=%+v", ok, rej)
	}

	close(finish)
	wg.Wait()
	if tracker.UserPendingCount(1) != 0 || tracker.ActiveCount() != 0 {
		t.Fatal("denied permit did not release pending slot")
	}
	if stats := cl.SnapshotLimitEvents()[1]; stats.DeviceHits != 1 || stats.ConnHits != 1 {
		t.Fatalf("expected 1 device denial and 1 concurrent hit, got %+v", stats)
	}
}
