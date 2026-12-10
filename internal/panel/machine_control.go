package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/binding"
	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/monitor"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"github.com/P0me1oo/YZ-Agent/internal/realityscan"
)

// VerifyMachineAccess uses the read-only discovery response. Neither an empty
// node list nor the current state of an older binding affects authentication.
func VerifyMachineAccess(ctx context.Context, cfg config.PanelConfig) error {
	client := NewClient(cfg)
	defer client.httpClient.CloseIdleConnections()
	resp, err := client.doRequestContext(ctx, http.MethodPost, "/api/v2/server/machine/nodes", nil, "")
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("连接新面板超时")
		}
		return fmt.Errorf("连接新面板失败：%w", err)
	}
	defer drainAndClose(resp.Body)
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("面板拒绝机器 %d 的令牌（HTTP %d）", cfg.MachineID, resp.StatusCode)
	case http.StatusTooManyRequests:
		return errors.New("面板暂时限制接入请求（HTTP 429），请稍后重试")
	case http.StatusOK:
	default:
		return fmt.Errorf("面板接入检查返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		MachineID int `json:"machine_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || result.MachineID != cfg.MachineID {
		return fmt.Errorf("面板未确认机器 %d 的身份，请检查面板地址", cfg.MachineID)
	}
	return nil
}

// CheckBindingDeleted queries /api/v2/server/machine/nodes with a fresh challenge
// using only the public binding envelope (safe before config decryption).
func CheckBindingDeleted(ctx context.Context, panelURL string, id int, token string) (bool, error) {
	nonce := binding.Challenge(panelURL)
	if nonce == "" || id <= 0 || token == "" {
		return false, nil
	}
	client := NewClient(config.PanelConfig{
		URL:       panelURL,
		MachineID: id,
		Token:     token,
	})
	client.httpClient.Timeout = 5 * time.Second
	client.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	body, err := json.Marshal(map[string]any{"nonce": nonce})
	if err != nil {
		return false, err
	}
	resp, err := client.doRequestContext(ctx, http.MethodPost, "/api/v2/server/machine/nodes", body, "")
	if err != nil {
		return false, errors.New("绑定状态暂时无法确认，保留本机配置")
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	var result struct {
		Deletion *binding.Proof `json:"binding_deletion"`
	}
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &result) != nil {
		return false, nil
	}
	_, ok := result.Deletion.Verify(panelURL, id, token, nonce)
	return ok, nil
}

// SetBindingDeletionHandler is configured before starting the machine control loop.
func (c *Client) SetBindingDeletionHandler(handle func(binding.Confirmation)) {
	c.onBindingDeleted = handle
}

// RequestBindingDeletionCheck forces the next machine control exchange to verify deletion over direct HTTP.
func (c *Client) RequestBindingDeletionCheck() {
	c.deletionCheckPending.Store(true)
}

// ApplyControlPush applies privacy, agent-log, and host-metrics capabilities from a direct sync.control push.
func (c *Client) ApplyControlPush(push *ControlPushPayload) {
	if push == nil {
		return
	}
	if push.HostMetricsVersion == 1 {
		c.hostMetricsEnabled.Store(true)
	}
	c.applyPrivacy(push.Privacy)
	if push.AgentLog != nil {
		c.applyAgentLogPolicy(push.AgentLog)
		c.notifyPolicyChanges()
	}
}

type MachineOperation struct {
	ID        string `json:"id"`
	Action    string `json:"action,omitempty"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	Result    string `json:"result,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
}

type ManagementCapability struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

type ManagementCapabilities struct {
	Version int                  `json:"version"`
	Restart ManagementCapability `json:"restart"`
	Upgrade ManagementCapability `json:"upgrade"`
}

func (c *Client) ExchangeMachineControlCapabilities(ctx context.Context, version, bootID string, capabilities ManagementCapabilities, operation *MachineOperation, scan *realityscan.Report) (*MachineOperation, *realityscan.Task, error) {
	manageable := capabilities.Restart.Supported && capabilities.Upgrade.Supported
	payload := map[string]interface{}{
		"version":                version,
		"boot_id":                bootID,
		"manageable":             manageable,
		"management":             capabilities,
		"reality_scan_supported": true,
		"tcp_congestion":         monitor.TCPCongestion(),
	}
	var nonce string
	if c.machineID > 0 && c.nodeID == 0 && c.onBindingDeleted != nil {
		nonce = binding.Challenge(c.baseURL)
		if nonce != "" {
			payload["nonce"] = nonce
		}
	}
	if scan != nil {
		payload["reality_scan"] = scan
	}
	if operation != nil {
		payload["operation"] = operation
	}
	type controlResult struct {
		Deletion           *binding.Proof      `json:"binding_deletion"`
		HostMetricsVersion int                 `json:"host_metrics_version"`
		Privacy            *privacy.Policy     `json:"privacy,omitempty"`
		AgentLog           *AgentLogCapability `json:"agent_log,omitempty"`
		Command            *MachineOperation   `json:"command"`
		RealityScan        *realityscan.Task   `json:"reality_scan"`
	}
	applyControlResult := func(result *controlResult) (*MachineOperation, *realityscan.Task, error) {
		c.controlRegistered.Store(true)
		c.hostMetricsEnabled.Store(result.HostMetricsVersion == 1)
		c.applyPrivacy(result.Privacy)
		if result.AgentLog != nil {
			c.applyAgentLogPolicy(result.AgentLog)
			c.notifyPolicyChanges()
		}
		return result.Command, result.RealityScan, nil
	}
	forceHTTP := nonce != "" && (!c.controlRegistered.Load() || c.deletionCheckPending.Swap(false))
	if !forceHTTP {
		if ws := c.realtimeSocket(); ws != nil && c.nodeID == 0 {
			ackCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			receipt, wsErr := ws.Request(ackCtx, "machine.control", 0, payload)
			cancel()
			if wsErr == nil && len(receipt.Raw) > 0 {
				var result controlResult
				if json.Unmarshal(receipt.Raw, &result) == nil && result.Deletion == nil {
					return applyControlResult(&result)
				}
			} else if wsErr != nil {
				var remote *RemoteError
				if errors.As(wsErr, &remote) && remote.Code >= 400 && remote.Code < 500 &&
					remote.Code != http.StatusForbidden && remote.Code != http.StatusNotFound {
					return nil, nil, fmt.Errorf("machine control status %d", remote.Code)
				}
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	resp, err := c.doRequestContext(ctx, "POST", "/api/v2/server/machine/control", body, "")
	if err != nil {
		return nil, nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("machine control status %d", resp.StatusCode)
	}
	var result controlResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, nil, err
	}
	if result.Deletion != nil {
		if resp.Request != nil && resp.Request.Response == nil {
			if confirmed, ok := result.Deletion.Verify(c.baseURL, c.machineID, c.token, nonce); ok {
				c.onBindingDeleted(confirmed)
			}
		}
		return nil, nil, nil
	}
	return applyControlResult(&result)
}
