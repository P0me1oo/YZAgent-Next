package model

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

// RelayUserName 生成仅用于核心内部选路的账号名，不包含可用于认证的原始凭据。
func RelayUserName(user UserSpec, routeID int) string {
	digest := sha256.Sum256([]byte(user.UUID))
	return fmt.Sprintf("relay-u%d-r%d-%x", user.ID, routeID, digest[:16])
}

func RelayCredential(user UserSpec, route int) string {
	if len(user.UUID) != 36 {
		return ""
	}
	return user.UUID[:14] + fmt.Sprintf("%04x", route) + user.UUID[18:]
}

// Hash the complete route identity; truncating UUID text loses route bits with AES-128.
func RelayShadowsocksKey(credential, cipher string) string {
	if !strings.HasPrefix(cipher, "2022-") {
		return credential
	}
	key := sha256.Sum256([]byte(credential))
	size := 32
	if cipher == "2022-blake3-aes-128-gcm" {
		size = 16
	}
	return base64.StdEncoding.EncodeToString(key[:size])
}

// ValidateRelayUsers prevents route-byte replacement from merging two accounts.
func ValidateRelayUsers(n *NodeSpec, users []UserSpec) error {
	if !n.IsRelayEntry() {
		return nil
	}
	seen := make(map[string]int, len(users))
	ids := make(map[int]bool, len(users))
	for _, user := range users {
		if !validRelayUUID(user.UUID) || user.ID <= 0 {
			return fmt.Errorf("invalid relay user identity for user %d", user.ID)
		}
		if ids[user.ID] {
			return fmt.Errorf("duplicate relay user ID %d", user.ID)
		}
		ids[user.ID] = true
		identity := strings.ToLower(RelayCredential(user, 0))
		if previous, exists := seen[identity]; exists {
			return fmt.Errorf("relay identities collide for users %d and %d", previous, user.ID)
		}
		seen[identity] = user.ID
	}
	return nil
}
