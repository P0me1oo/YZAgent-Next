package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

type pendingReportStore struct {
	path            string
	identity        string
	mu              sync.Mutex
	lastHash        [32]byte
	saved           bool
	lastState       pendingReportFile
	journalSeq      uint64
	loadErr         error
	batchCache      pendingBatchCache
	lastBatchHash   [32]byte
	journalDirReady bool
}

const pendingReportVersion = 3

type pendingTraffic struct {
	Direct    map[int][2]int64         `json:"direct_traffic,omitempty"`
	Entry     map[int][2]int64         `json:"entry_traffic,omitempty"`
	Relay     map[int][2]int64         `json:"relay,omitempty"`
	RelayUser map[int]map[int][2]int64 `json:"relay_user,omitempty"`
}

func (p pendingTraffic) empty() bool {
	return len(p.Direct) == 0 && len(p.Entry) == 0 && len(p.Relay) == 0 && len(p.RelayUser) == 0
}

type pendingBatch struct {
	RateVersion string             `json:"rate_version"`
	ID          string             `json:"id"`
	LimitEvents []panel.LimitEvent `json:"limit_events,omitempty"`
	pendingTraffic
}

func (p pendingBatch) empty() bool { return p.pendingTraffic.empty() && len(p.LimitEvents) == 0 }

// A price change seals unsent counters even while an older batch awaits its receipt.
type pendingRates struct {
	Version string          `json:"version,omitempty"`
	Sealed  []*pendingBatch `json:"sealed,omitempty"`
}

func (r pendingRates) equal(other pendingRates) bool {
	return r.Version == other.Version && slices.Equal(r.Sealed, other.Sealed)
}

type pendingReportFile struct {
	Rates           pendingRates   `json:"rates"`
	Version         int            `json:"version"`
	JournalSequence uint64         `json:"journal_sequence,omitempty"`
	Identity        string         `json:"identity"`
	SavedAt         time.Time      `json:"saved_at"`
	Batch           *pendingBatch  `json:"batch,omitempty"`
	Pending         pendingTraffic `json:"pending"`
}

func (p pendingReportFile) validateQueue() error {
	for _, batch := range p.Rates.Sealed {
		if batch == nil || batch.ID == "" || batch.RateVersion == "" || batch.empty() {
			return errors.New("invalid sealed traffic batch")
		}
	}
	if p.Batch != nil && p.Batch.ID == "" && !p.Batch.empty() {
		return errors.New("unconfirmed traffic batch missing its report ID")
	}
	return nil
}

func newPendingReportStore(cfg *config.Config) *pendingReportStore {
	if cfg == nil || cfg.IsStandalone() || strings.TrimSpace(cfg.Kernel.ConfigDir) == "" {
		return nil
	}
	identity := fmt.Sprintf("%s|machine=%d|node=%d",
		strings.TrimRight(strings.TrimSpace(cfg.Panel.URL), "/"), cfg.Panel.MachineID, cfg.Panel.NodeID)
	sum := sha256.Sum256([]byte(identity))
	name := "report-" + hex.EncodeToString(sum[:6]) + ".json"
	return &pendingReportStore{path: privacy.StatePath(cfg.Kernel.ConfigDir, privacy.PendingState, name), identity: identity}
}

func (s *pendingReportStore) save(batch *pendingBatch, pending pendingTraffic, rates pendingRates) error {
	if s == nil {
		return nil
	}
	release := privacy.LockFileWrite(s.path)
	defer release()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return fmt.Errorf("pending storage recovery failed, preserving files: %w", s.loadErr)
	}
	if batch != nil && batch.empty() {
		batch = nil
	}
	if err := s.batchCache.freeze(batch); err != nil {
		return err
	}
	state := pendingReportFile{Version: pendingReportVersion, Identity: s.identity, Batch: s.batchCache.value, Pending: pending, Rates: rates}
	hash := pendingStateHash(state, s.batchCache.hash)
	if s.saved && hash == s.lastHash && rates.equal(s.lastState.Rates) {
		return nil
	}
	empty := batch == nil && pending.empty() && len(rates.Sealed) == 0
	if empty && !s.saved {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !s.saved || s.lastState.Version != pendingReportVersion || s.journalSeq%128 == 127 || empty {
		state.JournalSequence = s.journalSeq + 1
		checkpoint, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if err := s.writeProtected(s.path, checkpoint); err != nil {
			return err
		}
		s.journalSeq = state.JournalSequence
		if err := privacy.RemoveTree(s.path + ".journal"); err != nil {
			return err
		}
		s.journalDirReady = false
		if empty {
			if err := privacy.RemoveFile(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			syncDir(dir)
			s.lastState = pendingReportFile{}
			s.lastHash = [32]byte{}
			s.saved = false
			s.lastBatchHash = [32]byte{}
			return nil
		}
	} else {
		record := pendingJournalRecord{Version: pendingReportVersion, Sequence: s.journalSeq + 1, Pending: diffPending(s.lastState.Pending, pending)}
		if !rates.equal(s.lastState.Rates) {
			record.Rates = &rates
		}
		if s.batchCache.hash != s.lastBatchHash {
			record.BatchChanged = true
			record.Batch = state.Batch
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			return err
		}
		journal := s.path + ".journal"
		info, statErr := os.Stat(journal)
		needParentSync := !s.journalDirReady || statErr != nil || !info.IsDir()
		if err := os.MkdirAll(journal, 0o700); err != nil {
			return err
		}
		if needParentSync {
			syncDir(dir)
			s.journalDirReady = true
		}
		if err := s.writeProtected(filepath.Join(journal, fmt.Sprintf("%020d.json", record.Sequence)), encoded); err != nil {
			return err
		}
		s.journalSeq = record.Sequence
	}
	s.lastState = state
	s.lastState.Pending = clonePendingTraffic(pending)
	s.lastState.JournalSequence = 0
	s.lastHash, s.saved = hash, true
	s.lastBatchHash = s.batchCache.hash
	return nil
}

func (s *pendingReportStore) writeProtected(path string, data []byte) error {
	protected, err := privacy.Protect(path, data)
	if err != nil {
		return err
	}
	return privacy.WriteRaw(path, protected, 0o600)
}

func (s *pendingReportStore) compact() error {
	if s == nil {
		return nil
	}
	release := privacy.LockFileWrite(s.path)
	defer release()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return s.loadErr
	}
	if !s.saved || (s.lastState.Batch == nil && s.lastState.Pending.empty() && len(s.lastState.Rates.Sealed) == 0) {
		return nil
	}
	state := s.lastState
	state.JournalSequence = s.journalSeq
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := s.writeProtected(s.path, data); err != nil {
		return err
	}
	if err := privacy.RemoveTree(s.path + ".journal"); err != nil {
		return err
	}
	s.journalDirReady = false
	syncDir(filepath.Dir(s.path))
	return nil
}

