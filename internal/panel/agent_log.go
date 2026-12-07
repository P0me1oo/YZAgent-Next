package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

type AgentLogBatch struct {
	ID      string       `json:"batch_id"`
	Records []nlog.Event `json:"records"`
}

func (c *Client) AgentLogEnabled() bool { return c.policy().agentLog.Load() && c.runtimeLogsReady() }

func (c *Client) applyAgentLogPolicy(cap *AgentLogCapability) {
	if cap == nil {
		return
	}
	p := c.policy()
	p.agentLog.Store(cap.Version == 1)
	p.agentLogEvents.Store(cap.Version == 1 && containsXrayCrash(cap.Events))
	p.agentLogMinLevel.Store(agentLogLevel(cap.MinLevel))
}

// 未声明或不能识别的最低等级沿用旧能力，避免旧面板或扩展字段导致日志丢失。
func agentLogLevel(level string) int32 {
	switch level {
	case "info":
		return 1
	case "warn":
		return 2
	case "error":
		return 3
	case "fatal":
		return 4
	default:
		return 0
	}
}

func (c *Client) AgentLogLevelAllowed(level string) bool {
	return agentLogLevel(level) >= c.policy().agentLogMinLevel.Load()
}

func (c *Client) runtimeLogsReady() bool {
	return nlog.PolicyReady(nlog.LogPolicyKey(c.baseURL, c.machineID, c.nodeID))
}
func containsXrayCrash(events []string) bool {
	for _, event := range events {
		if event == "xray.crash" {
			return true
		}
	}
	return false
}
func (c *Client) ReportAgentLog(ctx context.Context, batch *AgentLogBatch) error {
	if !c.runtimeLogsReady() {
		return errors.New("运行日志已停用")
	}
	records := batch.Records
	// 旧面板只接受原日志字段；保留本地批次，按握手能力省略事件标记。
	if !c.policy().agentLogEvents.Load() {
		records = append([]nlog.Event(nil), records...)
		for i := range records {
			records[i].Event = ""
		}
	}
	payload := map[string]any{"batch_id": batch.ID, "records": records}
	if ws := c.realtimeSocket(); ws != nil {
		ackCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		receipt, wsErr := ws.Request(ackCtx, "report.agent_log", c.nodeID, payload)
		cancel()
		if wsErr == nil && len(receipt.Raw) > 0 {
			var ack struct {
				Accepted bool   `json:"accepted"`
				BatchID  string `json:"batch_id"`
			}
			if json.Unmarshal(receipt.Raw, &ack) == nil && ack.Accepted && ack.BatchID == batch.ID {
				return nil
			}
			return errors.New("Agent 日志确认不匹配")
		}
		var remote *RemoteError
		if errors.As(wsErr, &remote) {
			return fmt.Errorf("Agent 日志上报失败：HTTP %d", remote.Code)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := "/api/v2/server/agent-log"
	if c.machineID > 0 && c.nodeID == 0 {
		endpoint = "/api/v2/server/machine/agent-log"
	}
	resp, err := c.doRequestContext(ctx, "POST", endpoint, body, "")
	if err != nil {
		return err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Agent 日志上报失败：HTTP %d", resp.StatusCode)
	}
	var result struct {
		Data struct {
			BatchID string `json:"batch_id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result) != nil || result.Data.BatchID != batch.ID {
		return errors.New("Agent 日志确认不匹配")
	}
	return nil
}
