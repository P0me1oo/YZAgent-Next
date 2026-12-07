package singbox

import (
	"context"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
)

func (s *SingBox) ReadUserUsage(_ context.Context, ids []int) kernel.UsageSample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sample := kernel.NewUsageSample(ids)
	if s.traffic != nil {
		sample.Traffic.Users = s.traffic.snapshot()
		sample.Traffic.Relay = s.traffic.relaySnapshot()
		sample.Traffic.RelayUsers = s.traffic.relayUserSnapshot()
	}
	ct := s.connTracker
	if ct == nil {
		return sample
	}
	online := make(map[int]struct{})
	sample.Connections = ct.sessions.AppendUsageSample(&sample, online)
	sample.OnlineUsers = len(online)
	return sample
}
