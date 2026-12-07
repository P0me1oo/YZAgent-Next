package binding

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
)

func TestProofVerifyAndConfirmationMatches(t *testing.T) {
	panelURL := "https://panel.example.com/"
	token := rand.Text()
	nonce := Challenge(panelURL)
	if len(nonce) != 64 {
		t.Fatalf("expected 64-char hex nonce, got %q", nonce)
	}
	if Challenge("http://panel.example.com") != "" {
		t.Fatal("non-loopback plain HTTP must not issue challenge")
	}
	if Challenge("http://127.0.0.1:8080") == "" || Challenge("http://localhost:8080") == "" {
		t.Fatal("loopback HTTP must issue challenge")
	}

	sign := func(id int, n, secret string) string {
		key := sha256.Sum256([]byte(secret))
		mac := hmac.New(sha256.New, key[:])
		fmt.Fprintf(mac, "yz-agent-machine-deleted-v1\n%d\n%s", id, n)
		return hex.EncodeToString(mac.Sum(nil))
	}

	for _, tc := range []struct {
		name  string
		proof *Proof
		want  bool
	}{
		{"deleted", &Proof{Version: 1, MachineID: 117, State: "deleted", Nonce: nonce, MAC: sign(117, nonce, token)}, true},
		{"nil", nil, false},
		{"disabled", &Proof{Version: 1, MachineID: 117, State: "disabled", Nonce: nonce, MAC: sign(117, nonce, token)}, false},
		{"wrong_id", &Proof{Version: 1, MachineID: 118, State: "deleted", Nonce: nonce, MAC: sign(118, nonce, token)}, false},
		{"replayed", &Proof{Version: 1, MachineID: 117, State: "deleted", Nonce: "previous", MAC: sign(117, "previous", token)}, false},
		{"wrong_token", &Proof{Version: 1, MachineID: 117, State: "deleted", Nonce: nonce, MAC: sign(117, nonce, rand.Text())}, false},
		{"wrong_version", &Proof{Version: 2, MachineID: 117, State: "deleted", Nonce: nonce, MAC: sign(117, nonce, token)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf, ok := tc.proof.Verify(panelURL, 117, token, nonce)
			if ok != tc.want {
				t.Fatalf("Verify() ok=%v, want %v", ok, tc.want)
			}
			if ok && !conf.Matches("https://panel.example.com", 117, token) {
				t.Fatal("valid confirmation must match normalized panel URL")
			}
			if conf.Matches("https://panel.example.com", 118, token) || conf.Matches("https://other.example.com", 117, token) || conf.Matches(panelURL, 117, "other") {
				t.Fatal("confirmation matched wrong identity")
			}
		})
	}
}
