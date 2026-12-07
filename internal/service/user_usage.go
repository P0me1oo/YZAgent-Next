package service

import (
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

func (s *Service) userUsageDemand() ([]int, bool) {
	if _, ok := s.proxyKernel(); !ok || !s.realtimeEnabled() {
		return nil, false
	}
	return s.cp.UserUsageDemand()
}

func (s *Service) usageDetailsDue() bool {
	if s.telemetry.stateActive.Load() {
		return false
	}
	return s.cp == nil || s.cp.StateDue()
}

func (s *Service) sampleRequestedUsage(ids []int, sample kernel.UsageSample, now time.Time) {
	// Enforcement runs every sampling cycle even when the panel has no subscribers.
	if len(ids) == 0 && len(s.policy.autoSpeed.rules) == 0 {
		s.policy.userSpeed = userSpeedSampler{maxGap: s.policy.userSpeed.maxGap, scoped: true}
		return
	}
	selected := make(map[int][2]int64, len(ids)+len(s.policy.autoSpeed.rules))
	for id := range s.policy.autoSpeed.rules {
		selected[id] = sample.Traffic.Users[id]
	}
	for _, id := range ids {
		selected[id] = sample.Traffic.Users[id]
	}
	s.policy.userSpeed.sampleSelection(selected, now, true)
	s.updateAutoSpeed(now)
	if len(sample.Users) == 0 {
		return
	}
	rows := make(map[int]panel.UserUsage, len(ids))
	running := s.runtime.kernel.IsRunning() && s.runtime.err == nil
	for _, id := range ids {
		row := panel.UserUsage{}
		if running && s.policy.limiter.HasUser(id) {
			if conns := sample.Users[id]; conns != nil {
				row.IPs = conns.Addresses()
				row.IPConnections = conns.IPConnections()
				row.Connections = &conns.Count
			}
			if rate, ok := s.policy.userSpeed.rates[id]; ok {
				row.Upload = &rate[0]
				row.Download = &rate[1]
			}
			row.LimitKnown = s.policy.autoSpeed.loaded && s.policy.autoSpeed.error == ""
			if p, ok := s.policy.autoSpeed.active[id]; row.LimitKnown && ok && p.Until > now.Unix() {
				row.TemporaryLimit = &panel.TemporaryLimit{Mbps: p.Limit, Until: p.Until}
			}
		}
		rows[id] = row
	}
	s.telemetry.usageBatch = &panel.UserUsageBatch{SampledAt: now.Unix(), Users: rows}
}
