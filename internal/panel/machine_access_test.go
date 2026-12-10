package panel

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func TestVerifyMachineAccess(t *testing.T) {
	token := rand.Text()
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"empty machine", 200, `{"machine_id":1,"nodes":[]}`, ""},
		{"different machine", 200, `{"machine_id":2}`, "未确认"},
		{"unrelated success response", 200, `{}`, "未确认"},
		{"unauthorized", 403, token, "403"},
		{"rate limited", 429, token, "429"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v2/server/machine/nodes" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-YZ-Machine-ID") != "1" {
					t.Error("unexpected discovery request")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer s.Close()
			err := VerifyMachineAccess(t.Context(), config.PanelConfig{URL: s.URL, MachineID: 1, Token: token})
			if (err != nil) != (tc.want != "") || err != nil && (!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), token)) {
				t.Fatalf("unexpected result for %s", tc.name)
			}
		})
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now())
	defer cancel()
	if err := VerifyMachineAccess(ctx, config.PanelConfig{URL: "http://127.0.0.1:1", MachineID: 1, Token: token}); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout, got %v", err)
	}
}
