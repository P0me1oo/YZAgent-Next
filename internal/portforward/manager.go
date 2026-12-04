package portforward

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Manager is owned by one orchestration loop. Processes are reaped by their done channel.
type Manager struct {
	dir, table   string
	realms       map[int]*realmProcess
	nftHash      string
	lock         *os.File
	lookup       lookupFunc
	run          commandFunc
	targets      []TargetPermission
	resolved     map[int]resolutionRecord
	now          func() time.Time
	nftCheckedAt time.Time
	natCheckedAt time.Time
	natPolicy     [32]byte
	natState      []byte
	natError      error
	savedRaw      []byte
	savedInfo     os.FileInfo
	cleanedEmpty  bool
	appliedPolicy [32]byte
	appliedClean  bool
	activeNFT     map[int]resolvedRule
	exited        chan struct{}
	closed        bool
}

func New(dir, identity string, targets ...TargetPermission) (*Manager, error) {
	if err := validateTargetPermissions(targets); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(identity))
	dir = filepath.Join(dir, fmt.Sprintf("forwarding-%x", sum[:8]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		return nil, err
	}
	return &Manager{
		dir:       dir,
		table:     fmt.Sprintf("yz_pf_%x", sum[:8]),
		realms:    map[int]*realmProcess{},
		activeNFT: map[int]resolvedRule{},
		exited:    make(chan struct{}, 1),
		lock:      lock,
		lookup:    resolve,
		run:       runCommand,
		targets:   cloneTargetPermissions(targets),
		resolved:  map[int]resolutionRecord{},
		now:       time.Now,
	}, nil
}

