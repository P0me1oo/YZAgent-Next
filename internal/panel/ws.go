package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/gorilla/websocket"
)

// WSEvent types
const (
	WSEventMachineDeleted = "machine.deleted"
	WSEventSyncSnapshot   = "sync.snapshot"
	WSEventSyncNodes      = "sync.nodes" // panel → machine: node list changed
)

// WSEvent is a parsed data event delivered to the service layer.
type WSEvent struct {
	Type    string
	Version StateVersion
	Config  *NodeConfig
	Users   []User

	NodeID int
}

// WSStatusChange notifies the service when WS connectivity changes.
type WSStatusChange struct {
	Connected bool
}

// wsMessage is the JSON envelope for all WS messages.
type wsMessage struct {
	encoded   []byte
	requestID string
	Event     string          `json:"event"`
	Data      json.RawMessage `json:"data,omitempty"`
	Timestamp int64           `json:"timestamp,omitempty"`
}

// Payload structures for data events.
type deviceIPList []string

func (l *deviceIPList) UnmarshalJSON(data []byte) error {
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		*l = list
		return nil
	}

	// PHP encodes arrays with non-contiguous numeric keys as JSON objects.
	// Accept that legacy shape and restore the original numeric-key order.
	var keyed map[string]string
	if err := json.Unmarshal(data, &keyed); err != nil {
		return fmt.Errorf("decode device IP list: %w", err)
	}
	keys := make([]string, 0, len(keyed))
	for key := range keyed {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, leftErr := strconv.Atoi(keys[i])
		right, rightErr := strconv.Atoi(keys[j])
		if leftErr == nil && rightErr == nil {
			return left < right
		}
		return keys[i] < keys[j]
	})
	list = make([]string, 0, len(keys))
	for _, key := range keys {
		list = append(list, keyed[key])
	}
	*l = list
	return nil
}

type deviceUsers map[int]deviceIPList

func (u *deviceUsers) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("[]")) {
		*u = deviceUsers{}
		return nil
	}
	var users map[int]deviceIPList
	if err := json.Unmarshal(data, &users); err != nil {
		return fmt.Errorf("decode device users: %w", err)
	}
	*u = users
	return nil
}

// syncDevicesPayload carries global device state from panel.
type syncDevicesPayload struct {
	StateVersion
	Users     deviceUsers `json:"users"`
	Timestamp int64       `json:"timestamp"`
	NodeID    int         `json:"node_id"`
}

// WSClientConfig holds WebSocket client tuning options.
type WSClientConfig struct {
	HeartbeatTimeout time.Duration
	HandshakeTimeout time.Duration
	BackoffInitial   time.Duration
	BackoffMax       time.Duration
	MachineID        int
}

// WSClient shares the authenticated Next connection across the machine’s nodes.
type WSClient struct {
	wsURL    string // base WS URL, e.g. ws://panel.example.com:8076
	token    string
	onEvent  func(WSEvent)
	onStatus func(WSStatusChange)

	cfg WSClientConfig

	connected  atomic.Bool
	generation atomic.Uint64
	mu         sync.RWMutex
	pending    map[string]wsPending
	rpcSeq     atomic.Uint64

	// 写队列和确认等待表由 mu 保护，连接退出时一起移除。
	writeCh     chan wsMessage
	controlCh   chan wsMessage
	queuedBytes int
}

// NewWSClient creates a new WebSocket client.
// wsURL is the base WebSocket URL (e.g. "ws://panel.example.com:8076").
func NewWSClient(wsURL string, token string, cfg WSClientConfig, onEvent func(WSEvent), onStatus func(WSStatusChange)) *WSClient {
	// Apply defaults
	if cfg.HandshakeTimeout <= 0 {
		cfg.HandshakeTimeout = 15 * time.Second
	}
	if cfg.BackoffInitial <= 0 {
		cfg.BackoffInitial = time.Second
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = 60 * time.Second
	}
	cfg.BackoffMax = min(cfg.BackoffMax, time.Hour)
	cfg.BackoffInitial = min(cfg.BackoffInitial, cfg.BackoffMax)
	if cfg.HeartbeatTimeout <= 0 {
		cfg.HeartbeatTimeout = 20 * time.Second
	}
	return &WSClient{
		pending:  make(map[string]wsPending),
		wsURL:    wsURL,
		token:    token,
		cfg:      cfg,
		onEvent:  onEvent,
		onStatus: onStatus,
	}
}

