package xray

import (
	"context"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
)

func (x *Xray) ReadUserUsage(_ context.Context, ids []int) kernel.UsageSample {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.collectStatsLocked()
	sample := kernel.NewUsageSample(ids)
	sample.Traffic.Users = copyTraffic(x.cumTraffic)
	sample.Traffic.Relay = copyTraffic(x.cumRelayTraffic)
	sample.Traffic.RelayUsers = x.copyRelayUserTrafficLocked()
	online := make(map[int]struct{})
	add := func(d *LimitDispatcher) {
		if d == nil {
			return
		}
		sample.Connections += int(d.connCount.Load())
		d.sessions.AppendUsageSample(&sample, online)
	}
	add(x.limitDispatcher)
	for _, previous := range x.retired {
		add(previous.dispatcher)
	}
	sample.OnlineUsers = len(online)
	return sample
}
