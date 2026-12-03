package service

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
)

// Batches are immutable after creation. Retain one private copy and digest per
// queue slot so a slow acknowledgement never re-encodes the batch every tick.
type pendingBatchCache struct {
	source *pendingBatch
	value  *pendingBatch
	hash   [32]byte
}

func (c *pendingBatchCache) freeze(batch *pendingBatch) error {
	if c.source == batch {
		return nil
	}
	if batch == nil {
		*c = pendingBatchCache{}
		return nil
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	// Decode once to also detach nested event snapshots from the source.
	var frozen pendingBatch
	if err := json.Unmarshal(raw, &frozen); err != nil {
		return err
	}
	*c = pendingBatchCache{source: batch, value: &frozen, hash: sha256.Sum256(raw)}
	return nil
}

func clonePendingTraffic(traffic pendingTraffic) pendingTraffic {
	copy := pendingTraffic{Scoped: traffic.Scoped, Direct: cloneTraffic(traffic.Direct), Entry: cloneTraffic(traffic.Entry), Traffic: cloneTraffic(traffic.Traffic), Relay: cloneTraffic(traffic.Relay)}
	if len(traffic.RelayUser) > 0 {
		copy.RelayUser = make(map[int]map[int][2]int64, len(traffic.RelayUser))
		for uid, nodes := range traffic.RelayUser {
			copy.RelayUser[uid] = cloneTraffic(nodes)
		}
	}
	return copy
}

// 每条记录带不同类别和完整身份后计算摘要，再无序合并。
// 只有检查点需要编码完整待上报流量；增量保存不再每秒编码整份 JSON。
func pendingStateHash(state pendingReportFile, batch, deferred [32]byte) [32]byte {
	header := append([]byte(state.Identity+"\x00"), batch[:]...)
	header = append(header, deferred[:]...)
	if state.Pending.Scoped {
		header = append(header, 1)
	}
	hash := sha256.Sum256(header)
	add := func(kind byte, uid, node int, value [2]int64) {
		var row [33]byte
		row[0] = kind
		binary.LittleEndian.PutUint64(row[1:9], uint64(uid))
		binary.LittleEndian.PutUint64(row[9:17], uint64(node))
		binary.LittleEndian.PutUint64(row[17:25], uint64(value[0]))
		binary.LittleEndian.PutUint64(row[25:33], uint64(value[1]))
		digest := sha256.Sum256(row[:])
		for i := range hash {
			hash[i] ^= digest[i]
		}
	}
	for id, value := range state.Pending.Traffic {
		add(1, id, 0, value)
	}
	for id, value := range state.Pending.Direct {
		add(4, id, 0, value)
	}
	for id, value := range state.Pending.Entry {
		add(5, id, 0, value)
	}
	for id, value := range state.Pending.Relay {
		add(2, 0, id, value)
	}
	for uid, nodes := range state.Pending.RelayUser {
		for id, value := range nodes {
			add(3, uid, id, value)
		}
	}
	return hash
}
