package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/panel"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/tracker"
)

// pendingReportStore 把尚未确认的流量写入节点自己的配置目录，进程重启后继续上报。
//
// 每批报告在发送前先写入磁盘（连同批次编号），面板确认后再移除。重启后原样重发的
// 批次沿用原编号，在面板去重记录保留期内避免重复计费。尚未组成批次的
// 累计流量随同保存，它们还没发出过，恢复后并入下一批即可。
//
// 文件名包含面板地址和节点编号的摘要：配置目录被改绑到其他节点时，旧文件不会
// 被误报给新节点。设备和在线人数是即时状态，不保存；已组成批次的限制事件保存并继续重试。
type pendingReportStore struct {
	path             string
	identity         string
	mu               sync.Mutex
	lastHash         [32]byte
	saved            bool
	lastState        pendingReportFile
	journalSeq       uint64
	loadErr          error
	batchCache       pendingBatchCache
	deferredCache    pendingBatchCache
	lastBatchHash    [32]byte
	lastDeferredHash [32]byte
	journalDirReady  bool
}

const pendingReportVersion = 2

type pendingTraffic struct {
	Scoped    bool                     `json:"scoped,omitempty"`
	Direct    map[int][2]int64         `json:"direct_traffic,omitempty"`
	Entry     map[int][2]int64         `json:"entry_traffic,omitempty"`
	Traffic   map[int][2]int64         `json:"traffic,omitempty"`
	Relay     map[int][2]int64         `json:"relay,omitempty"`
	RelayUser map[int]map[int][2]int64 `json:"relay_user,omitempty"`
}

func (p pendingTraffic) empty() bool {
	return len(p.Traffic) == 0 && len(p.Direct) == 0 && len(p.Entry) == 0 && len(p.Relay) == 0 && len(p.RelayUser) == 0
}

func (p pendingTraffic) aggregate() map[int][2]int64 {
	if p.Scoped {
		return tracker.TotalTraffic(p.Direct, p.Entry)
	}
	return p.Traffic
}

type pendingBatch struct {
	ID          string             `json:"id"`
	LimitEvents []panel.LimitEvent `json:"limit_events,omitempty"`
	pendingTraffic
}

func (p pendingBatch) empty() bool { return p.pendingTraffic.empty() && len(p.LimitEvents) == 0 }

type pendingReportFile struct {
	Version         int           `json:"version"`
	JournalSequence uint64        `json:"journal_sequence,omitempty"`
	Identity        string        `json:"identity"`
	SavedAt         time.Time     `json:"saved_at"`
	Batch           *pendingBatch `json:"batch,omitempty"`
	// An old checkpoint can hold both an immutable batch and unbatched counters.
	// Keep those counters in a distinct immutable batch until its own acknowledgement.
	DeferredLegacy *pendingBatch  `json:"deferred_legacy,omitempty"`
	Pending        pendingTraffic `json:"pending"`
}

func (p pendingReportFile) validateQueue() error {
	if p.DeferredLegacy != nil && (p.DeferredLegacy.Scoped || p.DeferredLegacy.empty() ||
		!p.Pending.Scoped && !p.Pending.empty()) {
		return errors.New("invalid legacy traffic queue; preserve checkpoint for reconciliation")
	}
	items := []pendingTraffic{p.Pending}
	for _, batch := range []*pendingBatch{p.Batch, p.DeferredLegacy} {
		if batch != nil {
			if batch.ID == "" && !batch.empty() {
				return errors.New("unconfirmed traffic batch missing its report ID")
			}
			items = append(items, batch.pendingTraffic)
		}
	}
	for _, item := range items {
		if !item.Scoped && (len(item.Direct) > 0 || len(item.Entry) > 0) ||
			item.Scoped && len(item.Traffic) > 0 && !maps.Equal(item.Traffic, item.aggregate()) {
			return errors.New("inconsistent stored traffic roles; preserve checkpoint for reconciliation")
		}
	}
	return nil
}

// newPendingReportStore 为向面板上报的节点创建存储；独立运行或没有配置目录时返回 nil。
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

// save 用临时文件替换的方式写入，写到一半断电也不会留下损坏的文件。
// 没有任何待确认数据时删除文件。
func (s *pendingReportStore) save(batch *pendingBatch, pending pendingTraffic) error {
	return s.saveQueue(batch, nil, pending)
}

