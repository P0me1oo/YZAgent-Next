package panel

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/devicegate"
)

func (c *Client) SetDevicePermissionManager(manager *devicegate.Manager) {
	c.deviceManager.Store(manager)
}

func (c *Client) DeviceHandoverSupported() bool { return c.policy().deviceHandover.Load() }

func deviceRequest[T any](c *Client, ctx context.Context, action string, data map[string]interface{}) (T, error) {
	// 沿用业务序号和快照重试，锁繁忙不能变成新申请或延长调用方的截止时间。
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for attempt := 0; ; attempt++ {
		result, err := deviceRequestOnce[T](c, ctx, action, data)
		var remote *RemoteError
		if !errors.As(err, &remote) || (remote.Code != http.StatusServiceUnavailable && remote.Code != http.StatusTooManyRequests) {
			return result, err
		}
		delay := time.Duration((100<<min(attempt, 3))+rand.IntN(100)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			var empty T
			return empty, ctx.Err()
		case <-timer.C:
		}
	}
}

func deviceRequestOnce[T any](c *Client, ctx context.Context, action string, data map[string]interface{}) (T, error) {
	var empty T
	if c.policy().deviceHandoverWS.Load() {
		if ws := c.realtimeSocket(); ws != nil {
			ackCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			receipt, err := ws.Request(ackCtx, "device."+action, c.nodeID, data)
			cancel()
			if err == nil && receipt.Accepted {
				if result, decodeErr := decodeDeviceReply[T](receipt.Result); decodeErr == nil {
					return result, nil
				}
			}
			var remote *RemoteError
			if errors.As(err, &remote) {
				return empty, deviceError(err)
			}
			if ctx.Err() != nil {
				return empty, ctx.Err()
			}
		}
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	err := c.realtimeHTTP(ctx, http.MethodPost, "/api/v2/server/device-handover/"+action, data, &response)
	if err != nil {
		return empty, deviceError(err)
	}
	return decodeDeviceReply[T](response.Data)
}

func decodeDeviceReply[T any](data json.RawMessage) (T, error) {
	var result T
	if len(data) == 0 || string(data) == "null" {
		return result, errors.New("设备来源确认结果为空")
	}
	err := json.Unmarshal(data, &result)
	return result, err
}

func deviceError(err error) error {
	var remote *RemoteError
	if errors.As(err, &remote) && remote.Code == http.StatusPreconditionFailed {
		return devicegate.ErrSnapshotRequired
	}
	if errors.As(err, &remote) && remote.Code == http.StatusConflict {
		return devicegate.ErrSessionLost
	}
	return err
}

func (c *Client) BeginDeviceSession(ctx context.Context, run string) (devicegate.BeginReply, error) {
	payload := map[string]interface{}{"run": run}
	payload["lease_cache"] = 1
	return deviceRequest[devicegate.BeginReply](c, ctx, "begin", payload)
}

func (c *Client) AdmitDeviceSource(ctx context.Context, request devicegate.AdmissionRequest) (devicegate.AdmissionReply, error) {
	payload := map[string]interface{}{
		"run": request.Run, "sequence": request.Sequence, "user_id": request.UserID, "ip": request.IP,
	}
	if request.Snapshot == nil {
		return devicegate.AdmissionReply{}, errors.New("设备准入需要当前节点的完整快照")
	}
	payload["snapshot"] = request.Snapshot
	payload["lease_cache"] = 1
	reply, err := deviceRequest[devicegate.AdmissionReply](c, ctx, "admit", payload)
	if err == nil && reply.Sync == nil {
		return devicegate.AdmissionReply{}, errors.New("面板未确认设备准入快照")
	}
	return reply, err
}

func (c *Client) SyncDeviceSession(ctx context.Context, snapshot devicegate.Snapshot) (devicegate.SyncReply, error) {
	payload := map[string]interface{}{
		"run": snapshot.Run, "sequence": snapshot.Sequence, "mode": snapshot.Mode,
	}
	if snapshot.Mode == "check" {
		payload["permission_version"] = snapshot.Policy
	}
	if snapshot.Mode != "renew" && snapshot.Mode != "check" && snapshot.Mode != "observe" {
		payload["pending"], payload["sources"] = snapshot.Pending, snapshot.Sources
	}
	if snapshot.Base != 0 {
		payload["base_sequence"] = snapshot.Base
	}
	if len(snapshot.Removed) > 0 {
		payload["removed"] = snapshot.Removed
	}
	if snapshot.Retired != nil {
		payload["retired"] = snapshot.Retired
	}
	payload["lease_cache"] = 1
	return deviceRequest[devicegate.SyncReply](c, ctx, "sync", payload)
}
