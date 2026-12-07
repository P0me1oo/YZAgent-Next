// Package accesslog 保存路由拦截记录，按批次持久化并等待面板确认。
package accesslog

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"golang.org/x/net/idna"
)

const MaxBatch = 256
const MaxRecords = 32768
const Retention = 7 * 24 * time.Hour

type Record struct {
	NodeID      int    `json:"node_id,omitempty"`
	UserID      int    `json:"user_id"`
	ConnectedAt int64  `json:"connected_at"`
	Destination string `json:"destination"`
	Port        uint16 `json:"port"`
	RuleID      int    `json:"rule_id,omitempty"`
	Network     string `json:"network,omitempty"`
}

type Batch struct {
	ID      string   `json:"batch_id"`
	Records []Record `json:"records"`
	sealed  bool
}

type savedState struct {
	Version int      `json:"version"`
	Pending *Batch   `json:"pending,omitempty"`
	Queue   []*Batch `json:"queue,omitempty"`
}

type Recorder struct {
	// 创建后不再改变；中转出站可为单条记录指定实际落地。
	NodeID   int
	enabled  atomic.Bool
	dropped  atomic.Uint64
	mu       sync.Mutex
	queue    []*Batch
	pending  *Batch
	count    int
	revision uint64
	cache    nlog.BatchCache
}

func (r *Recorder) Enabled() bool { return r != nil && r.enabled.Load() }

func (r *Recorder) Enable(enabled bool) {
	if r != nil {
		r.enabled.Store(enabled)
	}
}

func (r *Recorder) Dropped() uint64 {
	if r == nil {
		return 0
	}
	return r.dropped.Swap(0)
}

var hostname = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
var numericAddress = regexp.MustCompile(`^[0-9.]+$`)

func Host(value string) string {
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		return ip.Unmap().String()
	}
	// 不从 URL 提取主机，避免把路径、查询参数或凭据带入记录。
	value, err := idna.Lookup.ToASCII(strings.TrimSuffix(value, "."))
	value = strings.ToLower(value)
	if err != nil || len(value) > 253 || !hostname.MatchString(value) || numericAddress.MatchString(value) {
		return ""
	}
	return value
}

func (r *Recorder) AddBlock(user, rule int, domain, address string, port uint16, network string) {
	if !r.Enabled() || rule <= 0 || user < 0 || port == 0 || (network != "tcp" && network != "udp") {
		return
	}
	host := Host(domain)
	if host == "" {
		host = Host(address)
	}
	if host == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled.Load() {
		return
	}
	if r.count >= MaxRecords {
		r.dropped.Add(1)
		return
	}
	var batch *Batch
	if len(r.queue) > 0 {
		batch = r.queue[len(r.queue)-1]
	}
	if batch == nil || batch.sealed || len(batch.Records) >= MaxBatch {
		id, err := nlog.NewBatchID()
		if err != nil {
			r.dropped.Add(1)
			return
		}
		batch = &Batch{ID: id}
		r.queue = append(r.queue, batch)
	}
	batch.Records = append(batch.Records, Record{
		NodeID: r.NodeID, UserID: user, ConnectedAt: time.Now().Unix(),
		Destination: host, Port: port, RuleID: rule, Network: network,
	})
	r.count++
	r.revision++
}

// 明确停用访问记录后不再补报旧队列；持久化入口会同步移除空缓存。
// Next 返回固定批次；确认前重复调用得到同一编号和内容，新连接进入另一队列。
func (r *Recorder) Next() (*Batch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := time.Now().Add(-Retention).Unix()
	if r.pending != nil {
		fresh := false
		for _, record := range r.pending.Records {
			if record.ConnectedAt >= cutoff {
				fresh = true
				break
			}
		}
		if fresh {
			return r.pending, nil
		}
		r.count -= len(r.pending.Records)
		r.pending = nil
		r.revision++
	}
	valid := r.queue[:0]
	for _, batch := range r.queue {
		fresh := false
		for _, record := range batch.Records {
			if record.ConnectedAt >= cutoff {
				fresh = true
				break
			}
		}
		if fresh {
			valid = append(valid, batch)
		} else {
			r.count -= len(batch.Records)
			r.revision++
		}
	}
	r.queue = valid
	if len(r.queue) == 0 {
		return nil, nil
	}
	r.pending = r.queue[0]
	r.pending.sealed = true
	r.queue = r.queue[1:]
	r.revision++
	return r.pending, nil
}

func (r *Recorder) Ack(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pending != nil && r.pending.ID == id {
		r.count -= len(r.pending.Records)
		r.pending = nil
		r.revision++
	}
}

// Save 只由上报协程调用。连接回调不做磁盘 I/O；正常退出会再保存一次。
func (r *Recorder) Save(path string) error {
	_, err := r.Checkpoint(path)
	return err
}

func accessCacheOptions(path string) nlog.BatchCacheOptions {
	return nlog.BatchCacheOptions{
		Path:            path,
		MaxPlainBytes:   16 << 20,
		TempPattern:     ".access-log-*",
		RemoveWhenEmpty: true,
	}
}

// Checkpoint 一次保存所有已封口的批次，返回这次可安全发送的批次数。
// 新连接创建新批次；中途退出时可以重发整份快照，面板按固定编号去重。
func (r *Recorder) Checkpoint(path string) (int, error) {
	var count int
	err := r.cache.Save(accessCacheOptions(path), func(canSkip bool, savedRevision uint64) (uint64, bool, bool, any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		sealedAny := false
		for _, batch := range r.queue {
			if !batch.sealed {
				batch.sealed = true
				sealedAny = true
			}
		}
		if sealedAny {
			r.revision++
		}
		count = len(r.queue)
		if r.pending != nil {
			count++
		}
		empty := r.pending == nil && len(r.queue) == 0
		if canSkip && r.revision == savedRevision {
			return r.revision, true, empty, nil
		}
		return r.revision, false, empty, savedState{
			Version: 1,
			Pending: r.pending,
			Queue:   append([]*Batch(nil), r.queue...),
		}
	})
	return count, err
}

func (r *Recorder) Restore(path string) error {
	var state savedState
	found, err := r.cache.Restore(accessCacheOptions(path), &state)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	count := 0
	batches := append([]*Batch(nil), state.Queue...)
	if state.Pending != nil {
		batches = append(batches, state.Pending)
	}
	if state.Version != 1 || len(batches) > MaxRecords {
		return errors.New("访问记录缓存版本或数量无效")
	}
	validate := func(records []Record) error {
		for _, record := range records {
			block := record.RuleID > 0 && (record.Network == "tcp" || record.Network == "udp")
			if record.NodeID < 0 || record.UserID < 0 || !block || record.Port == 0 || record.ConnectedAt <= 0 || record.ConnectedAt > time.Now().Add(5*time.Minute).Unix() || Host(record.Destination) != record.Destination {
				return fmt.Errorf("访问记录缓存包含无效记录")
			}
		}
		return nil
	}
	seen := make(map[string]bool)
	for _, batch := range batches {
		if batch == nil || !nlog.ValidBatchID(batch.ID) || seen[batch.ID] || len(batch.Records) == 0 || len(batch.Records) > MaxBatch {
			return errors.New("访问记录缓存批次无效")
		}
		seen[batch.ID] = true
		count += len(batch.Records)
		batch.sealed = true
		if err = validate(batch.Records); err != nil {
			return err
		}
	}
	if count > MaxRecords {
		return errors.New("访问记录缓存数量无效")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queue, r.pending = state.Queue, state.Pending
	r.count = count
	r.revision++
	return nil
}
