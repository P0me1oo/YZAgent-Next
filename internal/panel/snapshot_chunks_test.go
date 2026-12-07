package panel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/gorilla/websocket"
)

func snapshotFixture(data []byte, id string, node int) (snapshotManifest, []snapshotChunk) {
	digest := sha256.Sum256(data)
	manifest := snapshotManifest{ID: id, SHA256: fmt.Sprintf("%x", digest), Bytes: len(data), Chunks: (len(data) + snapshotChunkSize - 1) / snapshotChunkSize}
	control := json.RawMessage(fmt.Sprintf(`{"epoch":"test-epoch","sequence":9007199254740993,"node_id":%d,"config":{"protocol":"vless","server_port":443},"users":[]}`, node))
	chunks := make([]snapshotChunk, manifest.Chunks)
	for i := range chunks {
		chunks[i] = snapshotChunk{snapshotManifest: manifest, Index: i, Chunk: string(data[i*snapshotChunkSize : min(len(data), (i+1)*snapshotChunkSize)])}
		if i == 0 {
			chunks[i].Control = control
		}
	}
	return manifest, chunks
}

func TestSnapshotAssemblerInterleavingIsAtomic(t *testing.T) {
	data := []byte(`[{"id":1,"uuid":"test","unused":"` + strings.Repeat("x", snapshotChunkSize) + `"}]`)
	_, left := snapshotFixture(data, "left", 1)
	_, right := snapshotFixture(data, "right", 2)
	a := &snapshotAssembler{}
	now := time.Now()
	for _, chunk := range []snapshotChunk{left[0], right[0]} {
		control, users, err := a.accept(chunk, now)
		if err != nil || control != nil || users != nil {
			t.Fatal("partial snapshot exposed", err)
		}
	}
	for _, chunk := range []snapshotChunk{right[1], left[1]} {
		control, users, err := a.accept(chunk, now)
		if err != nil || control == nil || !bytes.Equal(data, users) {
			t.Fatal(err)
		}
	}
	if a.reserved != 0 || a.controlReserved != 0 || len(a.pending) != 0 {
		t.Fatal("finished snapshot retained memory")
	}
}

func TestSnapshotAssemblerRejectsRepeatedCompletedSnapshot(t *testing.T) {
	_, chunks := snapshotFixture([]byte(`[{"id":1}]`), "complete", 1)
	a := &snapshotAssembler{}
	if _, _, err := a.accept(chunks[0], time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.accept(chunks[0], time.Now()); err == nil {
		t.Fatal("completed snapshot replayed")
	}
}

func TestSnapshotAssemblerRejectsMalformedSequences(t *testing.T) {
	data := []byte(`[{"id":1,"unused":"` + strings.Repeat("x", snapshotChunkSize) + `"}]`)
	for _, name := range []string{"out-of-order", "duplicate", "digest", "mixed", "expired", "budget", "control-budget", "wrong-size"} {
		t.Run(name, func(t *testing.T) {
			_, chunks := snapshotFixture(data, "one", 1)
			a := &snapshotAssembler{}
			now := time.Now()
			if name == "out-of-order" {
				if _, _, err := a.accept(chunks[1], now); err == nil {
					t.Fatal("accepted later chunk first")
				}
				return
			}
			if name == "digest" {
				chunks[0].SHA256 = strings.Repeat("a", 64)
				chunks[1].SHA256 = chunks[0].SHA256
			}
			if name == "budget" {
				a.reserved = snapshotMaxBytes
				if _, _, err := a.accept(chunks[0], now); err == nil {
					t.Fatal("memory budget exceeded")
				}
				return
			}
			if name == "control-budget" {
				a.controlReserved = snapshotMaxControl
				if _, _, err := a.accept(chunks[0], now); err == nil {
					t.Fatal("control memory budget exceeded")
				}
				return
			}
			if _, _, err := a.accept(chunks[0], now); err != nil {
				t.Fatal(err)
			}
			next := chunks[1]
			switch name {
			case "duplicate":
				next = chunks[0]
			case "mixed":
				next.SHA256 = strings.Repeat("b", 64)
			case "expired":
				now = now.Add(snapshotTTL)
			case "wrong-size":
				next.Chunk = next.Chunk[:len(next.Chunk)-1]
			}
			if _, _, err := a.accept(next, now); err == nil {
				t.Fatal("malformed chunk accepted")
			}
			if name == "expired" && (len(a.pending) != 0 || a.reserved != 0 || a.controlReserved != 0) {
				t.Fatal("expired snapshot retained memory")
			}
		})
	}
}

func TestChunkedHTTPBeyondLegacyResponseLimit(t *testing.T) {
	data := []byte(`[{"id":7,"uuid":"dedicated-test","unused":"` + strings.Repeat("x", (32<<20)+1) + `"}]`)
	manifest, chunks := snapshotFixture(data, "http-test", 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-YZ-Snapshot-Chunks") != "1" || r.Header.Get("X-YZ-Machine-ID") != "2" || r.Header.Get("X-YZ-Node-ID") != "3" || r.Header.Get("Authorization") != "Bearer test-only" || r.URL.Query().Get("token") != "" {
			t.Error("missing capability or per-node authentication")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/api/v2/server/realtime/sync" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"control": map[string]any{"epoch": "test-epoch", "sequence": uint64(9007199254740993), "node_id": 3, "config": map[string]any{"protocol": "vless"}, "users": []any{}, "users_snapshot": manifest}}})
			return
		}
		index, err := strconv.Atoi(r.URL.Query().Get("index"))
		if r.URL.Path != "/api/v2/server/snapshot/chunk" || r.URL.Query().Get("id") != manifest.ID || err != nil || index < 0 || index >= len(chunks) {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": manifest.ID, "index": index, "data": chunks[index].Chunk})
	}))
	defer server.Close()
	client := NewClient(config.PanelConfig{URL: server.URL, MachineID: 2, NodeID: 3, Token: "test-only"})
	state, err := client.GetControlState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Control.Users) != 1 || state.Control.Users[0].ID != 7 || state.Control.Sequence != 9007199254740993 {
		t.Fatal("snapshot decoding lost user or sequence")
	}
}