func (w *WSClient) IsConnected() bool  { return w.connected.Load() }
func (w *WSClient) Generation() uint64 { return w.generation.Load() }

func (w *WSClient) notifyStatus(connected bool) {
	if w.onStatus != nil {
		w.onStatus(WSStatusChange{Connected: connected})
	}
}

// Run connects and reconnects until ctx is cancelled.
func (w *WSClient) Run(ctx context.Context) {
	backoff := w.cfg.BackoffInitial
	for {
		start := time.Now()
		err := w.connect(ctx)

		wasConnected := w.connected.Swap(false)
		if wasConnected {
			w.notifyStatus(false)
		}

		if err != nil && ctx.Err() == nil {
			nlog.Core().Warn("ws disconnected", "error", err)
		}

		select {
		case <-ctx.Done():
			return
		default:
		}

		// Reset backoff if the connection was up for a meaningful duration.
		if time.Since(start) > 2*time.Minute {
			backoff = w.cfg.BackoffInitial
		}

		// Apply exponential backoff with jitter to prevent thundering herd.
		jitter := time.Duration(rand.Int63n(max(1, int64(backoff/5))))
		wait := backoff + jitter

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < w.cfg.BackoffMax {
			backoff = min(backoff*2, w.cfg.BackoffMax)
		}
	}
}

func (w *WSClient) connect(ctx context.Context) error {
	u, err := url.Parse(w.wsURL)
	if err != nil {
		return fmt.Errorf("parse ws url: %w", err)
	}
	q := u.Query()
	q.Set("token", w.token)
	if w.cfg.MachineID <= 0 {
		return errors.New("WebSocket 连接需要机器编号")
	}
	q.Set("machine_id", strconv.Itoa(w.cfg.MachineID))
	q.Set("snapshot_chunks", "1")
	u.RawQuery = q.Encode()

	// URL 含认证信息，日志只记录连接状态。
	dialer := websocket.Dialer{HandshakeTimeout: w.cfg.HandshakeTimeout}
	conn, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return fmt.Errorf("dial: %w", panelRequestError(err, "GET", "WebSocket"))
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	conn.SetReadLimit(10 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(w.cfg.HandshakeTimeout))
	var first wsMessage
	if err := conn.ReadJSON(&first); err != nil {
		return fmt.Errorf("read auth response: %w", err)
	}
	if first.Event != "auth.success" {
		return fmt.Errorf("websocket authentication was not accepted")
	}

	writeCh := make(chan wsMessage, 64)
	controlCh := make(chan wsMessage, 16)
	pongCh := make(chan struct{}, 1)
	w.mu.Lock()
	w.writeCh = writeCh
	w.controlCh = controlCh
	w.queuedBytes = 0
	w.mu.Unlock()
	_ = conn.SetReadDeadline(time.Now().Add(w.cfg.HeartbeatTimeout))
	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		assembler := &snapshotAssembler{}
		deletionNotified := false
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				errCh <- err
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(w.cfg.HeartbeatTimeout))
			if assembler.expire(time.Now()) {
				errCh <- fmt.Errorf("incomplete snapshot expired")
				return
			}
			if msg.Event == "sync.snapshot.chunk" {
				if err := w.handleSnapshotChunk(msg.Data, assembler); err != nil {
					errCh <- err
					return
				}
				continue
			}
			if msg.Event == "sync.ready" && len(assembler.pending) != 0 {
				errCh <- fmt.Errorf("snapshot synchronization completed with missing chunks")
				return
			}
			if msg.Event == WSEventSyncSnapshot && len(assembler.pending) != 0 {
				var header struct {
					NodeID int `json:"node_id"`
				}
				if err := json.Unmarshal(msg.Data, &header); err != nil {
					errCh <- err
					return
				}
				for _, pending := range assembler.pending {
					if pending.nodeID == header.NodeID {
						errCh <- fmt.Errorf("snapshot replaced before pending chunks completed")
						return
					}
				}
			}
			if msg.Event == WSEventMachineDeleted {
				var notice struct {
					MachineID int `json:"machine_id"`
				}
				if !deletionNotified && w.cfg.MachineID > 0 && json.Unmarshal(msg.Data, &notice) == nil && notice.MachineID == w.cfg.MachineID {
					deletionNotified = true
					if w.onEvent != nil {
						w.onEvent(WSEvent{Type: WSEventMachineDeleted})
					}
				}
				continue
			}
			w.handleMessage(msg)
			if msg.Event == "ping" {
				select {
				case pongCh <- struct{}{}:
				default:
					// 已排队的心跳足以确认存活，重复 ping 合并，读循环继续接收确认。
				}
			}
		}
	}()
	defer func() {
		_ = conn.Close()
		<-done
		w.mu.Lock()
		w.writeCh = nil
		w.controlCh = nil
		w.queuedBytes = 0
		for id, waiter := range w.pending {
			select {
			case waiter.result <- wsReply{err: ErrWSUnavailable}:
			default:
			}
			delete(w.pending, id)
		}
		w.mu.Unlock()
	}()

	write := func(msg wsMessage) error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if msg.encoded != nil {
			return conn.WriteMessage(websocket.TextMessage, msg.encoded)
		}
		return conn.WriteJSON(msg)
	}
	writeQueued := func(msg wsMessage) error {
		if !w.beginWrite(msg) {
			return nil
		}
		return write(msg)
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		if msg, ok := priorityMessage(pongCh, controlCh); ok {
			if err := writeQueued(msg); err != nil {
				return fmt.Errorf("write: %w", err)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-errCh:
			return fmt.Errorf("read: %w", err)
		case <-pongCh:
			if err := write(wsMessage{Event: "pong"}); err != nil {
				return fmt.Errorf("write: %w", err)
			}
		case msg := <-controlCh:
			if err := writeQueued(msg); err != nil {
				return fmt.Errorf("write: %w", err)
			}
		case msg := <-writeCh:
			if err := writeQueued(msg); err != nil {
				return fmt.Errorf("write: %w", err)
			}
		}
	}
}

