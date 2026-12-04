package singbox

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// 套餐限速变化后，已建立的连接必须立即使用新设置，而不是等用户重连。
func TestConnTrackerSpeedLimitChangesApplyToOpenConnections(t *testing.T) {
	tracker := NewConnTracker(0)
	tracker.SetUserMap(map[string]int{"uuid-1": 1})
	var current atomic.Pointer[rate.Limiter]
	tracker.SetSpeedLimitFunc(func(uuid string) *rate.Limiter {
		if uuid != "uuid-1" {
			return nil
		}
		return current.Load()
	})

	tcp := tracker.RoutedConnection(context.Background(), &testConn{}, testInboundContext("uuid-1", "1.1.1.1"), nil, nil).(*trackedConn)
	udp := tracker.RoutedPacketConnection(context.Background(), &counterTestPacketConn{}, testInboundContext("uuid-1", "1.1.1.1"), nil, nil).(*trackedPacketConn)
	if tcp.currentLimiter() != nil || udp.currentLimiter() != nil {
		t.Fatal("不限速用户的连接不应带限速器")
	}

	limited := rate.NewLimiter(1000, 64*1024)
	current.Store(limited)
	tracker.RefreshSpeedLimits()
	if tcp.currentLimiter() != limited || udp.currentLimiter() != limited {
		t.Fatal("开始限速后已有连接应立即受限")
	}

	current.Store(nil)
	tracker.RefreshSpeedLimits()
	if tcp.currentLimiter() != nil || udp.currentLimiter() != nil {
		t.Fatal("取消限速后已有连接应立即恢复不限速")
	}
	_ = tcp.Close()
	_ = udp.Close()
}

func TestWaitRateSplitsPayloadLargerThanBurst(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitRate(ctx, rate.NewLimiter(1000000, 64), 256); err != nil {
		t.Fatalf("超过单次突发额度的数据应分段等待: %v", err)
	}
}

func TestConnTrackerKnownUserSkipsPerConnSpeedLookupAndShardsConnMap(t *testing.T) {
	tracker := NewConnTracker(0)
	tracker.SetUserMap(map[string]int{"uuid-1": 1})
	var lookups atomic.Int64
	tracker.SetSpeedLimitFunc(func(uuid string) *rate.Limiter {
		lookups.Add(1)
		return nil
	})
	initial := lookups.Load()
	if initial != 1 {
		t.Fatalf("初始刷新应查询 1 次限速器，实际 %d", initial)
	}
	// 持有 usersMu 读锁期间仍可正常登记、按 ID 强制关闭和移除 TCP 连接引用。
	for range 8 {
		base := &testConn{}
		conn := tracker.RoutedConnection(context.Background(), base, testInboundContext("uuid-1", "1.1.1.1"), nil, nil).(*trackedConn)
		pkt := tracker.RoutedPacketConnection(context.Background(), &counterTestPacketConn{}, testInboundContext("uuid-1", "1.1.1.1"), nil, nil)
		tracker.usersMu.RLock()
		closed := tracker.CloseByID(conn.connID)
		tracker.usersMu.RUnlock()
		if !closed || !base.closed {
			t.Fatal("分片连接表按 ID 关闭失败")
		}
		_ = pkt.Close()
	}
	if got := lookups.Load(); got != initial {
		t.Fatalf("已知用户建连不应重复调用限速查找: got %d, want %d", got, initial)
	}
}

func TestWaitRateReusesPooledTimerWithoutHeapAllocs(t *testing.T) {
	ctx := context.Background()
	lim := rate.NewLimiter(rate.Limit(100_000), 64)
	// 先耗尽突发额度，确保后续调用稳定走等待定时器分支。
	if err := waitRate(ctx, lim, 64); err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(10, func() {
		if err := waitRate(ctx, lim, 16); err != nil {
			t.Fatal(err)
		}
	})
	if allocs > 0 {
		t.Fatalf("触发带宽限速等待不应每包分配定时器: allocs=%v", allocs)
	}
}
