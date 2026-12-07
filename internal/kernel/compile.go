package kernel

import (
	"encoding/base64"
	"net/netip"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/model"
)

// SS2022KeySize 返回 Shadowsocks 2022 加密方法所需的原始密钥字节长度。
func SS2022KeySize(cipher string) (int, bool) {
	switch cipher {
	case "2022-blake3-aes-128-gcm":
		return 16, true
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		return 32, true
	default:
		return 0, false
	}
}

// DeriveSS2022UserKey 按面板订阅派生规则生成定长 Base64 用户密钥。
// 当 UUID 短于目标字节数时自动尾部补零，消除短凭据导致密钥长度校验失败的问题。
func DeriveSS2022UserKey(uuid string, size int) string {
	if size <= 0 {
		return ""
	}
	if size <= 32 {
		var buf [32]byte
		copy(buf[:size], uuid)
		return base64.StdEncoding.EncodeToString(buf[:size])
	}
	buf := make([]byte, size)
	copy(buf, uuid)
	return base64.StdEncoding.EncodeToString(buf)
}

// ParsedPanelRoute 保存双内核共享的面板路由分类结果。
type ParsedPanelRoute struct {
	Conditions    model.RouteConditions
	HasAddress    bool
	FullDomains   []string
	SuffixDomains []string
	SingBoxCIDRs  []string
	GeoSites      []string
	GeoIPs        []string
	XrayDomains   []string
	XrayIPs       []string
}

// ParsePanelRoute 校验并分类解析一条面板路由规则。
// ok=false 且 err==nil 表示规则为空或目标地址全部无效，调用方应静默跳过。
func ParsePanelRoute(rule model.RouteRule) (ParsedPanelRoute, bool, error) {
	conditions, err := model.PanelRouteConditions(rule)
	if err != nil {
		return ParsedPanelRoute{}, false, err
	}
	out := ParsedPanelRoute{Conditions: conditions}
	var xrayDomains []string

	for _, item := range rule.Match {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		out.HasAddress = true
		switch {
		case strings.HasPrefix(item, "geosite:"):
			out.GeoSites = append(out.GeoSites, item)
		case strings.HasPrefix(item, "geoip:"):
			out.GeoIPs = append(out.GeoIPs, item)
			out.XrayIPs = append(out.XrayIPs, item)
		case strings.HasPrefix(item, "full:"):
			if host := strings.TrimSpace(strings.TrimPrefix(item, "full:")); host != "" {
				out.FullDomains = append(out.FullDomains, host)
				xrayDomains = append(xrayDomains, "full:"+host)
			}
		case strings.HasPrefix(item, "domain:"):
			if suffix := strings.TrimSpace(strings.TrimPrefix(item, "domain:")); suffix != "" {
				out.SuffixDomains = append(out.SuffixDomains, suffix)
				xrayDomains = append(xrayDomains, "domain:"+suffix)
			}
		default:
			if addr, addrErr := netip.ParseAddr(item); addrErr == nil {
				out.SingBoxCIDRs = append(out.SingBoxCIDRs, netip.PrefixFrom(addr, addr.BitLen()).String())
				out.XrayIPs = append(out.XrayIPs, addr.String())
				continue
			}
			if strings.Contains(item, "/") {
				out.SingBoxCIDRs = append(out.SingBoxCIDRs, item)
				out.XrayIPs = append(out.XrayIPs, item)
				continue
			}
			if suffix := strings.TrimSpace(strings.TrimPrefix(item, "*.")); suffix != "" {
				out.SuffixDomains = append(out.SuffixDomains, suffix)
				xrayDomains = append(xrayDomains, "domain:"+suffix)
			}
		}
	}

	out.XrayDomains = make([]string, 0, len(out.GeoSites)+len(xrayDomains))
	out.XrayDomains = append(out.XrayDomains, out.GeoSites...)
	out.XrayDomains = append(out.XrayDomains, xrayDomains...)

	if out.HasAddress && len(out.XrayDomains) == 0 && len(out.XrayIPs) == 0 {
		return ParsedPanelRoute{}, false, nil
	}
	if !out.HasAddress && conditions.Empty() {
		return ParsedPanelRoute{}, false, nil
	}
	return out, true, nil
}

// PanelRouteOutbound 解析面板路由动作对应的目标出站标签。
// allowDNS 控制是否将未指定 ActionValue 的 dns 动作路由到 dns-out（sing-box 支持，Xray 回退 block）。
func PanelRouteOutbound(rule model.RouteRule, allowDNS bool) string {
	if rule.Action == "block" && rule.ID > 0 {
		return model.PanelBlockTag(rule.ID)
	}
	switch rule.Action {
	case "direct":
		return "direct"
	case "proxy":
		if rule.ActionValue != "" {
			return rule.ActionValue
		}
		return "block"
	case "dns":
		if allowDNS {
			if rule.ActionValue != "" {
				return rule.ActionValue
			}
			return "dns-out"
		}
		return "block"
	default:
		return "block"
	}
}

// CustomRouteOutbound 解析结构化自定义路由动作对应的出站标签。
func CustomRouteOutbound(action model.RouteAction) string {
	switch action.Type {
	case "direct":
		return "direct"
	case "route":
		if action.Target != "" {
			return action.Target
		}
		return "block"
	default:
		return "block"
	}
}

// SplitPortSpecs 将端口条件拆分为离散端口号与冒号分隔的端口区间（用于 sing-box port / port_range）。
func SplitPortSpecs(values []string) (ports []int, ranges []string) {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if strings.ContainsAny(value, ":-") {
			ranges = append(ranges, strings.ReplaceAll(value, "-", ":"))
			continue
		}
		if port, err := strconv.Atoi(value); err == nil {
			ports = append(ports, port)
		}
	}
	return ports, ranges
}

// CopyStrings 返回字符串切片的独立副本，空切片返回 nil。
func CopyStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}