func TestChunkedWSSnapshotBeyondMessageLimit(t *testing.T) {
	data := []byte(`[{"id":1,"uuid":"dedicated-test","unused":"` + strings.Repeat("x", (10<<20)+1) + `"}]`)
	_, chunks := snapshotFixture(data, "ws-test", 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("snapshot_chunks") != "1" {
			t.Error("missing capability")
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
		for _, chunk := range chunks {
			raw, _ := json.Marshal(chunk)
			if conn.WriteJSON(wsMessage{Event: "sync.snapshot.chunk", Data: raw}) != nil {
				return
			}
		}
		_ = conn.WriteJSON(wsMessage{Event: "sync.ready"})
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	events := make(chan WSEvent, 2)
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http"), "test", WSClientConfig{MachineID: 1}, func(e WSEvent) { events <- e }, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ws.connect(ctx) }()
	select {
	case event := <-events:
		if event.Type != WSEventSyncSnapshot || len(event.Users) != 1 || event.Users[0].ID != 1 || event.Version.Sequence != 9007199254740993 {
			t.Fatal("invalid assembled event")
		}
	case err := <-done:
		t.Fatal("connection ended before snapshot", err)
	case <-time.After(10 * time.Second):
		t.Fatal("missing assembled event")
	}
	cancel()
	<-done
	if len(events) != 0 {
		t.Fatal("partial or duplicate snapshot emitted")
	}
}

func TestWSReconnectCannotCompleteOldSnapshot(t *testing.T) {
	data := []byte(`[{"id":1,"unused":"` + strings.Repeat("x", snapshotChunkSize) + `"}]`)
	_, chunks := snapshotFixture(data, "old", 1)
	var connections atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
		index := int(connections.Add(1)) - 1
		if index > 1 {
			return
		}
		raw, _ := json.Marshal(chunks[index])
		_ = conn.WriteJSON(wsMessage{Event: "sync.snapshot.chunk", Data: raw})
	}))
	defer server.Close()
	events := 0
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http"), "test", WSClientConfig{MachineID: 1}, func(WSEvent) { events++ }, nil)
	for range 2 {
		if err := ws.connect(t.Context()); err == nil {
			t.Fatal("partial snapshot connection unexpectedly succeeded")
		}
	}
	if events != 0 {
		t.Fatal("reconnect joined old partial data")
	}
}

func TestChunkedHTTPRejectsWrongIdentityAndDigestWithoutPartialUsers(t *testing.T) {
	for _, wrongID := range []bool{false, true} {
		t.Run(map[bool]string{false: "digest", true: "identity"}[wrongID], func(t *testing.T) {
			manifest, chunks := snapshotFixture([]byte(`[{"id":7}]`), "expected", 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id, body := manifest.ID, []byte(chunks[0].Chunk)
				if wrongID {
					id = "other"
				} else {
					body[len(body)-3] = '8'
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "index": 0, "data": string(body)})
			}))
			defer server.Close()
			client := NewClient(config.PanelConfig{URL: server.URL, NodeID: 1})
			users, err := client.fetchSnapshotUsers(t.Context(), manifest)
			if err == nil || users != nil {
				t.Fatal("unverified users returned", users, err)
			}
		})
	}
}

