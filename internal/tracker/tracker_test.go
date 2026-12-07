package tracker

import (
	"slices"
	"testing"
	"time"
)

func TestProcess_InitialTraffic(t *testing.T) {
	tr := New()
	cumTraffic := map[int][2]int64{
		1: {100, 200},
		2: {50, 80},
	}
	aliveIPs := map[int]map[string]bool{
		1: {"1.1.1.1": true},
		2: {"2.2.2.2": true},
	}
	tr.Process(cumTraffic, aliveIPs, 2)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{100, 200} {
		t.Errorf("user 1 traffic: got %v", flushed[1])
	}
	if flushed[2] != [2]int64{50, 80} {
		t.Errorf("user 2 traffic: got %v", flushed[2])
	}
}

func TestProcess_DeltaCalculation(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	tr.Process(map[int][2]int64{1: {300, 500}}, nil, 1)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{300, 500} {
		t.Errorf("accumulated: got %v, want [300,500]", flushed[1])
	}
}

func TestProcess_CounterReset(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {1000, 2000}}, nil, 1)
	tr.FlushScopedTraffic()

	tr.Process(map[int][2]int64{1: {50, 80}}, nil, 1)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{50, 80} {
		t.Errorf("counter reset: got %v, want [50,80]", flushed[1])
	}
}

func TestProcess_UserDisappears(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	tr.Process(map[int][2]int64{}, nil, 0)
	tr.Process(map[int][2]int64{1: {50, 30}}, nil, 1)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{150, 230} {
		t.Errorf("after disappear: got %v, want [150,230]", flushed[1])
	}
}

func TestProcess_ZeroTraffic(t *testing.T) {
	tr := New()
	tr.Process(map[int][2]int64{}, nil, 0)

	if tr.HasTraffic() {
		t.Error("expected no traffic for empty input")
	}
}

func TestFlushScopedTraffic(t *testing.T) {
	tr := New()
	tr.Process(map[int][2]int64{
		1: {100, 200},
		2: {50, 80},
	}, nil, 2)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{100, 200} {
		t.Errorf("flushed user 1: got %v", flushed[1])
	}
	if flushed[2] != [2]int64{50, 80} {
		t.Errorf("flushed user 2: got %v", flushed[2])
	}

	if tr.HasTraffic() {
		t.Error("expected no traffic after flush")
	}
	flushed2, _ := tr.FlushScopedTraffic()
	if len(flushed2) != 0 {
		t.Errorf("expected empty after second flush, got %v", flushed2)
	}
}

func TestRestoreScopedTraffic(t *testing.T) {
	tr := New()
	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)

	direct, entry := tr.FlushScopedTraffic()
	tr.RestoreScopedTraffic(direct, entry)

	if !tr.HasTraffic() {
		t.Error("expected traffic after restore")
	}

	restored, _ := tr.FlushScopedTraffic()
	if restored[1] != [2]int64{100, 200} {
		t.Errorf("restored: got %v", restored[1])
	}
}

func TestRestoreScopedTraffic_Additive(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	tr.Process(map[int][2]int64{1: {200, 400}}, nil, 1)

	direct, entry := tr.FlushScopedTraffic()
	tr.RestoreScopedTraffic(direct, entry)

	tr.Process(map[int][2]int64{1: {250, 500}}, nil, 1)

	final, _ := tr.FlushScopedTraffic()
	if final[1][0] != 250 || final[1][1] != 500 {
		t.Errorf("additive restore: got %v", final[1])
	}
}

func TestFlushAliveIPs(t *testing.T) {
	tr := New()
	aliveIPs := map[int]map[string]bool{
		1: {"1.1.1.1": true, "2.2.2.2": true},
		2: {"3.3.3.3": true},
	}
	tr.Process(map[int][2]int64{1: {100, 200}, 2: {30, 40}}, aliveIPs, 3)

	flushed := tr.FlushAliveIPs()
	if len(flushed[1]) != 2 {
		t.Errorf("user 1 IPs: got %d, want 2", len(flushed[1]))
	}
	if len(flushed[2]) != 1 {
		t.Errorf("user 2 IPs: got %d, want 1", len(flushed[2]))
	}

	flushed2 := tr.FlushAliveIPs()
	if len(flushed2[1]) != 2 || len(flushed2[2]) != 1 {
		t.Errorf("expected full duplicate snapshot, got %v", flushed2)
	}
}

