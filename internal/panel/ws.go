package panel

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/machinetraffic"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/portforward"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/realityscan"
	"github.com/gorilla/websocket"
)

// WSEvent types
const (
	WSEventMachineDeleted     = "machine.deleted"
	WSEventSyncSnapshot       = "sync.snapshot"
	WSEventSyncUsersDelta     = "sync.users.delta"
	WSEventSyncSnapshotResync = "sync.snapshot.resync"
	WSEventSyncNodes          = "sync.nodes"      // panel → machine: node list changed (direct payload)
	WSEventSyncControl        = "sync.control"    // panel → machine: remote op / scan / log policy changed (direct payload)
	WSEventSyncForwarding     = "sync.forwarding" // panel → machine: forwarding policy changed (direct payload)
	WSEventSyncTraffic        = "sync.traffic"    // panel → machine: server traffic policy changed (direct payload)
	WSEventSyncTelemetry      = "sync.telemetry"  // panel → machine: active user-usage telemetry lease push
)

// ControlPushPayload carries direct control state pushed over WebSocket on sync.control.
type ControlPushPayload struct {
	HostMetricsVersion int                 `json:"host_metrics_version"`
	Privacy            *privacy.Policy     `json:"privacy,omitempty"`
	AgentLog           *AgentLogCapability `json:"agent_log,omitempty"`
	Command            *MachineOperation   `json:"command"`
	RealityScan        *realityscan.Task   `json:"reality_scan"`
}

// WSEvent is a parsed data event delivered to the service layer.
type WSEvent struct {
	Type         string
	Version      StateVersion
	BaseSequence uint64
	Config       *model.NodeSpec
	Users        []model.UserSpec
	RemovedUsers []int

	NodeID int

	NodesPayload          *MachineNodesResponse
	ControlPayload        *ControlPushPayload
	ForwardingPolicy      *portforward.Policy
	TrafficPolicy         *machinetraffic.Policy
	TelemetryNodes        map[int]TelemetryDemand
	ReportIntervalSeconds int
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
}

