package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/agentcli"
	"github.com/P0me1oo/YZ-Agent/internal/service"
	"github.com/P0me1oo/YZ-Agent/internal/timesync"
)

type healthTracker struct {
	mu         sync.RWMutex
	components map[string]agentcli.BindingHealth
	clock      *timesync.Manager
	idle       bool
}

type healthSnapshot struct {
	Status   string                            `json:"status"`
	Total    int                               `json:"total"`
	Running  int                               `json:"running"`
	Starting int                               `json:"starting"`
	Failed   int                               `json:"failed"`
	Clock    timesync.Snapshot                 `json:"clock"`
	Bindings map[string]agentcli.BindingHealth `json:"bindings,omitempty"`

	componentsReady bool
}

func newHealthTracker() *healthTracker {
	return &healthTracker{}
}

func (h *healthTracker) reset(componentIDs []string) {
	h.mu.Lock()
	h.components = make(map[string]agentcli.BindingHealth, len(componentIDs))
	h.idle = false
	for _, id := range componentIDs {
		h.components[id] = agentcli.BindingHealth{Status: string(service.RuntimeStarting)}
	}
	h.mu.Unlock()
}

func (h *healthTracker) waitForBinding() {
	h.mu.Lock()
	h.components = nil
	h.idle = true
	h.mu.Unlock()
}

func (h *healthTracker) set(componentID string, status service.RuntimeStatus) {
	h.mu.Lock()
	state := h.components[componentID]
	state.Status = string(status)
	h.components[componentID] = state
	h.mu.Unlock()
}

func (h *healthTracker) confirm(componentID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.components[componentID]
	state.Heartbeat = true
	h.components[componentID] = state
}

func (h *healthTracker) setClock(clock *timesync.Manager) {
	h.mu.Lock()
	h.clock = clock
	h.mu.Unlock()
}

func (h *healthTracker) snapshot() healthSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()

	snapshot := healthSnapshot{Total: len(h.components), Bindings: maps.Clone(h.components)}
	for _, state := range h.components {
		switch service.RuntimeStatus(state.Status) {
		case service.RuntimeRunning:
			snapshot.Running++
		case service.RuntimeFailed:
			snapshot.Failed++
		default:
			snapshot.Starting++
		}
	}
	if h.clock != nil {
		snapshot.Clock = h.clock.Snapshot()
	} else {
		snapshot.Clock = timesync.Default().Snapshot()
	}
	snapshot.componentsReady = snapshot.Total > 0 && snapshot.Running == snapshot.Total
	switch {
	case h.idle:
		snapshot.Status = "unbound"
	case snapshot.Failed > 0:
		snapshot.Status = "degraded"
	case !snapshot.componentsReady:
		snapshot.Status = "starting"
	case snapshot.Clock.Required && snapshot.Clock.Status != timesync.StatusNormal:
		snapshot.Status = "degraded"
	case snapshot.componentsReady:
		snapshot.Status = "ok"
	default:
		snapshot.Status = "starting"
	}
	return snapshot
}

func (h *healthTracker) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	snapshot := h.snapshot()
	w.Header().Set("Content-Type", "application/json")
	if snapshot.Status != "unbound" && (!snapshot.componentsReady || snapshot.Failed > 0) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(snapshot)
}