func TestFlushAliveIPsReturnsExplicitEmptySnapshot(t *testing.T) {
	tr := New()
	tr.Process(map[int][2]int64{}, map[int]map[string]bool{}, 0)

	flushed := tr.FlushAliveIPs()
	if flushed == nil || len(flushed) != 0 {
		t.Fatalf("expected non-nil empty snapshot, got %#v", flushed)
	}
}

func TestFlushAliveIPs_DedupSameIP(t *testing.T) {
	tr := New()
	aliveIPs := map[int]map[string]bool{
		1: {"1.1.1.1": true},
	}
	tr.Process(map[int][2]int64{1: {100, 200}}, aliveIPs, 2)

	flushed := tr.FlushAliveIPs()
	if len(flushed[1]) != 1 {
		t.Errorf("expected 1 IP, got %d", len(flushed[1]))
	}
}

func TestHasTraffic(t *testing.T) {
	tr := New()
	if tr.HasTraffic() {
		t.Error("new tracker should not have traffic")
	}

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	if !tr.HasTraffic() {
		t.Error("should have traffic after process")
	}

	tr.FlushScopedTraffic()
	if tr.HasTraffic() {
		t.Error("should not have traffic after flush")
	}
}

func TestProcess_NoTrafficDelta(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	tr.FlushScopedTraffic()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	if tr.HasTraffic() {
		t.Error("expected no traffic for zero delta")
	}
}

func TestTrafficAccumulation(t *testing.T) {
	tr := New()

	tr.Process(map[int][2]int64{1: {100, 200}}, nil, 1)
	tr.Process(map[int][2]int64{1: {300, 500}}, nil, 1)
	tr.Process(map[int][2]int64{1: {350, 600}}, nil, 1)

	flushed, _ := tr.FlushScopedTraffic()
	if flushed[1] != [2]int64{350, 600} {
		t.Errorf("accumulated: got %v, want [350,600]", flushed[1])
	}
}

func TestFlushAliveIPsPreservesPublicSourceAddresses(t *testing.T) {
	tr := New()
	tr.Process(map[int][2]int64{}, map[int]map[string]bool{
		1: {"203.0.114.7": true, "::ffff:1.1.1.1": true, "1.1.1.1": true, "10.0.0.2": true, "2400:cb00:1:2::abcd": true},
		2: {"203.0.114.8": true},
		3: {"127.0.0.1": true},
	}, 4)

	flushed := tr.FlushAliveIPs()
	slices.Sort(flushed[1])
	if !slices.Equal(flushed[1], []string{"1.1.1.1", "203.0.114.7", "2400:cb00:1:2::abcd"}) || !slices.Equal(flushed[2], []string{"203.0.114.8"}) || len(flushed) != 2 {
		t.Fatalf("设备上报应保留完整公网来源，得到 %v", flushed)
	}
	online := tr.CurrentOnline()
	if online[1] != 5 || online[2] != 1 || online[3] != 1 {
		t.Fatalf("在线人数应包含全部活跃来源，得到 %v", online)
	}
}

func TestTrackerSpeedUsesActualInterval(t *testing.T) {
	tr := New()
	tr.lastProcess = time.Now().Add(-30 * time.Second)
	tr.Process(map[int][2]int64{1: {3000, 6000}}, nil, 0)
	if in, out := tr.InboundSpeed(), tr.OutboundSpeed(); in < 190 || in > 210 || out < 95 || out > 105 {
		t.Fatalf("30 秒内下载 6000、上传 3000 字节，速度应约为 200/100，实际 %d/%d", in, out)
	}
}

func BenchmarkSteadyTenThousandUsers(b *testing.B) {
	tr := New()
	traffic := make(map[int][2]int64, 10000)
	for id := 1; id <= 10000; id++ {
		traffic[id] = [2]int64{1, 1}
	}
	tr.Process(traffic, nil, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tr.Process(traffic, nil, 0)
	}
}