func (w *WSClient) handleMessage(msg wsMessage) {
	switch msg.Event {
	case "ping":
		// Server ping — handled by the pong timer reset above
		nlog.Core().Debug("ws received ping")

	case "auth.success":
		nlog.Core().Debug("ws auth confirmed")

	case "sync.ready":
		if !w.connected.Load() {
			w.generation.Add(1)
			w.connected.Store(true)
			w.notifyStatus(true)
		}

	case "traffic.ack", "traffic.error", "state.ack", "state.error":
		w.receiveReceipt(msg)
	case "device.begin.ack", "device.begin.error", "device.admit.ack", "device.admit.error", "device.sync.ack", "device.sync.error":
		w.receiveReceipt(msg)

	case WSEventSyncSnapshot:
		w.handleDataEvent(msg)

	case WSEventSyncNodes:
		w.handleDataEvent(msg)

	default:
		nlog.Core().Debug("ws unknown event", "event", msg.Event)
	}
}

func (w *WSClient) handleDataEvent(msg wsMessage) {
	var event WSEvent
	event.Type = msg.Event
	if err := json.Unmarshal(msg.Data, &event.Version); err != nil {
		return
	}

	// Helper to unmarshal and decode with weak Typing
	decodeData := func(data []byte, target interface{}) error {
		var raw map[string]interface{}
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		return decodeWeakRaw(raw, target)
	}

	switch msg.Event {
	case WSEventSyncSnapshot:
		var p struct {
			NodeID int        `json:"node_id"`
			Config NodeConfig `json:"config"`
			Users  []User     `json:"users"`
		}
		if err := decodeData(msg.Data, &p); err != nil || p.Config.Protocol == "" {
			return
		}
		event.NodeID = p.NodeID
		event.Config = &p.Config
		event.Users = p.Users
		if event.Users == nil {
			event.Users = []User{}
		}

	case WSEventSyncNodes:
		nlog.Core().Info("ws sync nodes event received (machine node list changed)")

	}

	if w.onEvent != nil {
		w.onEvent(event)
	}
}
