package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/privacy/privacytest"
)

func TestPendingTrafficRecoversAfterConfirmedClear(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			dir := t.TempDir()
			privacytest.Bind(t, dir)
			cfg := pendingTestConfig(dir, 7)
			store := newPendingReportStore(cfg)
			pending := pendingTraffic{Direct: map[int][2]int64{1: {20, 40}}}
			if err := store.save(nil, pending, pendingRates{}); err != nil {
				t.Fatal(err)
			}
			if err := store.save(nil, pendingTraffic{}, pendingRates{}); err != nil {
				t.Fatal(err)
			}
			if legacy {
				store.saved = true // 旧版清空检查点后仍写入增量。
				store.lastState = pendingReportFile{Version: pendingReportVersion, Identity: store.identity}
			}
			if err := store.save(nil, pending, pendingRates{}); err != nil {
				t.Fatal(err)
			}
			var recovered *pendingReportStore
			for range 2 {
				recovered = newPendingReportStore(cfg)
				_, restored, _, err := recovered.load()
				if err != nil || restored.Direct[1] != pending.Direct[1] {
					t.Fatalf("重启后丢失未确认流量: %v, %v", restored, err)
				}
				if _, statErr := os.Stat(recovered.path + ".journal"); !os.IsNotExist(statErr) {
					t.Fatalf("重放恢复后应清理增量日志目录, err=%v", statErr)
				}
				if !recovered.saved {
					t.Fatal("重放恢复后未标记已保存状态")
				}
			}
			if err := recovered.compact(); err != nil {
				t.Fatalf("重放恢复后停机压缩失败: %v", err)
			}
			if _, statErr := os.Stat(recovered.path); statErr != nil {
				t.Fatalf("停机压缩后检查点缺失: %v", statErr)
			}
			if err := recovered.save(nil, pendingTraffic{}, pendingRates{}); err != nil {
				t.Fatalf("确认清空失败: %v", err)
			}
			if _, statErr := os.Stat(recovered.path); !os.IsNotExist(statErr) {
				t.Fatalf("确认清空后仍残留检查点文件: %v", statErr)
			}
		})
	}
}