func (m *Manager) Exited() <-chan struct{} {
	return m.exited
}
func (m *Manager) Load() (Policy, error) {
	var p Policy
	raw, err := os.ReadFile(filepath.Join(m.dir, "policy.json"))
	if err != nil {
		return p, err
	}
	if len(raw) > 4<<20 {
		return p, errors.New("cached policy too large")
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		return p, err
	}
	return p, p.Validate()
}
func (m *Manager) Save(p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	path := filepath.Join(m.dir, "policy.json")
	info, statErr := os.Stat(path)
	if statErr == nil && info.Mode().IsRegular() {
		if m.savedInfo != nil && bytes.Equal(raw, m.savedRaw) &&
			os.SameFile(info, m.savedInfo) && info.Size() == m.savedInfo.Size() &&
			info.Mode() == m.savedInfo.Mode() && info.ModTime().Equal(m.savedInfo.ModTime()) {
			return nil
		}
		if m.savedInfo == nil {
			if current, e := os.ReadFile(path); e == nil && bytes.Equal(current, raw) {
				m.savedRaw = append([]byte(nil), raw...)
				m.savedInfo = info
				return nil
			}
		}
	}
	if err := writeAtomic(path, raw); err != nil {
		return err
	}
	if nextInfo, e := os.Stat(path); e == nil {
		m.savedRaw = append([]byte(nil), raw...)
		m.savedInfo = nextInfo
	}
	return nil
}
func writeAtomic(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".forwarding-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
func (m *Manager) unchangedAndHealthy(p Policy, fingerprint [32]byte, now time.Time) bool {
	realmCount, nftCount := 0, 0
	for _, r := range p.Rules {
		rec, ok := m.resolved[r.ID]
		if !ok || rec.policy != fingerprint || rec.rule.Rule != r || now.Sub(rec.checkedAt) >= resolutionRefresh {
			return false
		}
		if r.Mode == "realm" {
			realmCount++
			proc := m.realms[r.ID]
			if proc == nil || !proc.alive() || proc.rule != rec.rule {
				return false
			}
		} else if r.Mode == "nftables" {
			nftCount++
			if m.nftHash == "" || m.activeNFT[r.ID] != rec.rule {
				return false
			}
		}
	}
	if realmCount != len(m.realms) || nftCount != len(m.activeNFT) {
		return false
	}
	if realmCount > 0 && (m.natCheckedAt.IsZero() || now.Sub(m.natCheckedAt) >= natCheckInterval || m.natError != nil) {
		return false
	}
	if nftCount > 0 && (m.nftCheckedAt.IsZero() || now.Sub(m.nftCheckedAt) >= natCheckInterval) {
		return false
	}
	return true
}

func (m *Manager) Apply(ctx context.Context, p Policy) []Status {
	if err := p.Validate(); err != nil {
		m.appliedClean = false
		return []Status{{ID: 0, State: "failed", Error: err.Error()}}
	}
	if len(p.Rules) == 0 && m.cleanedEmpty && len(m.realms) == 0 && m.nftHash == "" {
		if len(m.resolved) != 0 {
			m.resolved = map[int]resolutionRecord{}
		}
		return []Status{}
	}
	rawPolicy, _ := json.Marshal(p)
	fingerprint := sha256.Sum256(rawPolicy)
	now := m.now()
	if len(p.Rules) > 0 && m.appliedClean && fingerprint == m.appliedPolicy && m.unchangedAndHealthy(p, fingerprint, now) {
		statuses := make([]Status, len(p.Rules))
		for i, r := range p.Rules {
			statuses[i] = Status{ID: r.ID, State: "running"}
		}
		sort.Slice(statuses, func(i, j int) bool { return statuses[i].ID < statuses[j].ID })
		return statuses
	}
	m.cleanedEmpty = false
	local := map[netip.Addr]bool{}
	addresses, _ := net.InterfaceAddrs()
	for _, a := range addresses {
		if prefix, e := netip.ParsePrefix(a.String()); e == nil {
			local[prefix.Addr().Unmap()] = true
		}
	}
	desired, statuses := m.resolveDesired(ctx, p, local)
	m.checkRealmNAT(ctx, p, desired, statuses)
	nftRules := []resolvedRule{}
	// Reap old or changed processes before reserving their ports for a new backend.
	for id, proc := range m.realms {
		rr, ok := desired[id]
		if !ok || rr.Mode != "realm" || rr != proc.rule || !proc.alive() {
			proc.stop()
			_ = os.Remove(filepath.Join(m.dir, fmt.Sprintf("realm-%d.json", id)))
			delete(m.realms, id)
		}
	}
	for i, r := range p.Rules {
		rr, ok := desired[r.ID]
		if !ok {
			continue
		}
		if r.Mode == "realm" && m.realms[r.ID] != nil {
			continue
		}
		if r.Mode == "nftables" && m.nftHash != "" && m.activeNFT[r.ID] == rr {
			nftRules = append(nftRules, rr)
			continue
		}
		err := checkPort(r)

		if err == nil && r.Mode == "nftables" {
			nftRules = append(nftRules, rr)
		}
		if err != nil {
			statuses[i].State, statuses[i].Error = "failed", err.Error()
		}
	}
	if err := m.applyNFT(ctx, nftRules); err != nil {
		// A failed transaction must not retain the older, more permissive NAT
		// policy. Cleanup removes only the table whose ownership was verified.
		if cleanupErr := m.applyNFT(ctx, nil); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("previous forwarding cleanup failed: %w", cleanupErr))
		}
		m.activeNFT = map[int]resolvedRule{}
		m.appliedClean = false
		for i := range statuses {
			statuses[i].State, statuses[i].Error = "failed", err.Error()
		}
		// Failed cleanup must remain visible even after the last nftables rule is deleted.
		if len(p.Rules) == 0 {
			statuses = append(statuses, Status{ID: 0, State: "failed", Error: err.Error()})
		}
		return statuses
	}
	nextActiveNFT := make(map[int]resolvedRule, len(nftRules))
	for _, rr := range nftRules {
		nextActiveNFT[rr.ID] = rr
	}
	m.activeNFT = nextActiveNFT
	for i, rule := range p.Rules {
		if rule.Mode != "realm" || statuses[i].State != "running" || m.realms[rule.ID] != nil {
			continue
		}
		process, err := m.startRealm(ctx, desired[rule.ID])
		if err != nil {
			statuses[i].State, statuses[i].Error = "failed", err.Error()
		} else {
			m.realms[rule.ID] = process
		}
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].ID < statuses[j].ID })
	if len(p.Rules) == 0 && len(m.realms) == 0 && m.nftHash == "" {
		m.cleanedEmpty = true
		m.appliedClean = false
	} else {
		allHealthy := len(p.Rules) > 0
		for _, st := range statuses {
			if st.State != "running" || st.Warning != "" {
				allHealthy = false
				break
			}
		}
		m.appliedPolicy = fingerprint
		m.appliedClean = allHealthy
	}
	// Drain any exit notifications generated by processes we just stopped intentionally.
	select {
	case <-m.exited:
	default:
	}
	return statuses
}
func (m *Manager) Close() error {
	if m.closed {
		return nil
	}
	m.closed = true
	for id, p := range m.realms {
		p.stop()
		delete(m.realms, id)
	}
	// Cached policy is diagnostic only; every process requires fresh online authorization.
	err := m.applyNFT(context.Background(), nil)
	if m.lock != nil {
		_ = m.lock.Close()
	}
	return err
}