type wsEventJob struct {
	assembled    bool
	resyncNodeID int
	msg          wsMessage
	control      json.RawMessage
	users        []byte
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
	now func() time.Time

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

func (w *WSClient) currentTime() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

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
	if w.cfg.MachineID <= 0 {
		return errors.New("WebSocket 连接需要机器编号")
	}
	q := u.Query()
	q.Set("snapshot_chunks", "1")
	u.RawQuery = q.Encode()

	headers := http.Header{}
	if w.token != "" {
		headers.Set("Authorization", "Bearer "+w.token)
	}
	headers.Set("X-YZ-Machine-ID", strconv.Itoa(w.cfg.MachineID))

	dialer := websocket.Dialer{
		HandshakeTimeout:  w.cfg.HandshakeTimeout,
		EnableCompression: true,
	}
	conn, _, err := dialer.DialContext(ctx, u.String(), headers)
	if err != nil {
		return fmt.Errorf("dial: %w", panelRequestError(err, "GET", "WebSocket"))
	}
	defer conn.Close()
	_ = conn.SetCompressionLevel(flate.BestSpeed)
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
	errCh := make(chan error, 2)
	done := make(chan struct{})
	workerDone := make(chan struct{})
	workerAbort := make(chan struct{})
	eventCh := make(chan wsEventJob, 64)

	// Decode snapshots and run service event callbacks off the WebSocket reader goroutine
	// so large user lists never block ping heartbeats or RPC receipts.
	go func() {
		defer close(workerDone)
		deletionNotified := false
		for job := range eventCh {
			if job.resyncNodeID > 0 {
				if w.onEvent != nil {
					w.onEvent(WSEvent{Type: WSEventSyncSnapshotResync, NodeID: job.resyncNodeID})
				}
				continue
			}
			if job.assembled {
				event, err := decodeAssembledSnapshot(job.control, job.users)
				if err != nil {
					select {
					case errCh <- err:
					default:
					}
					close(workerAbort)
					_ = conn.Close()
					return
				}
				if w.onEvent != nil {
					w.onEvent(event)
				}
				continue
			}
			msg := job.msg
			switch msg.Event {
			case "sync.ready":
				if !w.connected.Load() {
					w.generation.Add(1)
					w.connected.Store(true)
					w.notifyStatus(true)
				}
			case WSEventMachineDeleted:
				var notice struct {
					MachineID int `json:"machine_id"`
				}
				if !deletionNotified && w.cfg.MachineID > 0 && json.Unmarshal(msg.Data, &notice) == nil && notice.MachineID == w.cfg.MachineID {
					deletionNotified = true
					if w.onEvent != nil {
						w.onEvent(WSEvent{Type: WSEventMachineDeleted})
					}
				}
			case WSEventSyncSnapshot, WSEventSyncUsersDelta, WSEventSyncNodes, WSEventSyncControl, WSEventSyncForwarding, WSEventSyncTraffic, WSEventSyncTelemetry:
				w.handleDataEvent(msg)
			}
		}
	}()

	enqueueEvent := func(job wsEventJob) bool {
		select {
		case eventCh <- job:
			return true
		case <-workerAbort:
			return false
		case <-ctx.Done():
			return false
		}
	}

	go func() {
		defer close(done)
		defer close(eventCh)
		assembler := &snapshotAssembler{}
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				select {
				case errCh <- err:
				default:
				}
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(w.cfg.HeartbeatTimeout))
			now := w.currentTime()
			for _, nodeID := range assembler.expire(now) {
				nlog.Core().Warn("ws incomplete snapshot expired, scheduling node resync", "node_id", nodeID)
				if !enqueueEvent(wsEventJob{resyncNodeID: nodeID}) {
					return
				}
			}
			switch msg.Event {
			case "ping":
				nlog.Core().Debug("ws received ping")
				select {
				case pongCh <- struct{}{}:
				default:
					// 已排队的心跳足以确认存活，重复 ping 合并，读循环继续接收确认。
				}
				continue
			case "auth.success":
				nlog.Core().Debug("ws auth confirmed")
				continue
			case "traffic.ack", "traffic.error",
				"machine.report.ack", "machine.report.error",
				"machine.traffic.ack", "machine.traffic.error",
				"machine.control.ack", "machine.control.error",
				"machine.forwarding.ack", "machine.forwarding.error",
				"health.report.ack", "health.report.error",
				"report.agent_log.ack", "report.agent_log.error",
				"report.block_log.ack", "report.block_log.error",
				"device.begin.ack", "device.begin.error",
				"device.admit.ack", "device.admit.error",
				"device.sync.ack", "device.sync.error":
				w.receiveReceipt(msg)
				continue
			case "sync.snapshot.chunk":
				control, users, err := acceptSnapshotChunk(msg.Data, assembler, now)
				if err != nil {
					select {
					case errCh <- err:
					default:
					}
					return
				}
				if control != nil && !enqueueEvent(wsEventJob{assembled: true, control: control, users: users}) {
					return
				}
				continue
			case "sync.ready":
				if len(assembler.pending) != 0 {
					select {
					case errCh <- fmt.Errorf("snapshot synchronization completed with missing chunks"):
					default:
					}
					return
				}
				if !enqueueEvent(wsEventJob{msg: msg}) {
					return
				}
				continue
			case WSEventSyncSnapshot:
				if len(assembler.pending) != 0 {
					var header struct {
						NodeID int `json:"node_id"`
					}
					if err := json.Unmarshal(msg.Data, &header); err != nil {
						select {
						case errCh <- err:
						default:
						}
						return
					}
					assembler.evictNode(header.NodeID)
				}
				if !enqueueEvent(wsEventJob{msg: msg}) {
					return
				}
				continue
			case WSEventMachineDeleted, WSEventSyncUsersDelta, WSEventSyncNodes, WSEventSyncControl, WSEventSyncForwarding, WSEventSyncTraffic, WSEventSyncTelemetry:
				if !enqueueEvent(wsEventJob{msg: msg}) {
					return
				}
				continue
			default:
				nlog.Core().Debug("ws unknown event", "event", msg.Event)
			}
		}
	}()
	defer func() {
		_ = conn.Close()
		<-done
		<-workerDone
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
			conn.EnableWriteCompression(len(msg.encoded) >= httpCompressThreshold)
			return conn.WriteMessage(websocket.TextMessage, msg.encoded)
		}
		conn.EnableWriteCompression(false)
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

