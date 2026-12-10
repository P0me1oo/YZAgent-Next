package devicegate

import (
	"context"
	"errors"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

var (
	ErrSessionLost      = errors.New("设备来源会话已失效")
	ErrNotReady         = errors.New("设备来源协调尚未就绪")
	ErrRevoked          = errors.New("设备来源已被替换")
	ErrSnapshotRequired = errors.New("设备状态需要完整核对")
)

type BeginReply struct {
	Run        string `json:"run"`
	LeaseCache int    `json:"lease_cache"`
}

type AdmissionRequest struct {
	LeaseCache int       `json:"lease_cache,omitempty"`
	Run        string    `json:"run"`
	Sequence   uint64    `json:"sequence"`
	UserID     int       `json:"user_id"`
	IP         string    `json:"ip"`
	Snapshot   *Snapshot `json:"snapshot,omitempty"`
}

type AdmissionReply struct {
	ConfirmedSequence uint64               `json:"confirmed_sequence,omitempty"`
	ConfirmedAt       int64                `json:"confirmed_at"`
	ExpiresAt         int64                `json:"expires_at"`
	ServerTime        int64                `json:"server_time"`
	Status            string               `json:"status"`
	Lease             string               `json:"lease"`
	Limit             int                  `json:"limit"`
	Observed          int                  `json:"observed"`
	Reason            string               `json:"reason"`
	Revoked           []Revocation         `json:"revoked"`
	LimitSnapshot     *model.LimitSnapshot `json:"limit_snapshot,omitempty"`
	Sync              *SyncReply           `json:"sync,omitempty"`
}

type Source struct {
	UserID          int    `json:"user_id"`
	IP              string `json:"ip"`
	Lease           string `json:"lease"`
	ConnectSequence uint64 `json:"connect_sequence"`
	AgeMS           int64  `json:"age_ms"`
}

type PermissionVersion struct {
	Config int64 `json:"config"`
	Users  int64 `json:"users"`
}

type Snapshot struct {
	Policy     PermissionVersion `json:"permission_version,omitzero"`
	Mode       string            `json:"mode,omitempty"`
	Base       uint64            `json:"base_sequence,omitempty"`
	Removed    []string          `json:"removed,omitempty"`
	change     uint64
	generation uint64
	LeaseCache int          `json:"lease_cache,omitempty"`
	Run        string       `json:"run"`
	Sequence   uint64       `json:"sequence"`
	Pending    []uint64     `json:"pending"`
	Sources    []Source     `json:"sources"`
	Retired    []Revocation `json:"retired"`
}

type SyncReply struct {
	Policy     PermissionVersion `json:"permission_version,omitzero"`
	Base       uint64            `json:"base_sequence"`
	Partial    bool              `json:"partial"`
	Idle       []Revocation      `json:"idle,omitempty"`
	LeaseCache int               `json:"lease_cache"`
	ServerTime int64             `json:"server_time"`
	Leases     []Lease           `json:"leases"`
	Run        string            `json:"run"`
	Sequence   uint64            `json:"sequence"`
	Revoked    []Revocation      `json:"revoked"`
}

type Lease struct {
	ConfirmedSequence uint64 `json:"confirmed_sequence,omitempty"`
	UserID            int    `json:"user_id"`
	IP                string `json:"ip"`
	Lease             string `json:"lease"`
	ConfirmedAt       int64  `json:"confirmed_at"`
	ExpiresAt         int64  `json:"expires_at"`
}

type Revocation struct {
	Run               string `json:"run,omitempty"`
	ConfirmedSequence uint64 `json:"confirmed_sequence,omitempty"`
	UserID            int    `json:"user_id"`
	IP                string `json:"ip"`
	Lease             string `json:"lease"`
}

type Remote interface {
	DeviceHandoverSupported() bool
	BeginDeviceSession(context.Context, string) (BeginReply, error)
	AdmitDeviceSource(context.Context, AdmissionRequest) (AdmissionReply, error)
	SyncDeviceSession(context.Context, Snapshot) (SyncReply, error)
}

type DeniedError struct {
	Limit, Observed int
	Reason          string
	Snapshot        *model.LimitSnapshot
}

func (*DeniedError) Error() string { return "设备来源名额暂不可用" }
