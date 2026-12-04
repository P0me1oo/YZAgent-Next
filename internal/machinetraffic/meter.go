// Package machinetraffic 管理服务器额度，支持网卡计量和面板汇总的代理计量。
package machinetraffic

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	_ "time/tzdata"
)

const MaxBytes uint64 = 9007199254740991

const proxyConfirmationTimeout = 180 * time.Second

type Policy struct {
	ProxyUncertain bool     `json:"proxy_uncertain,omitempty"`
	Limit          uint64   `json:"limit"`
	Mode           string   `json:"mode"`
	ResetDay       int      `json:"reset_day"`
	Timezone       string   `json:"timezone"`
	Interfaces     []string `json:"interfaces"`
	Revision       uint64   `json:"revision"`
	Epoch          uint64   `json:"epoch"`
	PeriodStart    int64    `json:"period_start"`
	PeriodEnd      int64    `json:"period_end"`
	RX             uint64   `json:"rx"`
	TX             uint64   `json:"tx"`
	ProxyRX        uint64   `json:"proxy_rx"`
	ProxyTX        uint64   `json:"proxy_tx"`
	Baseline       uint64   `json:"baseline"`
	Sequence       uint64   `json:"sequence"`
	Initialized    bool     `json:"initialized"`
	Active         bool     `json:"active"`
}

type Sample struct {
	ProxyWarning string   `json:"proxy_warning,omitempty"`
	Revision     uint64   `json:"revision"`
	Mode         string   `json:"mode"`
	Epoch        uint64   `json:"epoch"`
	PeriodStart  int64    `json:"period_start"`
	Sequence     uint64   `json:"sequence"`
	RX           uint64   `json:"rx"`
	TX           uint64   `json:"tx"`
	Initialized  bool     `json:"initialized"`
	Error        string   `json:"error,omitempty"`
	Interfaces   []string `json:"interfaces"`
}

type Counter struct {
	Identity string
	RX       uint64
	TX       uint64
}

type Reading struct {
	Boot     string
	Counters map[string]Counter
}

type Reader func([]string) (Reading, error)

type diskState struct {
	BaselineLost bool `json:",omitempty"`
	Version      int
	Policy       Policy
	Sample       Sample
	Previous     Reading
}

// Meter 的每次采样先持久化再允许代理运行；写盘失败立即进入保护。
type Meter struct {
	mu          sync.Mutex
	path        string
	reader      Reader
	state       diskState
	loaded      bool
	lost        bool
	writeFailed bool
	savedInfo   os.FileInfo
	confirmedAt time.Time
}

func sameMeterFile(path string, saved os.FileInfo) bool {
	if saved == nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return os.SameFile(info, saved) && info.Size() == saved.Size() &&
		info.Mode() == saved.Mode() && info.ModTime().Equal(saved.ModTime())
}

func New(path string, reader Reader) *Meter {
	if reader == nil {
		reader = Read
	}
	m := &Meter{path: path, reader: reader}
	data, err := privacy.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &m.state)
		if err == nil && m.state.Version == 1 && m.state.Policy.Epoch > 0 {
			m.loaded = true
			m.lost = m.state.BaselineLost || m.state.Sample.Error == "state_lost"
			if info, statErr := os.Stat(path); statErr == nil {
				m.savedInfo = info
			}
		} else {
			m.lost = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		m.lost = true
	}
	return m
}