func (w *WSClient) handleDataEvent(msg wsMessage) {
	var event WSEvent
	event.Type = msg.Event

	switch msg.Event {
	case WSEventSyncSnapshot:
		var p struct {
			StateVersion
			NodeID int             `json:"node_id"`
			Config model.NodeSpec  `json:"config"`
			Users  json.RawMessage `json:"users"`
		}
		if err := json.NewDecoder(bytes.NewReader(msg.Data)).Decode(&p); err != nil || p.Config.Protocol == "" {
			return
		}
		p.Config.PanelManaged = true
		event.Version = p.StateVersion
		event.NodeID = p.NodeID
		event.Config = &p.Config
		if len(bytes.TrimSpace(p.Users)) == 0 || bytes.Equal(bytes.TrimSpace(p.Users), []byte("null")) {
			event.Users = []model.UserSpec{}
		} else {
			users, err := decodeSnapshotUsers(p.Users)
			if err != nil {
				return
			}
			event.Users = users
		}

	case WSEventSyncUsersDelta:
		var p struct {
			StateVersion
			NodeID       int             `json:"node_id"`
			BaseSequence uint64          `json:"base_sequence"`
			Upsert       json.RawMessage `json:"upsert"`
			Remove       []int           `json:"remove"`
		}
		if err := json.NewDecoder(bytes.NewReader(msg.Data)).Decode(&p); err != nil || p.NodeID <= 0 || p.Epoch == "" || p.Sequence == 0 {
			return
		}
		event.Version = p.StateVersion
		event.BaseSequence = p.BaseSequence
		event.NodeID = p.NodeID
		event.RemovedUsers = p.Remove
		if len(bytes.TrimSpace(p.Upsert)) == 0 || bytes.Equal(bytes.TrimSpace(p.Upsert), []byte("null")) {
			event.Users = []model.UserSpec{}
		} else {
			users, err := decodeSnapshotUsers(p.Upsert)
			if err != nil {
				return
			}
			event.Users = users
		}

	case WSEventSyncNodes:
		var payload MachineNodesResponse
		if len(msg.Data) == 0 || json.Unmarshal(msg.Data, &payload) != nil || payload.Nodes == nil {
			return
		}
		_ = json.Unmarshal(msg.Data, &event.Version)
		event.NodesPayload = &payload
		nlog.Core().Info("ws sync nodes event received (machine node list changed)")

	case WSEventSyncControl:
		var payload ControlPushPayload
		if len(msg.Data) == 0 || json.Unmarshal(msg.Data, &payload) != nil {
			return
		}
		event.ControlPayload = &payload

	case WSEventSyncForwarding:
		var env struct {
			Policy *portforward.Policy `json:"policy"`
		}
		if len(msg.Data) == 0 || json.Unmarshal(msg.Data, &env) != nil || env.Policy == nil || env.Policy.Validate() != nil {
			return
		}
		event.ForwardingPolicy = env.Policy

	case WSEventSyncTraffic:
		var env struct {
			Traffic *machinetraffic.Policy `json:"traffic"`
		}
		if len(msg.Data) == 0 || json.Unmarshal(msg.Data, &env) != nil || env.Traffic == nil {
			return
		}
		event.TrafficPolicy = env.Traffic

	case WSEventSyncTelemetry:
		var env struct {
			ReportIntervalSeconds int                        `json:"report_interval_seconds"`
			Nodes                 map[string]TelemetryDemand `json:"nodes"`
		}
		if len(msg.Data) > 0 && json.Unmarshal(msg.Data, &env) == nil {
			if env.ReportIntervalSeconds > 0 {
				event.ReportIntervalSeconds = env.ReportIntervalSeconds
			}
			if len(env.Nodes) > 0 {
				parsed := make(map[int]TelemetryDemand, len(env.Nodes))
				for rawID, demand := range env.Nodes {
					if id, err := strconv.Atoi(rawID); err == nil && id > 0 {
						parsed[id] = demand
					}
				}
				if len(parsed) > 0 {
					event.TelemetryNodes = parsed
				}
			}
		}
	}

	if w.onEvent != nil {
		w.onEvent(event)
	}
}
