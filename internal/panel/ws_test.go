package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWSClient_ReconnectOnDisconnect(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

	var mu sync.Mutex
	connectCount := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "" || r.Header.Get("Authorization") != "Bearer reconnect-token" || r.Header.Get("X-YZ-Machine-ID") != "1" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}

		mu.Lock()
		connectCount++
		count := connectCount
		mu.Unlock()

		// Send auth.success
		conn.WriteJSON(wsMessage{Event: "auth.success"})
		conn.WriteJSON(wsMessage{Event: "sync.ready"})

		// Close immediately on first connection to trigger reconnect
		if count == 1 {
			conn.Close()
			return
		}

		// Keep second connection alive
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "http://")
	ws := NewWSClient("ws://"+host, "reconnect-token", WSClientConfig{MachineID: 1}, func(WSEvent) {}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go ws.Run(ctx)

	// Wait for reconnection
	deadline := time.After(4 * time.Second)
	for {
		mu.Lock()
		n := connectCount
		mu.Unlock()
		if n >= 2 && ws.IsConnected() {
			break
		}
		select {
		case <-deadline:
			mu.Lock()
			t.Fatalf("expected at least 2 connections, got %d", connectCount)
			mu.Unlock()
		case <-time.After(100 * time.Millisecond):
		}
	}

	if !ws.IsConnected() {
		t.Error("expected IsConnected() = true after reconnect")
	}
}

func TestWSClient_FallbackWhenNoServer(t *testing.T) {
	ws := NewWSClient("ws://127.0.0.1:19999", "fallback-token", WSClientConfig{MachineID: 1}, func(WSEvent) {}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	go ws.Run(ctx)

	time.Sleep(500 * time.Millisecond)
	if ws.IsConnected() {
		t.Error("expected IsConnected() = false when no server")
	}
}

func TestMachineDeletedHintMatchesAuthenticatedSocketOnce(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-YZ-Machine-ID") == "" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.WriteJSON(wsMessage{Event: "auth.success"})
		conn.WriteJSON(wsMessage{Event: "sync.ready"})
		for _, id := range []int{9, 7, 7} {
			data, _ := json.Marshal(map[string]int{"machine_id": id})
			conn.WriteJSON(wsMessage{Event: WSEventMachineDeleted, Data: data})
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		name                string
		machine, node, want int
	}{{"machine", 7, 0, 1}, {"other", 10, 0, 0}, {"node", 0, 7, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			hints := 0
			client := NewWSClient("ws"+strings.TrimPrefix(server.URL, "http"), "fixture", WSClientConfig{MachineID: tc.machine}, func(e WSEvent) {
				if e.Type == WSEventMachineDeleted {
					hints++
				}
			}, nil)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			_ = client.connect(ctx)
			if hints != tc.want {
				t.Fatalf("got %d hints, want %d", hints, tc.want)
			}
		})
	}
}
