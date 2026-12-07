package model

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/sourcepolicy"
)

func TestDirectWireGuardMappingAndSourcePolicy(t *testing.T) {
	key, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	input := &NodeSpec{Protocol: "wireguard", KernelType: "singbox", WireGuard: &WireGuardConfig{PrivateKey: base64.StdEncoding.EncodeToString(key.Bytes()), Address: []string{"10.0.0.1/32"}, MTU: 1420}, SourcePolicy: &sourcepolicy.Policy{BlockCN: true}}
	spec := input.Clone()
	if err := ValidateNodeSpec(spec, KernelConfig{Type: "singbox"}); err != nil {
		t.Fatal(err)
	}
	input.WireGuard.Address[0] = "10.0.0.9/32"
	if spec.WireGuard.Address[0] != "10.0.0.1/32" {
		t.Fatal("节点隧道地址被共享修改")
	}
	users := []UserSpec{{ID: 1, WireGuard: &WireGuardPeer{PublicKey: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), Address: []string{"10.0.0.2/32"}, ExpiresAt: 2000000000}}}
	models := CloneUsers(users)
	users[0].WireGuard.Address[0] = "10.0.0.8/32"
	if models[0].WireGuard.ExpiresAt != users[0].WireGuard.ExpiresAt || models[0].WireGuard.Address[0] != "10.0.0.2/32" {
		t.Fatal("克隆用户身份时没有独立复制地址")
	}
	for _, address := range []string{"0.0.0.0/0", "10.0.0.0/24", "8.8.8.8/32"} {
		spec.WireGuard.Address = []string{address}
		if ValidateDirectWireGuard(spec) == nil {
			t.Fatal("非法隧道地址被接受")
		}
	}
}
