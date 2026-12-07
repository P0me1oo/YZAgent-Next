package service

import (
	"context"
	"sort"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/limiter"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

// policyEnforcer 聚合连接/速率限制器、动态自动限速、按用户速率采样与全局设备准入门禁。
type policyEnforcer struct {
	limiter      *limiter.Limiter
	speedTracker *limiter.SpeedTracker
	autoSpeed    autoSpeedState
	userSpeed    userSpeedSampler
	deviceGate   *devicegate.Manager
}

func (s *Service) stopDeviceGate() {
	if s.policy.deviceGate == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.policy.deviceGate.Stop(closeCtx); err != nil {
		s.logger().Warn("设备来源退出确认失败", "error", err)
	}
}

func (s *Service) updateUserState(users []model.UserSpec) {
	if s.runtime.lastConfig.IsRelayLanding() {
		users = nil
	}
	s.prepareUserState(users)
}

func (s *Service) prepareUserState(users []model.UserSpec) {
	if users == nil {
		users = []model.UserSpec{}
	}

	if s.policy.deviceGate != nil {
		ids := make([]int, 0, len(users))
		for _, user := range users {
			ids = append(ids, user.ID)
		}
		s.policy.deviceGate.SetUsers(ids)
		s.policy.deviceGate.CheckPermissions()
	}
	s.policy.limiter.UpdateUsers(users)
	s.policy.speedTracker.UpdateBuckets()
	if pk, ok := s.proxyKernel(); ok {
		pk.RefreshSpeedLimits()
	}

	s.runtime.lastUsers = append([]model.UserSpec{}, users...)
	s.runtime.lastUserHash = computeUserHash(users)
	s.policy.autoSpeed.rules = nil
	s.updateAutoSpeed(time.Now())
}

// collectLimitEvents 取出本周期的连接超限统计并转成上报格式。
func (s *Service) collectLimitEvents() []panel.LimitEvent {
	stats := s.policy.limiter.SnapshotLimitEvents()
	if len(stats) == 0 {
		return nil
	}
	events := make([]panel.LimitEvent, 0, len(stats))
	for userID, stat := range stats {
		if stat.SpeedHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID: userID, Kind: "speed", Limit: stat.SpeedLimit,
				Count: stat.SpeedHits, OccurredAt: stat.SpeedFirst, LastAt: stat.SpeedLast,
			})
		}
		if stat.ConnHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindConcurrent,
				Limit:    stat.ConnLimit,
				Observed: stat.PeakConn,
				Count:    stat.ConnHits,
				Snapshot: stat.ConnSnapshot,
			})
		}
		if stat.RateHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindRate,
				Limit:    stat.RateLimit,
				Count:    stat.RateHits,
				Snapshot: stat.RateSnapshot,
			})
		}
		if stat.DeviceHits > 0 {
			events = append(events, panel.LimitEvent{
				UserID:   userID,
				Kind:     model.ConnLimitKindDevice,
				Limit:    stat.DeviceLimit,
				Observed: stat.PeakDevices,
				Count:    stat.DeviceHits,
				IPs:      stat.DeviceIPs,
				Snapshot: stat.DeviceSnapshot,
			})
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].UserID != events[j].UserID {
			return events[i].UserID < events[j].UserID
		}
		return events[i].Kind < events[j].Kind
	})
	return events
}
