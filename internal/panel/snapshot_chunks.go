package panel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

const (
	snapshotChunkSize  = 512 << 10
	snapshotMaxBytes   = 128 << 20
	snapshotMaxControl = 4 << 20
	snapshotTTL        = 120 * time.Second
	snapshotMaxPending = 256
)

type snapshotManifest struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	Chunks int    `json:"chunks"`
}

func (m snapshotManifest) validate() error {
	if len(m.ID) == 0 || len(m.ID) > 128 || m.Bytes <= 0 || m.Bytes > snapshotMaxBytes || m.Chunks != (m.Bytes+snapshotChunkSize-1)/snapshotChunkSize {
		return errors.New("invalid chunked snapshot metadata")
	}
	if digest, err := hex.DecodeString(m.SHA256); err != nil || len(digest) != sha256.Size {
		return errors.New("invalid chunked snapshot digest")
	}
	return nil
}

func (m snapshotManifest) chunkBytes(index int) int {
	if index < 0 || index >= m.Chunks {
		return 0
	}
	return min(snapshotChunkSize, m.Bytes-index*snapshotChunkSize)
}

func (m snapshotManifest) verify(data []byte) error {
	if len(data) != m.Bytes {
		return errors.New("incomplete chunked snapshot")
	}
	digest := sha256.Sum256(data)
	expected, _ := hex.DecodeString(m.SHA256)
	if !bytes.Equal(digest[:], expected) {
		return errors.New("chunked snapshot digest mismatch")
	}
	return nil
}

type snapshotChunk struct {
	snapshotManifest
	Index   int             `json:"index"`
	Chunk   string          `json:"chunk"`
	Control json.RawMessage `json:"control,omitempty"`
}

type pendingSnapshot struct {
	manifest snapshotManifest
	control  json.RawMessage
	users    []byte
	next     int
	nodeID   int
	deadline time.Time
}

// The WebSocket reader owns this assembler. A fresh instance is created for
// each connection so no reconnect can complete an older partial snapshot.
type snapshotAssembler struct {
	pending         map[string]*pendingSnapshot
	completed       map[string]time.Time
	reserved        int
	controlReserved int
}

func (a *snapshotAssembler) evictNode(nodeID int) {
	if nodeID <= 0 {
		return
	}
	for id, p := range a.pending {
		if p.nodeID == nodeID {
			a.reserved -= p.manifest.Bytes
			a.controlReserved -= len(p.control)
			delete(a.pending, id)
		}
	}
}

func (a *snapshotAssembler) expire(now time.Time) []int {
	for id, deadline := range a.completed {
		if !now.Before(deadline) {
			delete(a.completed, id)
		}
	}
	var expiredNodes []int
	for id, p := range a.pending {
		if !now.Before(p.deadline) {
			a.reserved -= p.manifest.Bytes
			a.controlReserved -= len(p.control)
			delete(a.pending, id)
			if p.nodeID > 0 {
				expiredNodes = append(expiredNodes, p.nodeID)
			}
		}
	}
	if len(expiredNodes) > 1 {
		slices.Sort(expiredNodes)
		expiredNodes = slices.Compact(expiredNodes)
	}
	return expiredNodes
}

func (a *snapshotAssembler) accept(chunk snapshotChunk, now time.Time) (json.RawMessage, []byte, error) {
	_ = a.expire(now)
	if err := chunk.snapshotManifest.validate(); err != nil {
		return nil, nil, err
	}
	if len(chunk.Chunk) != chunk.chunkBytes(chunk.Index) || len(chunk.Chunk) == 0 {
		return nil, nil, errors.New("invalid snapshot chunk size or index")
	}
	if a.pending == nil {
		a.pending = map[string]*pendingSnapshot{}
	}
	if _, seen := a.completed[chunk.ID]; seen {
		return nil, nil, errors.New("snapshot already completed")
	}
	p := a.pending[chunk.ID]
	if p == nil {
		if chunk.Index != 0 || len(chunk.Control) == 0 {
			return nil, nil, errors.New("snapshot must begin with control and first chunk")
		}
		if len(chunk.Control) > snapshotMaxControl {
			return nil, nil, errors.New("chunked snapshot memory budget exceeded")
		}
		var header struct {
			StateVersion
			NodeID int `json:"node_id"`
			Config struct {
				Protocol string `json:"protocol"`
			} `json:"config"`
		}
		if err := json.Unmarshal(chunk.Control, &header); err != nil || header.Epoch == "" || header.NodeID <= 0 || header.Config.Protocol == "" {
			return nil, nil, errors.New("invalid chunked snapshot control")
		}
		a.evictNode(header.NodeID)
		if len(a.pending) >= snapshotMaxPending || chunk.Bytes > snapshotMaxBytes-a.reserved || len(chunk.Control) > snapshotMaxControl-a.controlReserved {
			return nil, nil, errors.New("chunked snapshot memory budget exceeded")
		}
		p = &pendingSnapshot{
			manifest: chunk.snapshotManifest,
			control:  chunk.Control,
			users:    make([]byte, 0, chunk.Bytes),
			nodeID:   header.NodeID,
			deadline: now.Add(snapshotTTL),
		}
		a.pending[chunk.ID] = p
		a.reserved += chunk.Bytes
		a.controlReserved += len(chunk.Control)
	} else if chunk.Index == 0 || len(chunk.Control) != 0 {
		return nil, nil, errors.New("duplicate snapshot control")
	}
	if p.manifest != chunk.snapshotManifest || chunk.Index != p.next {
		return nil, nil, errors.New("mixed, duplicate or out-of-order snapshot chunks")
	}
	p.users = append(p.users, chunk.Chunk...)
	p.next++
	if p.next != p.manifest.Chunks {
		return nil, nil, nil
	}
	delete(a.pending, chunk.ID)
	a.reserved -= p.manifest.Bytes
	a.controlReserved -= len(p.control)
	if err := p.manifest.verify(p.users); err != nil {
		return nil, nil, err
	}
	if a.completed == nil {
		a.completed = map[string]time.Time{}
	}
	if len(a.completed) >= 4096 {
		return nil, nil, errors.New("snapshot completion rate exceeded")
	}
	a.completed[chunk.ID] = now.Add(snapshotTTL)
	return p.control, p.users, nil
}

