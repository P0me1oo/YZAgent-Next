package kernel

import (
	"net/netip"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

// ProxyProtocolPrefixesForNode 返回允许发送 PROXY 协议头的可信来源网段。
// 除本地调度入口 BalancerReceiver 外，未启用访问策略或未配置有效 TrustedProxyIPs 时一律不信任外部代理头。
func ProxyProtocolPrefixesForNode(node *model.NodeSpec) []netip.Prefix {
	if node == nil {
		return nil
	}
	if node.BalancerReceiver != nil && node.AccessPolicyVersion <= 0 {
		var prefixes []netip.Prefix
		for _, value := range node.BalancerReceiver.TrustedAddresses {
			address, err := netip.ParseAddr(value)
			if err != nil {
				continue
			}
			address = address.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(address, address.BitLen()))
		}
		return prefixes
	}
	if !node.GetProxyProtocol() || node.AccessPolicyVersion <= 0 || len(node.TrustedProxyIPs) == 0 {
		return nil
	}
	var prefixes []netip.Prefix
	for _, value := range node.TrustedProxyIPs {
		if ip, err := netip.ParseAddr(value); err == nil {
			ip = ip.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
		} else if p, err := netip.ParsePrefix(value); err == nil {
			prefixes = append(prefixes, p.Masked())
		}
	}
	if len(prefixes) == 0 {
		return nil
	}
	return prefixes
}