func (m *Meter) Apply(p Policy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.Epoch == 0 || p.Revision == 0 || p.ResetDay < 1 || p.ResetDay > 31 || p.PeriodEnd <= p.PeriodStart || (p.Mode != "outbound" && p.Mode != "both" && p.Mode != "proxy") {
		return errors.New("invalid machine traffic policy")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return errors.New("invalid machine traffic timezone")
	}
	old := m.state.Policy
	if m.loaded && p.Revision < old.Revision {
		return nil
	}
	if !m.loaded || p.Epoch != old.Epoch {
		// 面板已收到过计量而本地状态丢失时，不能用新的零点绕过额度。
		m.lost = p.Initialized
		m.state = diskState{Version: 1, Policy: p, Sample: Sample{
			Epoch: p.Epoch, PeriodStart: p.PeriodStart, RX: p.RX, TX: p.TX, Sequence: p.Sequence,
		}}
		m.loaded = true
	} else {
		// 面板滞后的旧周期不能覆盖 Node 离线时已经完成的新周期。
		if p.PeriodStart < old.PeriodStart {
			p.PeriodStart, p.PeriodEnd, p.Baseline = old.PeriodStart, old.PeriodEnd, old.Baseline
			p.RX, p.TX, p.Sequence = 0, 0, 0
			p.ProxyUncertain = old.ProxyUncertain
			p.ProxyRX, p.ProxyTX = old.ProxyRX, old.ProxyTX
		} else if p.PeriodStart > old.PeriodStart {
			m.state.Sample = Sample{Epoch: p.Epoch, PeriodStart: p.PeriodStart}
			if m.lost || old.Mode == "proxy" {
				m.lost = false
				m.state.Previous = Reading{}
			}
		}
		if !slices.Equal(p.Interfaces, old.Interfaces) {
			m.state.Previous = Reading{}
		}
		if (p.Mode == "proxy") != (old.Mode == "proxy") {
			// 两种来源独立保存，切回网卡后仍从原基线继续。
			m.state.Sample.Initialized, m.state.Sample.Error = false, ""
			m.state.Sample.Interfaces = nil
		}
		if p.PeriodStart == old.PeriodStart {
			p.ProxyRX, p.ProxyTX = max(p.ProxyRX, old.ProxyRX), max(p.ProxyTX, old.ProxyTX)
		}
		if m.state.Sample.PeriodStart == p.PeriodStart {
			m.state.Sample.RX = max(m.state.Sample.RX, p.RX)
			m.state.Sample.TX = max(m.state.Sample.TX, p.TX)
			m.state.Sample.Sequence = max(m.state.Sample.Sequence, p.Sequence)
		}
		m.state.Policy = p
	}
	m.confirmedAt = time.Now()
	return m.saveLocked()
}

func boundary(month time.Time, day int) time.Time {
	last := time.Date(month.Year(), month.Month()+1, 0, 0, 0, 0, 0, month.Location()).Day()
	return time.Date(month.Year(), month.Month(), min(day, last), 0, 0, 0, 0, month.Location())
}

func Period(now time.Time, day int, zone string) (int64, int64, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || day < 1 || day > 31 {
		return 0, 0, errors.New("invalid reset calendar")
	}
	now = now.In(loc)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	start := boundary(month, day)
	if now.Before(start) {
		start = boundary(month.AddDate(0, -1, 0), day)
	}
	nextMonth := time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, loc)
	return start.Unix(), boundary(nextMonth, day).Unix(), nil
}

func add(a, b uint64) uint64 {
	if a >= MaxBytes || b >= MaxBytes-a {
		return MaxBytes
	}
	return a + b
}
func delta(current, previous uint64, reset bool) uint64 {
	if reset || current < previous {
		return current
	}
	return current - previous
}

