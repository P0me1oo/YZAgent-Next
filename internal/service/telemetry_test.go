package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type demandTestPublisher struct {
	*stateTestPublisher
	details atomic.Bool
}

func (p *demandTestPublisher) TelemetryNeeds() bool { return p.details.Load() }

func TestTelemetrySubscriptionKeepsBusinessState(t *testing.T) {
	s, cp := newShutdownReportService()
	p := &demandTestPublisher{stateTestPublisher: &stateTestPublisher{shutdownReportPlane: cp, states: make(chan panel.StatePayload, 1)}}
	s.cp = p
	recordShutdownTraffic(s, 100)
	read := func() panel.StatePayload {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for s.telemetry.stateActive.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		s.publishRuntimeState(context.Background())
		select {
		case state := <-p.states:
			return state
		case <-time.After(time.Second):
			t.Fatal("没有发送必要状态")
			return panel.StatePayload{}
		}
	}
	state := read()
	if state.Metrics != nil {
		t.Fatal("无订阅时仍发送展示数据")
	}
	if state.Alive == nil || state.Online == nil {
		t.Fatal("必要空快照丢失")
	}
	p.details.Store(true)
	state = read()
	if state.Alive == nil || state.Online == nil {
		t.Fatal("开启订阅后丢失必要快照")
	}
	p.details.Store(false)
	_ = read()
	direct, _ := s.report.tracker.FlushScopedTraffic()
	if got := direct[1]; got != [2]int64{100, 100} {
		t.Fatalf("切换展示上报改变了计费流量：%v", got)
	}
}

type deviceDetailPublisher struct {
	*demandTestPublisher
	omit bool
}

func (p *deviceDetailPublisher) OmitDeviceDetails() bool { return p.omit }

func TestDeviceDetailLeaseKeepsTrackingBillingAndCurrentUsers(t *testing.T) {
	s, cp := newShutdownReportService()
	p := &deviceDetailPublisher{demandTestPublisher: &demandTestPublisher{stateTestPublisher: &stateTestPublisher{shutdownReportPlane: cp, states: make(chan panel.StatePayload, 1)}}}
	s.cp = p
	s.telemetry.operations.snapshot.Store(&operationsSnapshot{Version: 1})
	s.report.tracker.Process(map[int][2]int64{1: {100, 200}}, map[int]map[string]bool{1: {"8.8.8.8": true, "::ffff:8.8.8.8": true}}, 2)
	s.report.tracker.ProcessIPConnectionCounts(map[int]map[string]int{1: {"8.8.8.8": 2}})
	s.report.tracker.ProcessRelayAlive(map[int]map[int]map[string]bool{1: {3: {"8.8.8.8": true}}})
	for _, omit := range []bool{true, false} {
		deadline := time.Now().Add(time.Second)
		for s.telemetry.stateActive.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		p.omit = omit
		s.publishRuntimeState(context.Background())
		select {
		case state := <-p.states:
			if len(state.Online) != 1 || state.Operations == nil {
				t.Fatal("missing online users or runtime state")
			}
			if omit {
				if state.Alive != nil || state.IPConnectionCounts != nil || state.RelayUserAlive != nil {
					t.Fatal("lease still sent the device details")
				}
			} else if len(state.Alive[1]) != 1 || state.Alive[1][0] != "8.8.8.8" || state.IPConnectionCounts[1]["8.8.8.8"] != 2 || len(state.RelayUserAlive[1][3]) != 1 {
				t.Fatal("latest deduplicated device snapshot did not resume")
			}
		case <-time.After(time.Second):
			t.Fatal("state was not sent")
		}
	}
	direct, _ := s.report.tracker.FlushScopedTraffic()
	if direct[1] != [2]int64{100, 200} {
		t.Fatal("omitting display fields drained reliable traffic")
	}
}