func TestChunkedHTTPSharedBudgetWaitCanBeCancelled(t *testing.T) {
	client := NewClient(config.PanelConfig{})
	node := client.ForNode(1)
	for range cap(client.snapshotSlots) {
		client.snapshotSlots <- struct{}{}
	}
	defer func() {
		for range cap(client.snapshotSlots) {
			<-client.snapshotSlots
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	manifest, _ := snapshotFixture([]byte(`[]`), "cancelled", 1)
	if _, err := node.fetchSnapshotUsers(ctx, manifest); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestWSSnapshotDecodeDoesNotBlockHeartbeatPong(t *testing.T) {
	blockHandler := make(chan struct{})
	handlerEntered := make(chan struct{})
	pongReceived := make(chan struct{})
	upgrader := websocket.Upgrader{EnableCompression: true}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
		snapshotPayload := json.RawMessage(`{"epoch":"e1","sequence":1,"node_id":1,"config":{"protocol":"vless","server_port":443},"users":[{"id":1,"uuid":"u1"}]}`)
		_ = conn.WriteJSON(wsMessage{Event: WSEventSyncSnapshot, Data: snapshotPayload})
		<-handlerEntered
		_ = conn.WriteJSON(wsMessage{Event: "ping"})
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Event == "pong" {
				close(pongReceived)
				return
			}
		}
	}))
	defer server.Close()

	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http"), "test", WSClientConfig{MachineID: 1}, func(e WSEvent) {
		if e.Type == WSEventSyncSnapshot {
			close(handlerEntered)
			<-blockHandler
		}
	}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ws.connect(ctx) }()

	select {
	case <-pongReceived:
	case <-time.After(2 * time.Second):
		close(blockHandler)
		t.Fatal("WS reader blocked on snapshot callback instead of replying pong")
	}
	close(blockHandler)
	cancel()
	<-done
}

