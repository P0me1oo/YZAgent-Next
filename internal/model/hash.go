package model

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"slices"
	"sort"
)

// ConfigHash returns a deterministic SHA-256 digest of all node settings except
// out-of-band scheduling probe targets (which update independently of listeners).
func (n *NodeSpec) ConfigHash() string {
	if n == nil {
		return ""
	}
	c := *n
	c.RateVersion = ""
	c.SchedulingTargets = nil
	return marshalSHA256(&c)
}

// KernelHash returns the authoritative SHA-256 digest of kernel-relevant node
// settings, stripping non-kernel fields (SchedulingTargets, HealthCheck except
// an active probe identity, CertificateRenew, PortHopping, and Relay.Firewall).
func (n *NodeSpec) KernelHash() string {
	if n == nil {
		return ""
	}
	c := *n
	c.SchedulingTargets = nil
	c.HealthCheck = nil
	if id := n.HealthProbeIdentity(); id != nil {
		c.HealthCheck = &HealthCheckConfig{Enabled: true, Identity: id}
	}
	c.CertificateRenew = ""
	c.PortHopping = ""
	if n.Relay != nil {
		relay := *n.Relay
		relay.Firewall = nil
		c.Relay = &relay
	}
	return marshalSHA256(&c)
}

func marshalSHA256(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashUsers returns a deterministic SHA-256 hex digest of a UserSpec list using
// direct binary encoding without any json.Marshal allocations.
func HashUsers(users []UserSpec) string {
	sorted := make([]UserSpec, len(users))
	copy(sorted, users)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ID != sorted[j].ID {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].UUID < sorted[j].UUID
	})

	h := sha256.New()
	var buf [9]byte
	var routeScratch [16]int
	for _, u := range sorted {
		writeUint64(h, &buf, uint64(u.ID))
		writeLenString(h, &buf, u.UUID)
		writeUint64(h, &buf, uint64(u.SpeedLimit))
		writeUint64(h, &buf, uint64(u.DeviceLimit))
		writeUint64(h, &buf, uint64(u.ConnLimit))
		writeUint64(h, &buf, uint64(u.ConnRateLimit))

		if u.AutoSpeedLimit == nil {
			buf[0] = 0
			h.Write(buf[:1])
		} else {
			if u.AutoSpeedLimit.Enabled {
				buf[0] = 2
			} else {
				buf[0] = 1
			}
			h.Write(buf[:1])
			writeLenString(h, &buf, u.AutoSpeedLimit.Mode)
			writeLenString(h, &buf, u.AutoSpeedLimit.Direction)
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Threshold))
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Target))
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Duration))
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Window))
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Hits))
			writeUint64(h, &buf, uint64(u.AutoSpeedLimit.Hold))
		}

		writeRelayRoutesBinary(h, &buf, routeScratch[:0], u.RelayRoutes)

		if u.WireGuard == nil {
			buf[0] = 0
			h.Write(buf[:1])
		} else {
			buf[0] = 1
			h.Write(buf[:1])
			writeLenString(h, &buf, u.WireGuard.PublicKey)
			writeUint64(h, &buf, uint64(len(u.WireGuard.Address)))
			for _, addr := range u.WireGuard.Address {
				writeLenString(h, &buf, addr)
			}
			writeUint64(h, &buf, uint64(u.WireGuard.ExpiresAt))
		}
	}

	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

// WriteUserIdentitiesHash writes deterministic user identity + relay-route
// permissions to h without json.Marshal allocations.
func WriteUserIdentitiesHash(h hash.Hash, users []UserSpec) {
	sorted := make([]UserSpec, len(users))
	copy(sorted, users)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ID != sorted[j].ID {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].UUID < sorted[j].UUID
	})

	var buf [9]byte
	var routeScratch [16]int
	for _, u := range sorted {
		writeUint64(h, &buf, uint64(u.ID))
		writeLenString(h, &buf, u.UUID)
		writeRelayRoutesBinary(h, &buf, routeScratch[:0], u.RelayRoutes)
		if u.WireGuard == nil {
			buf[0] = 0
			h.Write(buf[:1])
		} else {
			buf[0] = 1
			h.Write(buf[:1])
			writeLenString(h, &buf, u.WireGuard.PublicKey)
			writeUint64(h, &buf, uint64(len(u.WireGuard.Address)))
			for _, addr := range u.WireGuard.Address {
				writeLenString(h, &buf, addr)
			}
			writeUint64(h, &buf, uint64(u.WireGuard.ExpiresAt))
		}
	}
}

func writeRelayRoutesBinary(h hash.Hash, buf *[9]byte, scratch []int, routes []int) {
	if routes == nil {
		buf[0] = 0
		h.Write(buf[:1])
		return
	}
	buf[0] = 1
	h.Write(buf[:1])
	if len(routes) == 0 {
		writeUint64(h, buf, 0)
		return
	}
	var copied []int
	if len(routes) <= cap(scratch) {
		copied = append(scratch, routes...)
	} else {
		copied = append([]int(nil), routes...)
	}
	slices.Sort(copied)
	copied = slices.Compact(copied)
	writeUint64(h, buf, uint64(len(copied)))
	for _, r := range copied {
		writeUint64(h, buf, uint64(r))
	}
}

func writeUint64(w io.Writer, buf *[9]byte, v uint64) {
	binary.LittleEndian.PutUint64(buf[:8], v)
	_, _ = w.Write(buf[:8])
}

func writeLenString(w io.Writer, buf *[9]byte, s string) {
	binary.LittleEndian.PutUint64(buf[:8], uint64(len(s)))
	_, _ = w.Write(buf[:8])
	_, _ = io.WriteString(w, s)
}
