package model

import (
	"encoding/base64"
	"testing"
)

func TestRelayShadowsocksIdentityKeepsEveryRouteBit(t *testing.T) {
	user := UserSpec{UUID: "01234567-89ab-4cde-8fab-0123456789ab"}
	for _, cipher := range []string{"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm"} {
		t.Run(cipher, func(t *testing.T) {
			keys := map[string]bool{}
			for _, route := range []int{1, 2, 255, 256, 65535} {
				key := RelayShadowsocksKey(RelayCredential(user, route), cipher)
				if keys[key] {
					t.Fatal("different authorized routes share a key")
				}
				keys[key] = true
				raw, err := base64.StdEncoding.DecodeString(key)
				want := 32
				if cipher == "2022-blake3-aes-128-gcm" {
					want = 16
				}
				if err != nil || len(raw) != want {
					t.Fatal("invalid SS2022 user key")
				}
			}
		})
	}
}