func (s *pendingReportStore) load() (*pendingBatch, pendingTraffic, pendingRates, error) {
	if s == nil {
		return nil, pendingTraffic{}, pendingRates{}, nil
	}
	release := privacy.LockFileWrite(s.path)
	defer release()
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := privacy.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		file := pendingReportFile{Version: pendingReportVersion, Identity: s.identity}
		if err := s.replayJournal(&file, true); err != nil {
			s.loadErr = err
			return nil, pendingTraffic{}, pendingRates{}, err
		}
		if err := file.validateQueue(); err != nil {
			s.loadErr = err
			return nil, pendingTraffic{}, pendingRates{}, err
		}
		if file.JournalSequence == 0 {
			return nil, pendingTraffic{}, pendingRates{}, nil
		}
		if file.Batch != nil && (file.Batch.ID == "" || file.Batch.empty()) {
			file.Batch = nil
		}
		empty := file.Batch == nil && file.Pending.empty() && len(file.Rates.Sealed) == 0
		if !empty {
			checkpoint, err := json.Marshal(file)
			if err == nil {
				err = s.writeProtected(s.path, checkpoint)
			}
			if err != nil {
				s.loadErr = err
				return nil, pendingTraffic{}, pendingRates{}, err
			}
		}
		if err := privacy.RemoveTree(s.path + ".journal"); err != nil {
			s.loadErr = err
			return nil, pendingTraffic{}, pendingRates{}, err
		}
		s.journalDirReady = false
		syncDir(filepath.Dir(s.path))
		if empty {
			s.journalSeq = file.JournalSequence
			return nil, pendingTraffic{}, pendingRates{}, nil
		}
		return s.initLoadedState(file)
	}
	if err != nil {
		s.loadErr = err
		return nil, pendingTraffic{}, pendingRates{}, err
	}
	var file pendingReportFile
	decodeErr := json.Unmarshal(data, &file)
	if decodeErr == nil && file.Identity == s.identity && file.Version != pendingReportVersion {
		s.loadErr = fmt.Errorf("待报文件版本 %d 与当前计量版本 %d 不符，请用生成它的版本结清待报流量", file.Version, pendingReportVersion)
		return nil, pendingTraffic{}, pendingRates{}, s.loadErr
	}
	if err := decodeErr; err != nil || file.Identity != s.identity {
		aside := fmt.Sprintf("%s.invalid-%d", s.path, time.Now().Unix())
		if renameErr := os.Rename(s.path, aside); renameErr != nil {
			return nil, pendingTraffic{}, pendingRates{}, fmt.Errorf("pending report file unreadable and could not be moved aside: %w", renameErr)
		}
		if renameErr := os.Rename(s.path+".journal", aside+".journal"); renameErr != nil && !os.IsNotExist(renameErr) {
			return nil, pendingTraffic{}, pendingRates{}, renameErr
		}
		if err == nil {
			err = fmt.Errorf("version or node identity mismatch")
		}
		return nil, pendingTraffic{}, pendingRates{}, fmt.Errorf("pending report file moved to %s: %w", aside, err)
	}
	if err := s.replayJournal(&file, false); err != nil {
		s.loadErr = err
		return nil, pendingTraffic{}, pendingRates{}, err
	}
	if err := file.validateQueue(); err != nil {
		s.loadErr = err
		return nil, pendingTraffic{}, pendingRates{}, err
	}
	if file.Batch != nil && (file.Batch.ID == "" || file.Batch.empty()) {
		file.Batch = nil
	}
	return s.initLoadedState(file)
}

func (s *pendingReportStore) initLoadedState(file pendingReportFile) (*pendingBatch, pendingTraffic, pendingRates, error) {
	s.journalSeq = file.JournalSequence
	file.JournalSequence = 0
	if err := s.batchCache.freeze(file.Batch); err != nil {
		s.loadErr = err
		return nil, pendingTraffic{}, pendingRates{}, err
	}
	s.lastState = file
	s.lastState.Pending = clonePendingTraffic(file.Pending)
	s.lastState.Batch = s.batchCache.value
	s.lastBatchHash = s.batchCache.hash
	s.lastHash, s.saved = pendingStateHash(file, s.lastBatchHash), true
	return file.Batch, file.Pending, file.Rates, nil
}

func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}