func (s *pendingReportStore) saveQueue(batch, deferred *pendingBatch, pending pendingTraffic) error {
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
	if err := s.deferredCache.freeze(deferred); err != nil {
		return err
	}
	state := pendingReportFile{Version: pendingReportVersion, Identity: s.identity, Batch: s.batchCache.value, DeferredLegacy: s.deferredCache.value, Pending: pending}
	hash := pendingStateHash(state, s.batchCache.hash, s.deferredCache.hash)
	if s.saved && hash == s.lastHash {
		return nil
	}
	empty := batch == nil && deferred == nil && pending.empty()
	if empty && !s.saved {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// 首次、每 128 次变化和清空时发布检查点；中间只追加变化记录。
	// Migrating or promoting a legacy batch changes the queue structure. Publish
	// that transition as one checkpoint before any transport can send the batch.
	deferredChanged := s.deferredCache.hash != s.lastDeferredHash
	if !s.saved || s.lastState.Version != pendingReportVersion || s.journalSeq%128 == 127 || empty || deferredChanged {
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
			s.lastBatchHash, s.lastDeferredHash = [32]byte{}, [32]byte{}
			return nil
		}
	} else {
		record := pendingJournalRecord{Sequence: s.journalSeq + 1, Pending: diffPending(s.lastState.Pending, pending)}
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
	// 输入由采样复制，检查点状态另留独立副本，避免批次移动后改写比较基线。
	s.lastState = state
	s.lastState.Pending = clonePendingTraffic(pending)
	s.lastState.JournalSequence = 0
	s.lastHash, s.saved = hash, true
	s.lastBatchHash, s.lastDeferredHash = s.batchCache.hash, s.deferredCache.hash
	return nil
}

func (s *pendingReportStore) writeProtected(path string, data []byte) error {
	protected, err := privacy.Protect(path, data)
	if err != nil {
		return err
	}
	return privacy.WriteRaw(path, protected, 0o600)
}

// compact 在正常退出前将待确认批次和增量合并到同一版本的检查点。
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
	if !s.saved || (s.lastState.Batch == nil && s.lastState.DeferredLegacy == nil && s.lastState.Pending.empty()) {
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

// load 读取上次保存的数据。文件不存在时返回空结果；内容损坏或属于其他节点时
// 把文件改名保留，交由管理员核对，本次按空结果继续运行。
func (s *pendingReportStore) load() (*pendingBatch, pendingTraffic, error) {
	batch, _, pending, err := s.loadQueue()
	if batch != nil {
		batch.Traffic = batch.aggregate()
	}
	pending.Traffic = pending.aggregate()
	return batch, pending, err
}

func (s *pendingReportStore) loadQueue() (*pendingBatch, *pendingBatch, pendingTraffic, error) {
	if s == nil {
		return nil, nil, pendingTraffic{}, nil
	}
	release := privacy.LockFileWrite(s.path)
	defer release()
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := privacy.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		// 旧版本清空检查点后仍可能写出增量。其基线为空，首条序号不必为 1。
		file := pendingReportFile{Version: pendingReportVersion, Identity: s.identity}
		if err := s.replayJournal(&file, true); err != nil {
			s.loadErr = err
			return nil, nil, pendingTraffic{}, err
		}
		if err := file.validateQueue(); err != nil {
			s.loadErr = err
			return nil, nil, pendingTraffic{}, err
		}
		if file.JournalSequence == 0 {
			return nil, nil, pendingTraffic{}, nil
		}
		if file.Batch != nil && (file.Batch.ID == "" || file.Batch.empty()) {
			file.Batch = nil
		}
		empty := file.Batch == nil && file.DeferredLegacy == nil && file.Pending.empty()
		if !empty {
			checkpoint, err := json.Marshal(file)
			if err == nil {
				err = s.writeProtected(s.path, checkpoint)
			}
			if err != nil {
				s.loadErr = err
				return nil, nil, pendingTraffic{}, err
			}
		}
		if err := privacy.RemoveTree(s.path + ".journal"); err != nil {
			s.loadErr = err
			return nil, nil, pendingTraffic{}, err
		}
		s.journalDirReady = false
		syncDir(filepath.Dir(s.path))
		if empty {
			s.journalSeq = file.JournalSequence
			return nil, nil, pendingTraffic{}, nil
		}
		return s.initLoadedState(file)
	}
	if err != nil {
		s.loadErr = err
		return nil, nil, pendingTraffic{}, err
	}
	var file pendingReportFile
	if err := json.Unmarshal(data, &file); err != nil || (file.Version != 1 && file.Version != pendingReportVersion) || file.Identity != s.identity {
		aside := fmt.Sprintf("%s.invalid-%d", s.path, time.Now().Unix())
		if renameErr := os.Rename(s.path, aside); renameErr != nil {
			return nil, nil, pendingTraffic{}, fmt.Errorf("pending report file unreadable and could not be moved aside: %w", renameErr)
		}
		if renameErr := os.Rename(s.path+".journal", aside+".journal"); renameErr != nil && !os.IsNotExist(renameErr) {
			return nil, nil, pendingTraffic{}, renameErr
		}
		if err == nil {
			err = fmt.Errorf("version or node identity mismatch")
		}
		return nil, nil, pendingTraffic{}, fmt.Errorf("pending report file moved to %s: %w", aside, err)
	}
	if err := s.replayJournal(&file, false); err != nil {
		s.loadErr = err
		return nil, nil, pendingTraffic{}, err
	}
	if err := file.validateQueue(); err != nil {
		s.loadErr = err
		return nil, nil, pendingTraffic{}, err
	}
	if file.Batch != nil && (file.Batch.ID == "" || file.Batch.empty()) {
		file.Batch = nil
	}
	return s.initLoadedState(file)
}

func (s *pendingReportStore) initLoadedState(file pendingReportFile) (*pendingBatch, *pendingBatch, pendingTraffic, error) {
	s.journalSeq = file.JournalSequence
	file.JournalSequence = 0
	if err := s.batchCache.freeze(file.Batch); err != nil {
		s.loadErr = err
		return nil, nil, pendingTraffic{}, err
	}
	if err := s.deferredCache.freeze(file.DeferredLegacy); err != nil {
		s.loadErr = err
		return nil, nil, pendingTraffic{}, err
	}
	s.lastState = file
	s.lastState.Pending = clonePendingTraffic(file.Pending)
	s.lastState.Batch, s.lastState.DeferredLegacy = s.batchCache.value, s.deferredCache.value
	s.lastBatchHash, s.lastDeferredHash = s.batchCache.hash, s.deferredCache.hash
	s.lastHash, s.saved = pendingStateHash(file, s.lastBatchHash, s.lastDeferredHash), true
	return file.Batch, file.DeferredLegacy, file.Pending, nil
}

func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	// 部分平台不支持同步目录，失败不影响已完成的替换。
	_ = f.Sync()
	_ = f.Close()
}
