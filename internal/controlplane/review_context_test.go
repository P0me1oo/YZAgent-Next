package controlplane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSnapshotPollingHonorsCancellationBeforeAndDuringRequest(t *testing.T) {
	for _, phase := range []string{"before", "during"} {
		t.Run(phase, func(t *testing.T) {
			var calls atomic.Int32
			entered, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v2/server/realtime/sync" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				calls.Add(1)
				entered <- struct{}{}
				<-r.Context().Done()
				canceled <- struct{}{}
			}))
			defer server.Close()
			for name, cp := range snapshotControlPlanes(server.URL) {
				t.Run(name, func(t *testing.T) {
					calls.Store(0)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					if phase == "before" {
						cancel()
					}
					done := make(chan error, 1)
					go func() { _, err := cp.Poll(ctx); done <- err }()
					if phase == "during" {
						<-entered
						cancel()
					}
					select {
					case err := <-done:
						if !errors.Is(err, context.Canceled) {
							t.Fatal(err)
						}
					case <-time.After(time.Second):
						t.Fatal("对账请求忽略取消")
					}
					if phase == "before" && calls.Load() != 0 {
						t.Fatal("已取消仍发送 HTTP")
					}
					if phase == "during" {
						select {
						case <-canceled:
						case <-time.After(time.Second):
							t.Fatal("在途请求未取消")
						}
						if calls.Load() != 1 {
							t.Fatal("取消后不应继续发送请求")
						}
					}
				})
			}
		})
	}
}
