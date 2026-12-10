package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

// sharedPolicy 保存由机器级 /handshake 协商出的共享能力、周期和连接提供者，
// ForNode 创建的所有节点子 Client 直接共享同一份策略状态。
type sharedPolicy struct {
	scopedAccounting atomic.Bool
	pullInterval     atomic.Int32
	pushInterval     atomic.Int32
	realtimeEnabled  atomic.Bool
	blockLog         atomic.Bool
	agentLog         atomic.Bool
	agentLogEvents   atomic.Bool
	agentLogMinLevel atomic.Int32
	deviceHandover   atomic.Bool
	deviceHandoverWS atomic.Bool
	handshakeAt      atomic.Int64
	requestGzip      atomic.Bool

	policyMu   sync.Mutex
	policySubs map[chan struct{}]struct{}

	wsMu       sync.RWMutex
	wsProvider func() *WSClient
}

// Client authenticates each Next request with the machine identity.
type Client struct {
	onBindingDeleted     func(binding.Confirmation)
	onFirstMachineReport func()

	httpConfirmedURL     string
	baseURL              string
	token                string
	nodeID               int
	machineID            int
	httpClient           *http.Client
	snapshotSlots        chan struct{}
	parent               *Client
	shared               *sharedPolicy
	inlinePolicy         sharedPolicy
	hostMetricsEnabled   atomic.Bool
	controlRegistered    atomic.Bool
	deletionCheckPending atomic.Bool
	pendingTraffic       func() (int64, bool) // protected by aggregator.mu
	lastHostSample       atomic.Int64
	deviceManager        atomic.Pointer[devicegate.Manager]

	apiSuccess atomic.Uint64
	apiFailure atomic.Uint64
	realtime   realtimeClient
	aggregator *machineReportAggregator
}

func (c *Client) policy() *sharedPolicy {
	if c.shared != nil {
		return c.shared
	}
	return &c.inlinePolicy
}

// NewClient creates a new panel API client.
func NewClient(cfg config.PanelConfig) *Client {
	return &Client{
		baseURL:          strings.TrimRight(cfg.URL, "/"),
		httpConfirmedURL: cfg.HTTPConfirmedURL,
		token:            cfg.Token,
		nodeID:           cfg.NodeID,
		machineID:        cfg.MachineID,
		snapshotSlots:    make(chan struct{}, 4),
		shared:           &sharedPolicy{},
		aggregator:       newMachineReportAggregator(nil),
		httpClient: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: sameOriginRedirect,
			Transport: &http.Transport{
				MaxIdleConns:        10,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	origin := via[0].URL
	if len(via) >= 10 || req.URL.User != nil || req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
		return http.ErrUseLastResponse
	}
	return nil
}

// ForNode returns a new client bound to a specific node_id, sharing the
// same base URL, auth, HTTP transport, snapshot slots, and negotiated handshake policy.
func (c *Client) ForNode(nodeID int) *Client {
	child := &Client{
		baseURL:          c.baseURL,
		httpConfirmedURL: c.httpConfirmedURL,
		token:            c.token,
		nodeID:           nodeID,
		machineID:        c.machineID,
		httpClient:       c.httpClient,
		snapshotSlots:    c.snapshotSlots,
		parent:           c,
		shared:           c.policy(),
		aggregator:       c.aggregator,
	}
	if c.aggregator != nil && nodeID > 0 {
		c.aggregator.registerClient(nodeID, child)
	}
	return child
}

// HandshakeContext calls the v2 API to get WS config + negotiated capabilities.
func (c *Client) HandshakeContext(ctx context.Context) (*HandshakeResponse, error) {
	payload := map[string]interface{}{"traffic_accounting": scopedTrafficVersion}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	resp, err := c.doRequestContext(ctx, "POST", "/api/v2/server/handshake", body, "")
	if err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUpgradeRequired {
			return nil, fmt.Errorf("面板要求升级 Agent 的流量计量协议 (HTTP %d)", resp.StatusCode)
		}
		return nil, fmt.Errorf("handshake status %d", resp.StatusCode)
	}

	var hs HandshakeResponse
	if err := json.NewDecoder(resp.Body).Decode(&hs); err != nil {
		return nil, fmt.Errorf("decode handshake: %w", err)
	}
	if hs.TrafficAccounting != scopedTrafficVersion {
		return nil, fmt.Errorf("面板选择了不支持的计量协议 %q", hs.TrafficAccounting)
	}
	if hs.Realtime.Version != 1 || !hs.Realtime.TrafficAck {
		return nil, fmt.Errorf("分项计量需要面板确认每个流量批次")
	}
	if hs.WebSocket.Enabled {
		ws, err := url.Parse(hs.WebSocket.WSURL)
		if err != nil || ws.Hostname() == "" || ws.User != nil ||
			(ws.Scheme != "ws" && ws.Scheme != "wss") || (strings.HasPrefix(strings.ToLower(c.baseURL), "https://") && ws.Scheme != "wss") {
			hs.WebSocket.Enabled, hs.WebSocket.WSURL = false, ""
			nlog.Core().Warn("面板返回的 WebSocket 地址无效，继续使用 HTTP 接口")
		}
	}

	p := c.policy()
	p.scopedAccounting.Store(true)
	p.pullInterval.Store(int32(hs.Settings.PullInterval))
	p.pushInterval.Store(int32(hs.Settings.PushInterval))
	c.applyPrivacy(hs.Privacy)
	p.realtimeEnabled.Store(hs.Realtime.Version == 1 && hs.Realtime.TrafficAck)
	if c.machineID > 0 && c.nodeID == 0 {
		c.hostMetricsEnabled.Store(true)
	}
	p.blockLog.Store(hs.BlockLog.Version == 1)
	c.applyAgentLogPolicy(&hs.AgentLog)
	p.deviceHandover.Store(hs.Realtime.DeviceHandover == 1)
	p.deviceHandoverWS.Store(hs.Realtime.DeviceHandover == 1 && hs.Realtime.DeviceHandoverWS == 1)
	p.handshakeAt.Store(time.Now().UnixNano())
	c.notifyPolicyChanges()
	return &hs, nil
}