func TestSnapshotAssemblerReplacesPendingNodeSnapshotAndReclaimsBudget(t *testing.T) {
	oldData := []byte(`[{"id":1,"unused":"` + strings.Repeat("a", snapshotChunkSize) + `"}]`)
	newData := []byte(`[{"id":2,"unused":"` + strings.Repeat("b", snapshotChunkSize) + `"}]`)
	otherData := []byte(`[{"id":3,"unused":"` + strings.Repeat("c", snapshotChunkSize) + `"}]`)
	_, oldChunks := snapshotFixture(oldData, "round-1", 1)
	_, newChunks := snapshotFixture(newData, "round-2", 1)
	_, otherChunks := snapshotFixture(otherData, "other-node", 2)

	a := &snapshotAssembler{}
	now := time.Now()
	if _, _, err := a.accept(oldChunks[0], now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.accept(otherChunks[0], now); err != nil {
		t.Fatal(err)
	}
	// Occupy remaining budget so round-2 only fits if round-1's reservation is reclaimed first.
	extra := snapshotMaxBytes - a.reserved
	a.reserved += extra
	extraControl := snapshotMaxControl - a.controlReserved
	a.controlReserved += extraControl

	if control, users, err := a.accept(newChunks[0], now); err != nil || control != nil || users != nil {
		t.Fatalf("expected new first chunk to replace old pending snapshot: err=%v", err)
	}
	a.reserved -= extra
	a.controlReserved -= extraControl
	if a.reserved != len(newData)+len(otherData) || a.controlReserved != len(newChunks[0].Control)+len(otherChunks[0].Control) {
		t.Fatalf("unexpected reserved memory after replacement: bytes=%d control=%d", a.reserved, a.controlReserved)
	}
	if _, _, err := a.accept(oldChunks[1], now); err == nil {
		t.Fatal("stale chunk from evicted round should be rejected")
	}
	control, users, err := a.accept(newChunks[1], now)
	if err != nil || control == nil || !bytes.Equal(users, newData) {
		t.Fatalf("new round failed to assemble: err=%v", err)
	}
	control, users, err = a.accept(otherChunks[1], now)
	if err != nil || control == nil || !bytes.Equal(users, otherData) {
		t.Fatalf("other node pending snapshot affected by replacement: err=%v", err)
	}
	if a.reserved != 0 || a.controlReserved != 0 || len(a.pending) != 0 {
		t.Fatalf("memory leaked after completion: reserved=%d control=%d pending=%d", a.reserved, a.controlReserved, len(a.pending))
	}
}

func TestWSSnapshotReplacementAndExpiryKeepSharedSocketAlive(t *testing.T) {
	round1Data := []byte(`[{"id":1,"uuid":"u1","unused":"` + strings.Repeat("a", snapshotChunkSize) + `"}]`)
	round2Data := []byte(`[{"id":2,"uuid":"u2","unused":"` + strings.Repeat("b", snapshotChunkSize) + `"}]`)
	node2Data := []byte(`[{"id":20,"uuid":"u20","unused":"` + strings.Repeat("c", snapshotChunkSize) + `"}]`)
	node3Data := []byte(`[{"id":30,"uuid":"u30","unused":"` + strings.Repeat("d", snapshotChunkSize) + `"}]`)
	_, round1 := snapshotFixture(round1Data, "ws-r1", 1)
	_, round2 := snapshotFixture(round2Data, "ws-r2", 1)
	_, round3 := snapshotFixture(round1Data, "ws-r3", 1)
	_, node2Chunks := snapshotFixture(node2Data, "ws-n2", 2)
	_, node3Chunks := snapshotFixture(node3Data, "ws-n3", 3)

	pongCh := make(chan struct{}, 2)
	sendExpire := make(chan struct{})
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		writeChunk := func(c snapshotChunk) bool {
			raw, _ := json.Marshal(c)
			return conn.WriteJSON(wsMessage{Event: "sync.snapshot.chunk", Data: raw}) == nil
		}
		_ = conn.WriteJSON(wsMessage{Event: "auth.success"})
		_ = conn.WriteJSON(wsMessage{Event: "sync.ready"})
		// Node 1 starts round 1; node 2 starts its own chunked transfer.
		if !writeChunk(round1[0]) || !writeChunk(node2Chunks[0]) {
			return
		}
		// Panel aborts round 1 for node 1 and sends round 2 from chunk 0.
		if !writeChunk(round2[0]) || !writeChunk(round2[1]) {
			return
		}
		// Node 1 starts round 3, then panel switches to an inline full snapshot; node 2 finishes its chunks.
		if !writeChunk(round3[0]) {
			return
		}
		inline := json.RawMessage(`{"epoch":"test-epoch","sequence":9007199254740994,"node_id":1,"config":{"protocol":"vless","server_port":443},"users":[{"id":9,"uuid":"inline"}]}`)
		if conn.WriteJSON(wsMessage{Event: WSEventSyncSnapshot, Data: inline}) != nil || !writeChunk(node2Chunks[1]) {
			return
		}
		// Node 3 starts a chunked transfer and is disabled before completion.
		if !writeChunk(node3Chunks[0]) {
			return
		}
		<-sendExpire
		if conn.WriteJSON(wsMessage{Event: "ping"}) != nil {
			return
		}
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Event == "pong" {
				select {
				case pongCh <- struct{}{}:
				default:
				}
			}
		}
	}))
	defer server.Close()

	events := make(chan WSEvent, 8)
	var offsetNanos atomic.Int64
	baseNow := time.Now()
	ws := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http"), "test", WSClientConfig{MachineID: 1}, func(e WSEvent) {
		events <- e
	}, nil)
	ws.now = func() time.Time {
		return baseNow.Add(time.Duration(offsetNanos.Load()))
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ws.connect(ctx) }()

	awaitEvent := func() WSEvent {
		t.Helper()
		select {
		case e := <-events:
			return e
		case err := <-done:
			t.Fatalf("shared websocket unexpectedly disconnected: %v", err)
			return WSEvent{}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for ws event")
			return WSEvent{}
		}
	}

	if got := awaitEvent(); got.Type != WSEventSyncSnapshot || got.NodeID != 1 || len(got.Users) != 1 || got.Users[0].ID != 2 {
		t.Fatalf("unexpected node 1 chunk replacement event: %+v", got)
	}
	if got := awaitEvent(); got.Type != WSEventSyncSnapshot || got.NodeID != 1 || len(got.Users) != 1 || got.Users[0].ID != 9 {
		t.Fatalf("unexpected node 1 inline replacement event: %+v", got)
	}
	if got := awaitEvent(); got.Type != WSEventSyncSnapshot || got.NodeID != 2 || len(got.Users) != 1 || got.Users[0].ID != 20 {
		t.Fatalf("unexpected node 2 assembled event: %+v", got)
	}

	// Ensure node3Chunks[0] has been read before advancing the assembler clock past snapshotTTL.
	time.Sleep(50 * time.Millisecond)
	offsetNanos.Store(int64(snapshotTTL + time.Second))
	close(sendExpire)

	if got := awaitEvent(); got.Type != WSEventSyncSnapshotResync || got.NodeID != 3 {
		t.Fatalf("expected single-node resync for expired node 3, got %+v", got)
	}
	select {
	case <-pongCh:
	case err := <-done:
		t.Fatalf("shared websocket disconnected after single-node expiry: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("expected pong on healthy shared websocket after expiry")
	}
	if !ws.IsConnected() {
		t.Fatal("expected shared websocket to remain connected")
	}
	cancel()
	<-done
}
