package service

import (
	"context"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type stateTestPublisher struct {
	*shutdownReportPlane
	states chan panel.StatePayload
}

func (p *stateTestPublisher) RealtimeEnabled() bool { return true }
func (p *stateTestPublisher) PublishState(_ context.Context, state panel.StatePayload) error {
	if p.states != nil {
		p.states <- state
	}
	return nil
}

func TestPublishRuntimeStatePreservesNodeBusinessWithoutHostMetrics(t *testing.T) {
	s, cp := newShutdownReportService()
	p := &stateTestPublisher{shutdownReportPlane: cp, states: make(chan panel.StatePayload, 1)}
	s.cp = p
	s.runtime.kernel = &fakeKernel{running: true}
	s.telemetry.operations.snapshot.Store(&operationsSnapshot{Version: 1})
	s.report.tracker.Process(map[int][2]int64{1: {100, 200}}, map[int]map[string]bool{1: {"8.8.8.8": true}}, 3)
	s.report.tracker.ProcessIPConnectionCounts(map[int]map[string]int{1: {"8.8.8.8": 3}})

	s.publishRuntimeState(context.Background())
	select {
	case state := <-p.states:
		if state.Operations == nil || state.Online[1] != 1 || len(state.Alive[1]) != 1 || state.IPConnectionCounts[1]["8.8.8.8"] != 3 {
			t.Fatalf("实时状态丢失代理业务字段: %+v", state)
		}
		if state.Metrics != nil {
			t.Fatalf("无探针结果时不应构造冗余主机指标: %+v", state.Metrics)
		}
	case <-time.After(time.Second):
		t.Fatal("未发送实时业务状态")
	}

	deadline := time.Now().Add(time.Second)
	for s.telemetry.stateActive.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.telemetry.stateActive.Load() {
		t.Fatal("状态上报未完成")
	}
	batch := s.takeReportBatch()
	if batch.payload.DirectTraffic[1] != [2]int64{100, 200} {
		t.Fatalf("状态上报影响了直出计费: %+v", batch.payload)
	}
}
