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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

// Client authenticates each Next request with the machine identity.
type Client struct {
	scopedAccounting atomic.Bool
	onBindingDeleted func(binding.Confirmation)

	httpConfirmedURL       string
	baseURL                string
	token                  string
	nodeID                 int
	machineID              int
	httpClient             *http.Client
	snapshotSlots          chan struct{}
	hostMonitoringParent   *Client
	hostMonitoringDisabled atomic.Bool
	hostMetricsEnabled     atomic.Bool
	lastHostSample         atomic.Int64

	configETag string
	etagMu     sync.Mutex

	apiSuccess       atomic.Uint64
	blockLog         atomic.Bool
	agentLog         atomic.Bool
	agentLogEvents   atomic.Bool
	agentLogMinLevel atomic.Int32
	handshakeAt      atomic.Int64
	policyMu         sync.Mutex
	policySubs       map[chan struct{}]struct{}
	apiFailure       atomic.Uint64
	realtime         realtimeClient
	deviceHandover   atomic.Bool
	deviceHandoverWS atomic.Bool
	requestGzip      atomic.Bool
}

// NewClient creates a new panel API client.
func NewClient(cfg config.PanelConfig) *Client {
	return &Client{
		baseURL:          strings.TrimRight(cfg.URL, "/"),
		httpConfirmedURL: cfg.HTTPConfirmedURL,
		token:            cfg.Token,
		nodeID:           cfg.NodeID,
		machineID:        cfg.MachineID,
		snapshotSlots:    make(chan struct{}, 1),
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
// same base URL, auth and HTTP transport. ETags and metric counters start fresh.
func (c *Client) ForNode(nodeID int) *Client {
	return &Client{
		baseURL:              c.baseURL,
		httpConfirmedURL:     c.httpConfirmedURL,
		token:                c.token,
		nodeID:               nodeID,
		machineID:            c.machineID,
		httpClient:           c.httpClient,
		snapshotSlots:        c.snapshotSlots,
		hostMonitoringParent: c,
	}
}

// ResetConfigETag clears the cached config ETag so the next GetConfig call
// returns a full response instead of 304. Used by machine mode after a
// pre-fetch to probe the transport type.
func (c *Client) ResetConfigETag() {
	c.etagMu.Lock()
	defer c.etagMu.Unlock()
	c.configETag = ""
}

// Handshake calls the new v2 API to get WS config + initial data in one shot.
func (c *Client) Handshake() (*HandshakeResponse, error) {
	return c.HandshakeContext(context.Background())
}
func (c *Client) HandshakeContext(ctx context.Context) (*HandshakeResponse, error) {
	payload := map[string]interface{}{"device_handover": 1, "traffic_accounting": scopedTrafficVersion, "relay_firewall": 1, "access_policy": 1}
	if runtime.GOOS == "linux" {
		payload["wireguard_relay"] = 1
	}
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
	c.scopedAccounting.Store(true)
	if hs.WebSocket.Enabled {
		ws, err := url.Parse(hs.WebSocket.WSURL)
		if err != nil || ws.Hostname() == "" || ws.User != nil ||
			(ws.Scheme != "ws" && ws.Scheme != "wss") || (strings.HasPrefix(strings.ToLower(c.baseURL), "https://") && ws.Scheme != "wss") {
			hs.WebSocket.Enabled, hs.WebSocket.WSURL = false, ""
			nlog.Core().Warn("面板返回的 WebSocket 地址无效，继续使用 HTTP 接口")
		}
	}
	c.applyPrivacy(hs.Privacy)
	c.applyHostMonitoring(hs.HostMonitoring)
	c.realtime.enabled.Store(hs.Realtime.Version == 1 && hs.Realtime.TrafficAck)
	c.blockLog.Store(hs.BlockLog.Version == 1)
	c.applyAgentLogPolicy(&hs.AgentLog)
	c.deviceHandover.Store(hs.Realtime.DeviceHandover == 1)
	c.deviceHandoverWS.Store(hs.Realtime.DeviceHandover == 1 && hs.Realtime.DeviceHandoverWS == 1)
	c.handshakeAt.Store(time.Now().UnixNano())
	c.notifyPolicyChanges()
	return &hs, nil
}

func (c *Client) HandshakeReady() bool {
	return c.handshakeAt.Load() > 0
}

func (c *Client) LastHandshakeAt() time.Time {
	ns := c.handshakeAt.Load()
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (c *Client) RealtimeConnected() bool {
	return c.realtimeSocket() != nil
}

func (c *Client) HostMetricsEnabled() bool {
	return c.hostMetricsEnabled.Load()
}

func (c *Client) SubscribePolicyChanges() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.policyMu.Lock()
	if c.policySubs == nil {
		c.policySubs = make(map[chan struct{}]struct{})
	}
	c.policySubs[ch] = struct{}{}
	c.policyMu.Unlock()
	return ch, func() {
		c.policyMu.Lock()
		delete(c.policySubs, ch)
		c.policyMu.Unlock()
	}
}

func (c *Client) notifyPolicyChanges() {
	c.policyMu.Lock()
	defer c.policyMu.Unlock()
	for ch := range c.policySubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// GetConfig fetches node configuration. Returns nil if not modified (304).
func (c *Client) GetConfig() (*NodeConfig, error) {
	return c.GetConfigContext(context.Background())
}

func (c *Client) GetConfigContext(ctx context.Context) (*NodeConfig, error) {
	c.etagMu.Lock()
	configETag := c.configETag
	c.etagMu.Unlock()
	resp, err := c.doRequestContext(ctx, "GET", "/api/v2/server/config", nil, configETag)
	if err != nil {
		return nil, fmt.Errorf("get config: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotModified {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, body)
	}

	var cfg NodeConfig
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}

	// Basic validation
	if cfg.Protocol == "" {
		return nil, fmt.Errorf("invalid config: missing protocol")
	}

	if etag := resp.Header.Get("ETag"); etag != "" {
		c.etagMu.Lock()
		c.configETag = etag
		c.etagMu.Unlock()
	}
	return &cfg, nil
}

// GetMachineNodes fetches the list of active nodes bound to this machine.
func (c *Client) GetMachineNodes() (*MachineNodesResponse, error) {
	return c.GetMachineNodesContext(context.Background())
}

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
	c.applyHostMonitoring(out.HostMonitoring)
	return &out, nil
}

// ReportMachineStatus sends machine-level load metrics to the panel.
// netIn/netOut are bytes/sec; negative values mean "unavailable" (first sample).
func (c *Client) ReportMachineStatus(cpu float64, mem, swap, disk [2]uint64, netIn, netOut float64) error {
	return c.ReportMachineStatusContext(context.Background(), cpu, mem, swap, disk, netIn, netOut)
}

func (c *Client) ReportMachineStatusContext(ctx context.Context, cpu float64, mem, swap, disk [2]uint64, netIn, netOut float64) error {
	if !c.HostMonitoringEnabled() {
		return nil
	}
	payload := map[string]interface{}{
		"cpu":  cpu,
		"mem":  map[string]interface{}{"total": mem[0], "used": mem[1]},
		"swap": map[string]interface{}{"total": swap[0], "used": swap[1]},
		"disk": map[string]interface{}{"total": disk[0], "used": disk[1]},
	}
	if netIn >= 0 && netOut >= 0 {
		payload["net"] = map[string]interface{}{"in_speed": netIn, "out_speed": netOut}
	}
	return c.postJSONContext(ctx, "/api/v2/server/machine/status", payload)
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

func (c *Client) postJSONContext(ctx context.Context, path string, payload map[string]interface{}) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	resp, err := c.doRequestContext(ctx, "POST", path, body, "")
	if err != nil {
		return fmt.Errorf("post %s: %w", path, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("status %d: %s", resp.StatusCode, respBody)
	}
	// 成功次数已在 doRequest 中按响应状态计入，这里不再重复累加。
	return nil
}

func (c *Client) doRequest(method, path string, body []byte, ifNoneMatch string) (*http.Response, error) {
	return c.doRequestContext(context.Background(), method, path, body, ifNoneMatch)
}

func (c *Client) requestGzipEnabled() bool {
	if c.requestGzip.Load() {
		return true
	}
	return c.hostMonitoringParent != nil && c.hostMonitoringParent.requestGzip.Load()
}

func (c *Client) enableRequestGzip() {
	c.requestGzip.Store(true)
	if c.hostMonitoringParent != nil {
		c.hostMonitoringParent.requestGzip.Store(true)
	}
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