func decodeSnapshotUsers(data []byte) ([]model.UserSpec, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('[') {
		return nil, errors.New("snapshot users must be an array")
	}
	users := make([]model.UserSpec, 0, min(65536, len(data)/180+1))
	var user model.UserSpec
	var ptr *model.UserSpec
	for decoder.More() {
		user = model.UserSpec{}
		ptr = &user
		if err := decoder.Decode(&ptr); err != nil {
			return nil, err
		}
		if ptr == nil {
			return nil, errors.New("invalid snapshot user")
		}
		users = append(users, user)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing snapshot users data")
	}
	return users, nil
}

func (c *Client) fetchSnapshotUsers(ctx context.Context, manifest snapshotManifest) ([]model.UserSpec, error) {
	if err := manifest.validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, snapshotTTL)
	defer cancel()
	// Node clients share the machine transport and this slot. Concurrent
	// startup must not allocate a separate 128 MiB transfer for every node.
	if c.snapshotSlots != nil {
		select {
		case c.snapshotSlots <- struct{}{}:
			defer func() { <-c.snapshotSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	data := make([]byte, 0, manifest.Bytes)
	for index := 0; index < manifest.Chunks; index++ {
		query := url.Values{"id": {manifest.ID}, "index": {strconv.Itoa(index)}}
		response, err := c.doRequestContext(ctx, http.MethodGet, "/api/v2/server/snapshot/chunk?"+query.Encode(), nil, "")
		if err != nil {
			return nil, err
		}
		var chunk struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
			Data  string `json:"data"`
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			return nil, &RemoteError{Code: response.StatusCode}
		}
		err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&chunk)
		drainAndClose(response.Body)
		if err != nil {
			return nil, fmt.Errorf("decode snapshot chunk: %w", err)
		}
		if chunk.ID != manifest.ID || chunk.Index != index || len(chunk.Data) != manifest.chunkBytes(index) {
			return nil, errors.New("snapshot chunk identity or size mismatch")
		}
		data = append(data, chunk.Data...)
	}
	if err := manifest.verify(data); err != nil {
		return nil, err
	}
	return decodeSnapshotUsers(data)
}

func acceptSnapshotChunk(raw json.RawMessage, assembler *snapshotAssembler, now time.Time) (json.RawMessage, []byte, error) {
	var chunk snapshotChunk
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return nil, nil, err
	}
	return assembler.accept(chunk, now)
}

func decodeAssembledSnapshot(control json.RawMessage, users []byte) (WSEvent, error) {
	var header struct {
		StateVersion
		NodeID int            `json:"node_id"`
		Config model.NodeSpec `json:"config"`
	}
	if err := json.NewDecoder(bytes.NewReader(control)).Decode(&header); err != nil {
		return WSEvent{}, err
	}
	if header.Epoch == "" || header.NodeID <= 0 || header.Config.Protocol == "" {
		return WSEvent{}, errors.New("invalid chunked snapshot control")
	}
	header.Config.PanelManaged = true
	decodedUsers, err := decodeSnapshotUsers(users)
	if err != nil {
		return WSEvent{}, err
	}
	return WSEvent{
		Type:    WSEventSyncSnapshot,
		Version: header.StateVersion,
		NodeID:  header.NodeID,
		Config:  &header.Config,
		Users:   decodedUsers,
	}, nil
}