func (m *Meter) Tick(now time.Time) (Sample, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := &m.state.Policy
	if !m.loaded {
		return Sample{}, true
	}
	prevInit := m.state.Sample.Initialized
	prevErr := m.state.Sample.Error
	prevRX, prevTX := m.state.Sample.RX, m.state.Sample.TX
	prevIfaces := append([]string(nil), m.state.Sample.Interfaces...)
	prevBoot := m.state.Previous.Boot
	prevLost := m.lost
	rolled := now.Unix() >= p.PeriodEnd
	if rolled {
		start, end, _ := Period(now, p.ResetDay, p.Timezone)
		p.ProxyUncertain = false
		p.PeriodStart, p.PeriodEnd, p.Baseline, p.ProxyRX, p.ProxyTX = start, end, 0, 0, 0
		m.state.Sample = Sample{Epoch: p.Epoch, PeriodStart: start}
		if m.lost || p.Mode == "proxy" {
			m.lost = false
			m.state.Previous = Reading{}
		}
	}
	s := &m.state.Sample
	identityChanged := false
	// 代理累计由面板接收节点报告时持久化，心跳仅确认模式和控制通道。
	if p.Mode == "proxy" {
		s.Error, s.Initialized, s.Interfaces = "", true, nil
	} else {
		reading, err := m.reader(p.Interfaces)
		if m.lost {
			s.Error, s.Initialized = "state_lost", false
		} else if err != nil || len(reading.Counters) == 0 || reading.Boot == "" {
			s.Error = "interfaces_unavailable"
		} else {
			s.Error = ""
			if len(reading.Counters) != len(m.state.Previous.Counters) {
				identityChanged = true
			}
			names := make([]string, 0, len(reading.Counters))
			for name, c := range reading.Counters {
				names = append(names, name)
				if m.state.Previous.Boot != "" {
					prev, ok := m.state.Previous.Counters[name]
					reset := !ok || reading.Boot != m.state.Previous.Boot || c.Identity != prev.Identity
					if reset {
						identityChanged = true
					}
					s.RX = add(s.RX, delta(c.RX, prev.RX, reset))
					s.TX = add(s.TX, delta(c.TX, prev.TX, reset))
				}
			}
			slices.Sort(names)
			s.Interfaces, s.Initialized = names, true
			m.state.Previous = reading
		}
	}
	substantiveChange := rolled ||
		s.Initialized != prevInit ||
		s.Error != prevErr ||
		s.RX != prevRX ||
		s.TX != prevTX ||
		!slices.Equal(s.Interfaces, prevIfaces) ||
		m.state.Previous.Boot != prevBoot ||
		identityChanged ||
		m.lost != prevLost
	if substantiveChange || m.writeFailed || !sameMeterFile(m.path, m.savedInfo) {
		s.Sequence++
		if err := m.saveLocked(); err != nil {
			s.Error = "state_write_failed"
		}
	}
	return m.sampleLocked(), m.blockedLocked(now)
}

func (m *Meter) Snapshot() (Sample, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sampleLocked(), m.blockedLocked(time.Now())
}
func (m *Meter) HasPolicy() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.loaded || m.lost }
func (m *Meter) sampleLocked() Sample {
	s := m.state.Sample
	s.Revision, s.Mode = m.state.Policy.Revision, m.state.Policy.Mode
	s.Interfaces = append([]string{}, s.Interfaces...)
	return s
}
func (m *Meter) blockedLocked(now time.Time) bool {
	p, s := m.state.Policy, m.state.Sample
	if !m.loaded {
		return true
	}
	if !p.Active {
		return true
	}
	if p.Limit == 0 {
		return false
	}
	if p.Mode == "proxy" {
		// 面板负责累计，断线后不能继续用过期额度放行；管理连接保持运行。
		return p.ProxyUncertain || m.writeFailed || !s.Initialized || s.Error != "" || m.confirmedAt.IsZero() || now.Sub(m.confirmedAt) >= proxyConfirmationTimeout || add(p.ProxyRX, p.ProxyTX) >= p.Limit
	}
	used := add(p.Baseline, s.TX)
	if p.Mode == "both" {
		used = add(used, s.RX)
	}
	return m.lost || m.writeFailed || !s.Initialized || s.Error != "" || used >= p.Limit
}

func (m *Meter) saveLocked() (err error) {
	release := privacy.LockFileWrite(m.path)
	defer release()
	defer func() { m.writeFailed = err != nil }()
	m.state.BaselineLost = m.lost
	data, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	data, err = privacy.Protect(m.path, data)
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = privacy.WriteRaw(m.path, data, 0600); err != nil {
		m.savedInfo = nil
		return fmt.Errorf("save machine traffic: %w", err)
	}
	if info, statErr := os.Stat(m.path); statErr == nil {
		m.savedInfo = info
	}
	return nil
}