func TestJournalOnlyBatchRecoveryInitializesCacheAndCleansUpOnAck(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	cfg := pendingTestConfig(dir, 7)
	writer := newPendingReportStore(cfg)
	// Simulate journal-only state on disk without a base checkpoint file.
	writer.saved = true
	writer.lastState = pendingReportFile{Version: pendingReportVersion, Identity: writer.identity}
	batch := &pendingBatch{
		ID:             "journal-only-batch",
		pendingTraffic: pendingTraffic{Direct: map[int][2]int64{1: {100, 200}}},
	}
	pending := pendingTraffic{Direct: map[int][2]int64{2: {30, 40}}}
	if err := writer.save(batch, pending, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(writer.path); !os.IsNotExist(err) {
		t.Fatal("前置条件错误：不应存在主检查点")
	}

	recovered := newPendingReportStore(cfg)
	gotBatch, gotPending, _, err := recovered.load()
	if err != nil {
		t.Fatal(err)
	}
	if gotBatch == nil || gotBatch.ID != batch.ID || gotBatch.Direct[1] != [2]int64{100, 200} || gotPending.Direct[2] != [2]int64{30, 40} {
		t.Fatalf("仅凭日志恢复内容不匹配: batch=%+v pending=%+v", gotBatch, gotPending)
	}
	if _, err := os.Stat(recovered.path + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("仅凭日志恢复后未删除 .journal 目录: %v", err)
	}
	if !recovered.saved || recovered.batchCache.value == nil || recovered.batchCache.value.ID != batch.ID {
		t.Fatal("仅凭日志恢复后未同步已保存状态或批次缓存")
	}
	// Saving identical state must hit lastHash fast path without creating a new journal.
	if err := recovered.save(gotBatch, gotPending, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(recovered.path + ".journal"); !os.IsNotExist(err) {
		t.Fatal("状态未变化却创建了新的增量日志")
	}
	// Acknowledging everything must remove the checkpoint from disk.
	if err := recovered.save(nil, pendingTraffic{}, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(recovered.path); !os.IsNotExist(err) {
		t.Fatal("队列清空后未删除检查点文件")
	}
}

func TestIncrementalTrafficJournalRecoversAcrossCompactionAndBatchMoves(t *testing.T) {
	dir := t.TempDir()
	privacytest.Bind(t, dir)
	store := newPendingReportStore(pendingTestConfig(dir, 7))
	pending := pendingTraffic{Direct: make(map[int][2]int64), Relay: map[int][2]int64{10: {1, 2}}, RelayUser: map[int]map[int][2]int64{1: {10: {1, 2}}}}
	for id := 1; id <= 10000; id++ {
		pending.Direct[id] = [2]int64{int64(id), int64(id)}
	}
	if err := store.save(nil, pending, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	baseline, err := os.Stat(store.path)
	if err != nil {
		t.Fatal(err)
	}
	for sequence := 1; sequence <= 140; sequence++ {
		pending.Direct[1] = [2]int64{int64(sequence + 1), 1}
		pending.Relay[10] = [2]int64{int64(sequence + 1), 2}
		pending.RelayUser[1][10] = [2]int64{int64(sequence + 1), 2}
		if err := store.save(nil, pending, pendingRates{}); err != nil {
			t.Fatal(err)
		}
		restarted := newPendingReportStore(pendingTestConfig(dir, 7))
		_, restored, _, err := restarted.load()
		if err != nil || restored.Direct[1] != pending.Direct[1] || restored.RelayUser[1][10] != pending.RelayUser[1][10] {
			t.Fatalf("增量恢复失败: %v", err)
		}
		store = restarted
	}
	entries, err := os.ReadDir(store.path + ".journal")
	if err != nil || len(entries) > 128 {
		t.Fatalf("检查点未限制日志数量: %v", err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(store.path+".journal", entry.Name()))
		if err != nil || !privacy.IsEncrypted(data) || int64(len(data)) >= baseline.Size()/10 {
			t.Fatal("增量仍完整落盘或没有加密")
		}
	}
	batch := &pendingBatch{ID: "confirmed-batch", pendingTraffic: pending}
	if err := store.save(batch, pendingTraffic{}, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	restarted := newPendingReportStore(pendingTestConfig(dir, 7))
	got, rest, _, err := restarted.load()
	if err != nil || got == nil || got.ID != batch.ID || !rest.empty() || len(got.Direct) != 10000 {
		t.Fatalf("批次移动恢复错误: %v", err)
	}
	if err := restarted.save(nil, pendingTraffic{}, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	if files := pendingFiles(t, dir); len(files) != 0 {
		t.Fatalf("完成后遗留文件: %v", files)
	}
}

func TestUnchangedTrafficSkipsDiskAndCorruptJournalIsRetained(t *testing.T) {
	dir := t.TempDir()
	store := newPendingReportStore(pendingTestConfig(dir, 7))
	pending := pendingTraffic{Direct: map[int][2]int64{1: {1, 2}}}
	if err := store.save(nil, pending, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(store.path)
	for range 10 {
		if err := store.save(nil, pending, pendingRates{}); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := os.Stat(store.path)
	if !os.SameFile(before, after) {
		t.Fatal("未变化内容仍被替换")
	}
	pending.Direct[1] = [2]int64{2, 3}
	if err := store.save(nil, pending, pendingRates{}); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(store.path+".journal", fmt.Sprintf("%020d.json", store.journalSeq))
	if err := os.WriteFile(journal, []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := newPendingReportStore(pendingTestConfig(dir, 7)).load(); err == nil {
		t.Fatal("损坏日志被静默忽略")
	}
	if _, err := os.Stat(journal); err != nil {
		t.Fatal("损坏记录未保留")
	}
}

func BenchmarkPendingJournalSingleUserChange(b *testing.B) {
	store := newPendingReportStore(pendingTestConfig(b.TempDir(), 7))
	pending := pendingTraffic{Direct: make(map[int][2]int64)}
	for id := 1; id <= 10000; id++ {
		pending.Direct[id] = [2]int64{1, 1}
	}
	if err := store.save(nil, pending, pendingRates{}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for sequence := range b.N {
		pending.Direct[1] = [2]int64{int64(sequence + 2), 1}
		if err := store.save(nil, pending, pendingRates{}); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	var checkpoint pendingReportFile
	data, _ := privacy.ReadFile(store.path)
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		b.Fatal(err)
	}
}
