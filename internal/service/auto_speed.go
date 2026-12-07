package service

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/autospeed"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

type autoSpeedState struct {
	rules      map[int]*autospeed.Rule
	readFailed bool
	manager    autospeed.Manager
	loaded     bool
	active     map[int]autospeed.Penalty
	error      string
}

func (s *Service) autoSpeedPath() string {
	if s.report.pendingStore == nil {
		return ""
	}
	return privacy.StatePath(filepath.Dir(s.report.pendingStore.path), privacy.AutoSpeedState, filepath.Base(s.report.pendingStore.path))
}

func (s *Service) updateAutoSpeed(now time.Time) {
	if s.policy.autoSpeed.rules == nil {
		s.policy.autoSpeed.rules = make(map[int]*autospeed.Rule)
		for _, u := range s.runtime.lastUsers {
			if u.AutoSpeedLimit.Valid() {
				s.policy.autoSpeed.rules[u.ID] = u.AutoSpeedLimit
			}
		}
	}
	rules := s.policy.autoSpeed.rules
	if !s.policy.autoSpeed.loaded {
		s.policy.autoSpeed.loaded = true
		if path := s.autoSpeedPath(); path != "" {
			if data, err := privacy.ReadFile(path); err == nil {
				var saved map[int]autospeed.Penalty
				if err := json.Unmarshal(data, &saved); err == nil {
					s.policy.autoSpeed.manager.Restore(saved, rules, now)
				} else {
					s.telemetry.failures.Report(s.logger(), "临时限速状态解析失败，保留原文件", err)
					s.policy.autoSpeed.readFailed = true
					s.policy.autoSpeed.error = "临时限速状态损坏，已保留原文件"
				}
			} else if !os.IsNotExist(err) {
				s.telemetry.failures.Report(s.logger(), "临时限速状态读取失败", err)
				s.policy.autoSpeed.error = "读取临时限速状态失败"
				s.policy.autoSpeed.readFailed = true
			}
		}
	}
	for _, id := range s.policy.userSpeed.reset {
		s.policy.autoSpeed.manager.ResetSample(id)
	}
	s.policy.userSpeed.reset = s.policy.userSpeed.reset[:0]
	active := s.policy.autoSpeed.manager.UpdateSampleWithGap(rules, s.policy.userSpeed.rates, s.policy.userSpeed.at, now, s.policy.userSpeed.maxGap)
	if s.policy.autoSpeed.active != nil && maps.Equal(active, s.policy.autoSpeed.active) && s.policy.autoSpeed.error == "" {
		return
	}
	limits := map[int]int{}
	for id, p := range active {
		limits[id] = p.Limit
	}
	s.policy.speedTracker.SetTemporary(limits)
	if pk, ok := s.proxyKernel(); ok {
		pk.RefreshSpeedLimits()
	}
	s.policy.autoSpeed.active = active
	if path := s.autoSpeedPath(); path != "" && !s.policy.autoSpeed.readFailed {
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			var data []byte
			data, err = json.Marshal(active)
			if err == nil {
				err = privacy.WriteFile(path, data, 0o600)
			}
		}
		s.telemetry.failures.Report(s.logger(), "临时限速状态保存失败", err)
		if err != nil {
			s.policy.autoSpeed.error = "保存临时限速状态失败"
		} else {
			s.policy.autoSpeed.error = ""
		}
	}
}