func (c *Client) HandshakeReady() bool {
	return c.policy().handshakeAt.Load() > 0
}

func (c *Client) PullInterval() int {
	return int(c.policy().pullInterval.Load())
}

func (c *Client) PushInterval() int {
	return int(c.policy().pushInterval.Load())
}

func (c *Client) LastHandshakeAt() time.Time {
	ns := c.policy().handshakeAt.Load()
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (c *Client) RealtimeConnected() bool {
	return c.realtimeSocket() != nil
}

// WSConnected 返回共享长连接的实时在线状态，不受单节点 RPC 临时隔离窗口影响。
func (c *Client) WSConnected() bool {
	ws := c.webSocket()
	return ws != nil && ws.IsConnected()
}

func (c *Client) HostMetricsEnabled() bool {
	return c.hostMetricsEnabled.Load()
}

func (c *Client) SubscribePolicyChanges() (<-chan struct{}, func()) {
	p := c.policy()
	ch := make(chan struct{}, 1)
	p.policyMu.Lock()
	if p.policySubs == nil {
		p.policySubs = make(map[chan struct{}]struct{})
	}
	p.policySubs[ch] = struct{}{}
	p.policyMu.Unlock()
	return ch, func() {
		p.policyMu.Lock()
		delete(p.policySubs, ch)
		p.policyMu.Unlock()
	}
}

func (c *Client) notifyPolicyChanges() {
	p := c.policy()
	p.policyMu.Lock()
	defer p.policyMu.Unlock()
	for ch := range p.policySubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// GetMachineNodesContext fetches the list of active nodes bound to this machine.
func (c *Client) GetMachineNodesContext(ctx context.Context) (*MachineNodesResponse, error) {
	resp, err := c.doRequestContext(ctx, "POST", "/api/v2/server/machine/nodes", nil, "")
	if err != nil {
		return nil, fmt.Errorf("get machine nodes: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("machine nodes status %d: %s", resp.StatusCode, body)
	}

	var out MachineNodesResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode machine nodes: %w", err)
	}
	c.applyPrivacy(out.Privacy)
	return &out, nil
}

// ApplyNodesPayload updates shared privacy policy when a MachineNodesResponse arrives directly over WebSocket.
func (c *Client) ApplyNodesPayload(out *MachineNodesResponse) {
	if out != nil {
		c.applyPrivacy(out.Privacy)
	}
}

func (c *Client) setAuthHeaders(h http.Header) {
	if c.token != "" {
		h.Set("Authorization", "Bearer "+c.token)
	}
	if c.machineID > 0 {
		h.Set("X-YZ-Machine-ID", strconv.Itoa(c.machineID))
	}
	if c.nodeID > 0 {
		h.Set("X-YZ-Node-ID", strconv.Itoa(c.nodeID))
	}
}

func (c *Client) requestGzipEnabled() bool {
	return c.policy().requestGzip.Load()
}

func (c *Client) enableRequestGzip() {
	c.policy().requestGzip.Store(true)
}

func (c *Client) doRequestContext(ctx context.Context, method, path string, body []byte, ifNoneMatch string) (*http.Response, error) {
	fullURL := c.baseURL + path

	var bodyReader io.Reader
	var gzBuf *bytes.Buffer
	compressedReq := false
	if method != "GET" {
		if body != nil {
			if len(body) >= httpCompressThreshold && c.requestGzipEnabled() {
				if buf, err := compressGzipPayload(body); err == nil {
					gzBuf = buf
					bodyReader = bytes.NewReader(gzBuf.Bytes())
					compressedReq = true
				} else {
					bodyReader = bytes.NewReader(body)
				}
			} else {
				bodyReader = bytes.NewReader(body)
			}
		} else {
			bodyReader = bytes.NewReader([]byte("{}"))
		}
	}
	defer releaseCompressBuffer(gzBuf)

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, panelRequestError(err, method, path)
	}

	c.setAuthHeaders(req.Header)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	if compressedReq {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if method == http.MethodGet {
		req.Header.Set("X-YZ-Snapshot-Chunks", "1")
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}

	if !strings.Contains(path, "agent-log") {
		nlog.Core().Debug("panel request", "method", method, "path", path)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.apiFailure.Add(1)
		return nil, panelRequestError(err, method, path)
	}
	if headerSupportsGzip(resp.Header.Get("Accept-Encoding")) {
		c.enableRequestGzip()
	}
	const maxPanelResponse = 32 << 20
	if resp.ContentLength > maxPanelResponse {
		resp.Body.Close()
		c.apiFailure.Add(1)
		return nil, errors.New("面板响应超过大小限制")
	}
	resp.Body = &boundedPanelBody{body: resp.Body, remaining: maxPanelResponse}
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		decompressed, err := wrapGzipResponseBody(resp.Body)
		if err != nil {
			resp.Body.Close()
			c.apiFailure.Add(1)
			return nil, fmt.Errorf("解压面板响应失败: %w", err)
		}
		resp.Body = &boundedPanelBody{body: decompressed, remaining: maxPanelResponse}
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		c.apiSuccess.Add(1)
	} else {
		c.apiFailure.Add(1)
	}

	if !strings.Contains(path, "agent-log") {
		nlog.Core().Debug("panel response", "method", method, "path", path, "status", resp.StatusCode)
	}
	return resp, nil
}

type boundedPanelBody struct {
	body      io.ReadCloser
	remaining int64
}

func (b *boundedPanelBody) Read(p []byte) (int, error) {
	if b.remaining == 0 && len(p) != 0 {
		var extra [1]byte
		n, err := b.body.Read(extra[:])
		if n != 0 {
			return 0, errors.New("面板响应超过大小限制")
		}
		return 0, err
	}
	n, err := b.body.Read(p[:min(int64(len(p)), b.remaining)])
	b.remaining -= int64(n)
	return n, err
}

func (b *boundedPanelBody) Close() error { return b.body.Close() }

// 请求失败只保留接口路径与底层原因，避免认证查询参数进入调用方日志。
func panelRequestError(err error, method, path string) error {
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		return &url.Error{Op: method, URL: strings.SplitN(path, "?", 2)[0], Err: panelRequestError(requestErr.Err, method, path)}
	}
	return err
}

// drainAndClose reads any remaining bytes (up to 512B) and closes the body.
// This allows the HTTP transport to reuse the underlying TCP connection.
func drainAndClose(body io.ReadCloser) {
	io.CopyN(io.Discard, body, 512)
	body.Close()
}

// APIMetrics holds aggregated API call statistics.
type APIMetrics struct {
	Success uint64
	Failure uint64
}

// SnapshotMetrics returns a snapshot of API metrics.
func (c *Client) SnapshotMetrics() APIMetrics {
	return APIMetrics{
		Success: c.apiSuccess.Load(),
		Failure: c.apiFailure.Load(),
	}
}
