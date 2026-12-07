package kernel

import (
	"net/netip"
	"slices"
)

// privateDestinationCIDRs 是直连出站与默认路由禁止访问的本机、内网和保留地址。
var privateDestinationCIDRs = []string{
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
}

var privateDestinationPrefixes = func() []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(privateDestinationCIDRs))
	for _, value := range privateDestinationCIDRs {
		prefixes = append(prefixes, netip.MustParsePrefix(value))
	}
	return prefixes
}()

// PrivateDestinationCIDRs 返回直连出站与默认路由拦截的私网及保留网段副本。
func PrivateDestinationCIDRs() []string {
	return slices.Clone(privateDestinationCIDRs)
}

// IsPublicDestination 判断目标地址是否为允许直连访问的公网单播地址。
func IsPublicDestination(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range privateDestinationPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
