package kernel

import (
	"net/netip"
	"slices"
	"testing"
)

func TestPrivateDestinationCIDRsAndIsPublicDestination(t *testing.T) {
	cidrs := PrivateDestinationCIDRs()
	for _, required := range []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"::/127",
		"fc00::/7",
		"fe80::/10",
	} {
		if !slices.Contains(cidrs, required) {
			t.Fatalf("PrivateDestinationCIDRs 缺少 %s", required)
		}
	}

	// 修改返回切片不应污染内部定义。
	cidrs[0] = "mutated"
	if PrivateDestinationCIDRs()[0] != "0.0.0.0/8" {
		t.Fatal("PrivateDestinationCIDRs 未返回独立副本")
	}

	for _, blocked := range []string{
		"0.0.0.0",
		"0.1.2.3",
		"10.0.0.1",
		"100.64.0.1",
		"127.0.0.1",
		"169.254.1.1",
		"172.16.0.1",
		"192.0.0.1",
		"192.168.1.1",
		"198.18.0.1",
		"::",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:10.0.0.1",
		"fc00::1",
		"fe80::1",
	} {
		if IsPublicDestination(netip.MustParseAddr(blocked)) {
			t.Fatalf("私网或保留地址 %s 不应判定为公网地址", blocked)
		}
	}

	for _, allowed := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !IsPublicDestination(netip.MustParseAddr(allowed)) {
			t.Fatalf("公网地址 %s 应被放行", allowed)
		}
	}
}
