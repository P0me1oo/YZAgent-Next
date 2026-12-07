package service

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
)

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
	var frozen pendingBatch
	if err := json.Unmarshal(raw, &frozen); err != nil {
		return err
	}
	*c = pendingBatchCache{source: batch, value: &frozen, hash: sha256.Sum256(raw)}
	return nil
}

func clonePendingTraffic(traffic pendingTraffic) pendingTraffic {
	copied := pendingTraffic{
		Direct: cloneTraffic(traffic.Direct),
		Entry:  cloneTraffic(traffic.Entry),
		Relay:  cloneTraffic(traffic.Relay),
	}
	if len(traffic.RelayUser) > 0 {
		copied.RelayUser = make(map[int]map[int][2]int64, len(traffic.RelayUser))
		for uid, nodes := range traffic.RelayUser {
			copied.RelayUser[uid] = cloneTraffic(nodes)
		}
	}
	return copied
}

func pendingStateHash(state pendingReportFile, batch [32]byte) [32]byte {
	header := append([]byte(state.Identity+"\x00"), batch[:]...)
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
