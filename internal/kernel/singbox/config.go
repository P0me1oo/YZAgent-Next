package singbox

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/go-viper/mapstructure/v2"
)

// M is a shorthand for building JSON-like maps
type M = map[string]interface{}

func buildConfig(kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) (M, error) {
	return buildConfigContext(context.Background(), kcfg, nc, users, tc)
}

func buildConfigContext(ctx context.Context, kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) (M, error) {
	users = model.WithHealthProbeUsers(nc, users)
	if err := kernel.ValidateSourcePolicy(nc); err != nil {
		return nil, err
	}
	if kernel.NeedsGeoIPRules(nc.CustomRouteRules) || kernel.NeedsGeoSiteRules(nc.CustomRouteRules) {
		return nil, fmt.Errorf("sing-box 高级自定义路由请使用规则集或明确的域名和网段")
	}
	if nc.TLS == 2 && model.RealityProtectionEnabled(nc.TLSSettings["anti_abuse"]) {
		return nil, fmt.Errorf("此 Reality 防盗用选项需要 Xray 内核")
	}
	level, err := config.ResolveKernelLogLevel(kcfg.LogLevel, nc.KernelLogLevel)
	if err != nil {
		return nil, err
	}
	var outbounds []M
	tags := make(map[string]bool)

	// Panel-defined custom outbounds (structured, converted to sing-box native)
	for i, co := range nc.CustomOutbounds {
		outbound, err := outboundConfigToSingbox(co)
		if err != nil {
			return nil, fmt.Errorf("custom_outbounds[%d]: %w", i, err)
		}
		outbounds = append(outbounds, outbound)
		tags[strings.ToLower(co.Tag)] = true
	}

	// Static outbounds from local config file
	for _, co := range kcfg.CustomOutbound {
		tag, _ := co["tag"].(string)
		if tag != "" {
			tags[strings.ToLower(tag)] = true
		}
		outbounds = append(outbounds, M(co))
	}

	// Add default outbounds only if not already defined
	if !tags["direct"] {
		outbounds = append([]M{{"type": "direct", "tag": "direct"}}, outbounds...)
	}
	if !tags["block"] {
		outbounds = append(outbounds, M{"type": "block", "tag": "block"})
	}
	outbounds = append(outbounds, buildRelayOutbounds(nc)...)
	for _, rule := range nc.Routes {
		if rule.Action == "block" && rule.ID > 0 && !tags[model.PanelBlockTag(rule.ID)] {
			tags[model.PanelBlockTag(rule.ID)] = true
			outbounds = append(outbounds, M{"type": "block", "tag": model.PanelBlockTag(rule.ID)})
		}
	}

	logConfig := M{"level": level, "timestamp": true}
	if level == "disabled" {
		logConfig = M{"disabled": true}
	}
	cfg := M{
		"log":       logConfig,
		"outbounds": outbounds,
	}

	inboundNode := nc
	if nc.IsRelayEntry() && nc.Protocol == "vless" {
		copyNode := *nc
		copyNode.Network, _ = model.NormalizeRelayVLESSNetwork(nc.Network)
		inboundNode = &copyNode
	}
	inbound := buildInbound(inboundNode, users, tc)
	if nc.IsRelayLanding() {
		inbound = buildRelayLandingInbound(nc, tc)
	} else {
		configureRelayUsers(inbound, nc, users)
	}
	if inbound != nil {
		cfg["inbounds"] = []M{inbound}
	}
	if endpoints := buildRelayWireGuardEndpoints(nc); len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}

	// Merge panel routes and static config routes
	cfg["route"] = buildRoutes(nc.Routes, nc.CustomRouteRules, mergeRouteList(nc.CustomRoutes, kcfg.CustomRoute), buildRelayRoutingRules(nc, users)...)

	mergeCustomSingbox(cfg, kcfg)
	applySourcePolicy(cfg, nc)
	if err := prepareGeoRuleSetsContext(ctx, cfg, kcfg.GeoDataDir); err != nil {
		return nil, err
	}
	prepareDNSAccounting(cfg)
	// 原始输出交给受面板策略控制的运行日志出口，避免核心直接写标准错误或文件。
	cfg["log"].(M)["output"] = os.DevNull
	return cfg, nil
}

// outboundConfigToSingbox converts a structured OutboundConfig (from the panel)
// into a sing-box outbound object. sing-box uses a flat layout where all
// protocol-specific fields sit at the top level alongside "type" and "tag".
func outboundConfigToSingbox(oc model.OutboundConfig) (M, error) {
	// 直连与拦截：面板允许填 xray 的原生名，这里翻译成 sing-box 的名字。
	outboundType := oc.Protocol
	switch {
	case model.IsDirectOutbound(outboundType):
		outboundType = "direct"
	case model.IsBlockOutbound(outboundType):
		outboundType = "block"
	}

	m := M{
		"type": outboundType,
		"tag":  oc.Tag,
	}

	// Transform common protocol keys to sing-box native format
	// WireGuard: secret_key -> private_key; peers: endpoint -> address+port
	if oc.Protocol == "wireguard" {
		if sk, ok := oc.Settings["secret_key"]; ok {
			m["private_key"] = sk
		}
		if peers, ok := oc.Settings["peers"].([]any); ok {
			var wgPeers []M
			for _, p := range peers {
				if peerMap, ok := p.(map[string]any); ok {
					newPeer := M{}
					for k, v := range peerMap {
						if k == "endpoint" {
							if ep, ok := v.(string); ok {
								host, portStr, err := net.SplitHostPort(ep)
								if err == nil {
									newPeer["address"] = host
									port, _ := strconv.Atoi(portStr)
									newPeer["port"] = port
								} else {
									newPeer["address"] = ep
								}
							}
						} else {
							newPeer[k] = v
						}
					}
					wgPeers = append(wgPeers, newPeer)
				}
			}
			m["peers"] = wgPeers
		}

		// Copy any other top-level settings not handled above
		for k, v := range oc.Settings {
			if k != "secret_key" && k != "peers" {
				m[k] = v
			}
		}
	} else {
		for k, v := range oc.Settings {
			m[k] = v
		}
	}

	if oc.ProxyTag != "" {
		m["proxy_tag"] = oc.ProxyTag
	}
	if model.IsDirectOutbound(oc.Protocol) {
		if err := convertLegacyDirectOptions(m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func mergeRouteList(a, b []map[string]any) []map[string]any {
	res := make([]map[string]any, 0, len(a)+len(b))
	res = append(res, a...)
	res = append(res, b...)
	return res
}

func buildRoutes(panelRoutes []model.RouteRule, customRules []model.CustomRouteRule, custom []map[string]any, relayRules ...M) M {
	// 自定义规则优先；面板拦截先于中转，只有 IP 拦截需要提前解析。
	rules := []M{}
	var postResolveCustom []M

	// Structured custom routes now take the highest priority for panel-managed overrides.
	for _, rule := range customRules {
		if rule.Disabled {
			continue
		}
		for _, compiled := range compileCustomRouteRule(rule) {
			rules = append(rules, compiled)
			if _, needsAddress := compiled["ip_cidr"]; needsAddress {
				postResolveCustom = append(postResolveCustom, compiled)
			}
		}
	}

	// Raw custom routes remain the escape hatch, but no longer outrank structured rules.
	for _, cr := range custom {
		rules = append(rules, M(cr))
		if _, needsAddress := cr["ip_cidr"]; needsAddress {
			postResolveCustom = append(postResolveCustom, M(cr))
		}
	}

	// 自定义规则仍优先于默认拦截，按网段放行同样适用于域名解析后的地址。
	var privateV4, privateV6 []string
	for _, cidr := range privateDestinationCIDRs {
		if strings.Contains(cidr, ":") {
			privateV6 = append(privateV6, cidr)
		} else {
			privateV4 = append(privateV4, cidr)
		}
	}
	// 字面 IP 在中转选路之前就能判断；域名留到实际直连时再解析。
	rules = append(rules,
		M{"outbound": "block", "ip_cidr": privateV4},
		M{"outbound": "block", "ip_cidr": privateV6},
	)

	// 入口禁令先于中转。仅在禁令包含 IP 条件时提前解析目标域名。
	resolveBeforeRelay := kernel.BlockRoutesNeedIP(panelRoutes)
	if resolveBeforeRelay {
		rules = append(rules, M{"action": "resolve"})
		rules = append(rules, postResolveCustom...)
	}
	sniffProtocols := model.RouteSniffProtocols(panelRoutes)
	sniffAdded := false
	appendPanelRules := func(block bool) {
		for _, pr := range panelRoutes {
			if (pr.Action == "block") != block {
				continue
			}
			compiled := compilePanelRouteRule(pr)
			if !sniffAdded && len(sniffProtocols) > 0 && len(compiled) > 0 && compiled[0]["protocol"] != nil {
				rules = append(rules, M{"action": "sniff", "sniffer": sniffProtocols})
				sniffAdded = true
			}
			rules = append(rules, compiled...)
		}
	}
	appendPanelRules(true)
	// 没有 IP 禁令时，中转仍把原始域名交给落地解析。
	var directRelayRules []M
	for _, relayRule := range relayRules {
		if relayRule["outbound"] == "direct" {
			directRelayRules = append(directRelayRules, relayRule)
		} else {
			rules = append(rules, relayRule)
		}
	}
	// Domain-only exit routing must work without a local DNS answer. Resolve
	// first only when an earlier IP rule can affect first-match ordering.
	nonBlockBeforeResolve := !resolveBeforeRelay && !kernel.RoutesNeedIP(panelRoutes)
	if nonBlockBeforeResolve {
		appendPanelRules(false)
	}
	if !resolveBeforeRelay {
		rules = append(rules, M{"action": "resolve"})
		rules = append(rules, postResolveCustom...)
	}
	rules = append(rules,
		M{"outbound": "block", "ip_cidr": privateV4},
		M{"outbound": "block", "ip_cidr": privateV6},
	)
	if !nonBlockBeforeResolve {
		appendPanelRules(false)
	}
	// 入口自身线路的直连排在面板路由之后，入口绑定的路由才能作用于入口自身用户。
	rules = append(rules, directRelayRules...)

	return M{
		"final": "direct",
		"rules": rules,
	}
}

// compilePanelRouteRule 把一条面板路由编译为 sing-box 规则。
// 域名和 IP 各生成一条规则，二者任一命中即可；协议、端口和网络写入每条规则，必须同时满足。
// 只有附加条件时生成一条不限目标地址的规则；没有任何条件的路由不生成规则。
func compilePanelRouteRule(pr model.RouteRule) []M {
	conditions, err := model.PanelRouteConditions(pr)
	if err != nil {
		nlog.Core().Warn("sing-box: panel route skipped", "id", pr.ID, "error", err)
		return nil
	}

	var domains, fullDomains, cidrs, siteRefs, ipRefs []string
	hasAddress := false
	for _, item := range pr.Match {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		hasAddress = true
		if strings.HasPrefix(item, "geosite:") {
			siteRefs = append(siteRefs, item)
			continue
		}
		if strings.HasPrefix(item, "geoip:") {
			ipRefs = append(ipRefs, item)
			continue
		}
		item = strings.TrimSpace(strings.TrimPrefix(item, "*."))
		if item == "" {
			continue
		}
		if addr, err := netip.ParseAddr(item); err == nil {
			cidrs = append(cidrs, netip.PrefixFrom(addr, addr.BitLen()).String())
			continue
		}
		if strings.Contains(item, "/") {
			cidrs = append(cidrs, item)
			continue
		}
		if strings.HasPrefix(item, "full:") {
			fullDomains = append(fullDomains, strings.TrimPrefix(item, "full:"))
		} else {
			domains = append(domains, strings.TrimPrefix(item, "domain:"))
		}
	}
	// 填写的目标地址全部无效时整条跳过，不能退化成只按附加条件匹配。
	if hasAddress && len(domains)+len(fullDomains)+len(cidrs)+len(siteRefs)+len(ipRefs) == 0 {
		return nil
	}
	if !hasAddress && conditions.Empty() {
		return nil
	}

	outbound := "block"
	switch pr.Action {
	case "direct":
		outbound = "direct"
	case "dns":
		if pr.ActionValue != "" {
			outbound = pr.ActionValue
		} else {
			outbound = "dns-out"
		}
	case "proxy":
		if pr.ActionValue != "" {
			outbound = pr.ActionValue
		}
	}
	newRule := func() M {
		if pr.Action == "block" && pr.ID > 0 {
			outbound = model.PanelBlockTag(pr.ID)
		}
		compiled := M{"outbound": outbound}
		if len(conditions.Protocols) > 0 {
			compiled["protocol"] = copyStrings(conditions.Protocols)
		}
		if len(conditions.Ports) > 0 {
			ports, portRanges := splitPorts(conditions.Ports)
			if len(ports) > 0 {
				compiled["port"] = ports
			}
			if len(portRanges) > 0 {
				compiled["port_range"] = portRanges
			}
		}
		if len(conditions.Networks) > 0 {
			compiled["network"] = copyStrings(conditions.Networks)
		}
		return compiled
	}

	var compiled []M
	if len(fullDomains) > 0 {
		full := newRule()
		full["domain"] = fullDomains
		compiled = append(compiled, full)
	}
	if len(domains) > 0 {
		domainRule := newRule()
		domainRule["domain_suffix"] = domains
		compiled = append(compiled, domainRule)
	}
	if len(cidrs) > 0 {
		cidrRule := newRule()
		cidrRule["ip_cidr"] = cidrs
		compiled = append(compiled, cidrRule)
	}
	for _, ref := range append(siteRefs, ipRefs...) {
		entry := newRule()
		entry["rule_set"] = []string{ref}
		compiled = append(compiled, entry)
	}
	if !hasAddress {
		compiled = append(compiled, newRule())
	}
	return compiled
}

func compileCustomRouteRule(rule model.CustomRouteRule) []M {
	if rule.Disabled {
		return nil
	}
	base := M{"outbound": singboxOutboundForAction(rule.Action)}
	if len(rule.Match.Networks) > 0 {
		base["network"] = copyStrings(rule.Match.Networks)
	}
	if len(rule.Match.SourceCIDRs) > 0 {
		base["source_ip_cidr"] = copyStrings(rule.Match.SourceCIDRs)
	}
	for prefix, values := range map[string][]string{"": rule.Match.Ports, "source_": rule.Match.SourcePorts} {
		ports, ranges := splitPorts(values)
		if len(ports) > 0 {
			base[prefix+"port"] = ports
		}
		if len(ranges) > 0 {
			base[prefix+"port_range"] = ranges
		}
	}
	var rules []M
	for _, values := range []struct {
		field  string
		values []string
	}{{"domain", rule.Match.Domains}, {"domain_suffix", rule.Match.DomainSuffixes}, {"ip_cidr", rule.Match.IPCIDRs}} {
		if len(values.values) > 0 {
			entry := maps.Clone(base)
			entry[values.field] = copyStrings(values.values)
			rules = append(rules, entry)
		}
	}
	if len(rules) == 0 && len(base) > 1 {
		rules = append(rules, base)
	}
	return rules
}

func singboxOutboundForAction(action model.RouteAction) string {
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

func splitPorts(values []string) ([]int, []string) {
	var ports []int
	var ranges []string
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

func copyStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func mergeCustomSingbox(cfg M, kcfg config.KernelConfig) {
	custom, err := kernel.LoadCustomConfig(kcfg.CustomConfig)
	if err != nil {
		nlog.Core().Error("failed to load custom sing-box config", "error", err)
		return
	}
	if custom == nil {
		return
	}

	// dns — custom replaces
	if v, ok := custom["dns"]; ok {
		cfg["dns"] = v
	}

	// experimental — custom replaces
	if v, ok := custom["experimental"]; ok {
		cfg["experimental"] = v
	}

	// outbounds — append custom entries
	if v, ok := custom["outbounds"]; ok {
		if existing, ok := cfg["outbounds"].([]M); ok {
			cfg["outbounds"] = kernel.MergeAppendList(existing, v)
		}
	}

	// endpoints (sing-box 1.11+ wireguard etc.) — append
	if v, ok := custom["endpoints"]; ok {
		if existing, ok := cfg["endpoints"].([]M); ok {
			cfg["endpoints"] = kernel.MergeAppendList(existing, v)
		} else {
			if items := kernel.MergeAppendList(nil, v); len(items) > 0 {
				cfg["endpoints"] = items
			}
		}
	}

	// route — merge sub-fields
	if customRoute, ok := custom["route"]; ok {
		if customRouteMap, ok := customRoute.(map[string]any); ok {
			mergeCustomSingboxRoute(cfg, customRouteMap)
		}
	}
}

func mergeCustomSingboxRoute(cfg M, customRoute map[string]any) {
	route, ok := cfg["route"].(M)
	if !ok {
		route = M{}
		cfg["route"] = route
	}

	// rules — custom rules prepended (so they match before panel rules)
	if v, ok := customRoute["rules"]; ok {
		if existing, ok := route["rules"].([]M); ok {
			route["rules"] = kernel.MergePrependList(existing, v)
		}
	}

	// rule_set — custom rule_sets appended
	if v, ok := customRoute["rule_set"]; ok {
		if existing, ok := route["rule_set"].([]M); ok {
			route["rule_set"] = kernel.MergeAppendList(existing, v)
		} else {
			route["rule_set"] = kernel.MergeAppendList(nil, v)
		}
	}

	// final, auto_detect_interface, default_interface, etc. — custom overrides
	for k, v := range customRoute {
		if k == "rules" || k == "rule_set" {
			continue
		}
		route[k] = v
	}
}

func buildInbound(nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	listenIP := nc.ListenIP
	if listenIP == "" {
		listenIP = "::"
	}
	base := M{
		"tag":         nc.Protocol + "-in",
		"listen":      listenIP,
		"listen_port": nc.ServerPort,
	}

	switch nc.Protocol {
	case "shadowsocks":
		return buildShadowsocks(base, nc, users)
	case "vmess":
		return buildVMess(base, nc, users, tc)
	case "vless":
		return buildVLESS(base, nc, users, tc)
	case "trojan":
		return buildTrojan(base, nc, users, tc)
	case "hysteria":
		return buildHysteria(base, nc, users, tc)
	case "tuic":
		return buildTUIC(base, nc, users, tc)
	case "anytls":
		return buildAnyTLS(base, nc, users, tc)
	case "naive":
		return buildNaive(base, nc, users, tc)
	case "socks":
		return buildSocks(base, users)
	case "http":
		return buildHTTP(base, nc, users, tc)
	case "mieru":
		return buildMieru(base, nc, users)
	default:
		return nil
	}
}

func buildMieru(base M, nc *model.NodeSpec, users []model.UserSpec) M {
	base["type"] = "mieru"
	if nc.Transport != "" {
		base["transport"] = nc.Transport
	}
	if nc.TrafficPattern != "" {
		base["traffic_pattern"] = nc.TrafficPattern
	}

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"name":     u.UUID,
			"password": u.UUID,
		})
	}
	base["users"] = userList
	return base
}

type ss2022Config struct {
	method string
	size   int
}

var ss2022Methods = map[string]ss2022Config{
	"2022-blake3-aes-128-gcm":       {"2022-blake3-aes-128-gcm", 16},
	"2022-blake3-aes-256-gcm":       {"2022-blake3-aes-256-gcm", 32},
	"2022-blake3-chacha20-poly1305": {"2022-blake3-chacha20-poly1305", 32},
}

func buildShadowsocks(base M, nc *model.NodeSpec, users []model.UserSpec) M {
	base["type"] = "shadowsocks"
	base["method"] = nc.Cipher
	// 空用户表重启后仍使用多用户认证，不能退回仅校验服务器密钥。
	base["multi_user"] = true

	ss2022, isSS2022 := ss2022Methods[nc.Cipher]
	if isSS2022 {
		base["password"] = nc.ServerKey
	}

	userList := make([]M, len(users))
	var rawBuf []byte
	if isSS2022 {
		rawBuf = make([]byte, ss2022.size)
	}

	for i := range users {
		u := &users[i]
		user := M{
			"name":     u.UUID,
			"password": u.UUID,
		}

		if isSS2022 {
			// Reuse buffer and clear it to maintain SS2022 key integrity
			for j := range rawBuf {
				rawBuf[j] = 0
			}
			copy(rawBuf, u.UUID)
			user["password"] = base64.StdEncoding.EncodeToString(rawBuf)
		}
		userList[i] = user
	}
	base["users"] = userList

	if nc.Plugin != "" {
		nlog.Core().Warn("sing-box shadowsocks inbound does not support plugin, ignoring", "plugin", nc.Plugin)
	}

	return base
}

func buildVMess(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "vmess"

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"name":    u.UUID,
			"uuid":    u.UUID,
			"alterId": 0,
		})
	}
	base["users"] = userList

	applyTransport(base, nc)
	applyMultiplex(base, nc)

	if nc.TLS == 1 {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	}

	return base
}

func buildVLESS(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	if nc.Decryption != "" && nc.Decryption != "none" {
		nlog.Core().Warn("sing-box does not support VLESS encryption (decryption), use xray kernel for this feature")
	}

	base["type"] = "vless"

	userList := make([]M, 0, len(users))
	for _, u := range users {
		user := M{
			"name": u.UUID,
			"uuid": u.UUID,
		}
		if nc.Flow != "" {
			user["flow"] = nc.Flow
		}
		userList = append(userList, user)
	}
	base["users"] = userList

	applyTransport(base, nc)
	applyMultiplex(base, nc)

	if nc.TLS == 1 {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	} else if nc.TLS == 2 {
		base["tls"] = buildRealityConfig(nc)
	}

	return base
}

func buildTrojan(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "trojan"

	userList := make([]M, len(users))
	for i := range users {
		u := &users[i]
		userList[i] = M{
			"name":     u.UUID,
			"password": u.UUID,
		}
	}
	base["users"] = userList

	applyTransport(base, nc)
	applyMultiplex(base, nc)

	if nc.TLS == 1 {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	} else if nc.TLS == 2 {
		base["tls"] = buildRealityConfig(nc)
	}

	// If still no TLS/Reality but cert paths exist, enable TLS (panel may omit tls=1).
	if _, ok := base["tls"]; !ok {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	}

	if base["tls"] == nil {
		nlog.Core().Warn("trojan inbound has no TLS (no certificate paths and no Reality); sing-box may refuse to start until cert_mode provides cert/key or Reality is configured")
	}

	return base
}

func buildHysteria(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	if nc.Version == 2 {
		base["type"] = "hysteria2"

		userList := make([]M, 0, len(users))
		for _, u := range users {
			userList = append(userList, M{
				"name":     u.UUID,
				"password": u.UUID,
			})
		}
		base["users"] = userList

		if nc.Obfs != "" {
			base["obfs"] = M{
				"type":     nc.Obfs,
				"password": nc.ObfsPassword,
			}
		}
	} else {
		base["type"] = "hysteria"

		userList := make([]M, 0, len(users))
		for _, u := range users {
			userList = append(userList, M{
				"name":     u.UUID,
				"auth_str": u.UUID,
			})
		}
		base["users"] = userList
		base["up_mbps"] = nc.UpMbps
		base["down_mbps"] = nc.DownMbps

		if nc.Obfs != "" {
			base["obfs"] = nc.Obfs
		}
	}

	tls := buildTLSConfig(nc, tc)
	if tls == nil {
		nlog.Core().Warn("hysteria requires TLS certificate files on disk; configure cert_mode (self, file, http, dns, or content). Sing-box will not start this inbound without tls.")
		return base
	}
	// Hysteria/Hysteria2 uses QUIC and requires ALPN; default to h3 if not set.
	if _, ok := tls["alpn"]; !ok {
		tls["alpn"] = []string{"h3"}
	}
	base["tls"] = tls
	return base
}

func buildTUIC(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "tuic"

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"name":     u.UUID,
			"uuid":     u.UUID,
			"password": u.UUID,
		})
	}
	base["users"] = userList

	if nc.CongestionControl != "" {
		base["congestion_control"] = nc.CongestionControl
	}

	tls := buildTLSConfig(nc, tc)
	if tls == nil {
		nlog.Core().Warn("tuic requires TLS certificate files on disk; configure cert_mode (self, file, http, dns, or content). Sing-box will not start this inbound without tls.")
		return base
	}
	// TUIC requires ALPN for QUIC negotiation; default to h3 if not set by panel.
	if _, ok := tls["alpn"]; !ok {
		tls["alpn"] = []string{"h3"}
	}
	base["tls"] = tls
	return base
}

func buildAnyTLS(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "anytls"

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"name":     u.UUID,
			"password": u.UUID,
		})
	}
	base["users"] = userList

	if nc.PaddingScheme != "" {
		base["padding_scheme"] = nc.PaddingScheme
	}

	if tls := buildTLSConfig(nc, tc); tls != nil {
		base["tls"] = tls
	} else {
		nlog.Core().Warn("anytls requires TLS certificate files on disk; configure cert_mode (self, file, http, dns, or content). Sing-box will not start this inbound without tls.")
	}
	return base
}

func buildNaive(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "naive"

	userList := make([]M, 0, len(users))
	for _, u := range users {
		username := strconv.Itoa(u.ID)
		if nc.NaiveUsername == "uuid" {
			username = u.UUID
		}
		userList = append(userList, M{
			"username": username,
			"password": u.UUID,
		})
	}
	base["users"] = userList

	if nc.TLS == 1 {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	}
	return base
}

func buildSocks(base M, users []model.UserSpec) M {
	base["type"] = "socks"
	base["require_auth"] = true

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"username": u.UUID,
			"password": u.UUID,
		})
	}
	base["users"] = userList
	return base
}

func buildHTTP(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["type"] = "http"
	base["require_auth"] = true

	userList := make([]M, 0, len(users))
	for _, u := range users {
		userList = append(userList, M{
			"username": u.UUID,
			"password": u.UUID,
		})
	}
	base["users"] = userList

	if nc.TLS == 1 {
		if tls := buildTLSConfig(nc, tc); tls != nil {
			base["tls"] = tls
		}
	}
	return base
}

func applyTransport(base M, nc *model.NodeSpec) {
	if nc.Network == "" || nc.Network == "tcp" {
		return
	}

	transport := M{"type": nc.Network}

	if nc.NetworkSettings != nil {
		switch nc.Network {
		case "ws":
			if v, ok := nc.NetworkSettings["path"]; ok {
				transport["path"] = v
			}
			if v, ok := nc.NetworkSettings["headers"]; ok {
				transport["headers"] = v
			}
			if v, ok := nc.NetworkSettings["host"]; ok {
				if transport["headers"] == nil {
					transport["headers"] = M{"Host": v}
				}
			}
			if v, ok := nc.NetworkSettings["max_early_data"]; ok {
				transport["max_early_data"] = v
			}
			if v, ok := nc.NetworkSettings["early_data_header_name"]; ok {
				transport["early_data_header_name"] = v
			}
		case "grpc":
			if v, ok := nc.NetworkSettings["serviceName"]; ok {
				transport["service_name"] = v
			} else if v, ok := nc.NetworkSettings["service_name"]; ok {
				transport["service_name"] = v
			}
		case "httpupgrade":
			if v, ok := nc.NetworkSettings["path"]; ok {
				transport["path"] = v
			}
			if v, ok := nc.NetworkSettings["host"]; ok {
				transport["host"] = v
			}
		case "h2", "http":
			transport["type"] = "http"
			if v, ok := nc.NetworkSettings["path"]; ok {
				transport["path"] = v
			}
			if v, ok := nc.NetworkSettings["host"]; ok {
				if text, stringValue := v.(string); !stringValue || text != "" {
					transport["host"] = v
				}
			}
		}
	}

	base["transport"] = transport
}

// buildTLSConfig returns sing-box inbound TLS options when certificate material
// is available. Returns nil if no TLS material is provided.
func buildTLSConfig(nc *model.NodeSpec, tc kernel.TLSCert) M {
	if !tc.HasCert() {
		return nil
	}

	t := M{"enabled": true}

	serverName := nc.ServerName
	if serverName == "" && nc.Host != "" {
		serverName = nc.Host
	}
	if serverName != "" {
		t["server_name"] = serverName
	}

	if nc.TLSSettings != nil {
		if sn, ok := nc.TLSSettings["server_name"]; ok && sn != "" {
			t["server_name"] = sn
		}
		if alpn, ok := nc.TLSSettings["alpn"]; ok {
			t["alpn"] = alpn
		}
		// ECH server-side: only key/key_path needed for inbound
		if ech := extractECHInbound(nc.TLSSettings); ech != nil {
			t["ech"] = ech
		}
	}

	t["certificate"] = []string{string(tc.CertPEM)}
	t["key"] = []string{string(tc.KeyPEM)}

	return t
}

func buildRealityConfig(nc *model.NodeSpec) M {
	tls := M{"enabled": true}
	if nc.TLSSettings == nil {
		return tls
	}

	reality := M{"enabled": true}
	var settings struct {
		PrivateKey string `mapstructure:"private_key"`
		ShortID    any    `mapstructure:"short_id"`
		Dest       string `mapstructure:"dest"`
		ServerName string `mapstructure:"server_name"`
		ServerPort int    `mapstructure:"server_port"`
	}

	decoderConfig := &mapstructure.DecoderConfig{
		Metadata:         nil,
		Result:           &settings,
		WeaklyTypedInput: true,
	}
	decoder, _ := mapstructure.NewDecoder(decoderConfig)
	_ = decoder.Decode(nc.TLSSettings)

	if settings.PrivateKey != "" {
		reality["private_key"] = settings.PrivateKey
	}

	switch v := settings.ShortID.(type) {
	case string:
		reality["short_id"] = []string{v}
	case []any:
		ids := make([]string, 0, len(v))
		for _, item := range v {
			ids = append(ids, fmt.Sprintf("%v", item))
		}
		reality["short_id"] = ids
	case []string:
		reality["short_id"] = v
	}

	dest := settings.Dest
	if dest == "" {
		dest = settings.ServerName
	}

	if host, port, ok := model.RealityOrigin(dest, settings.ServerPort); ok {
		reality["handshake"] = M{"server": host, "server_port": port}
	}

	if settings.ServerName != "" {
		tls["server_name"] = settings.ServerName
	}

	tls["reality"] = reality
	return tls
}

func applyMultiplex(base M, nc *model.NodeSpec) {
	if nc.Multiplex == nil || !nc.Multiplex.Enabled {
		return
	}

	mux := M{
		"enabled": true,
	}
	if nc.Multiplex.Padding {
		mux["padding"] = true
	}

	if nc.Multiplex.Brutal != nil && nc.Multiplex.Brutal.Enabled {
		brutal := M{
			"enabled": true,
		}
		if nc.Multiplex.Brutal.UpMbps > 0 {
			brutal["up_mbps"] = nc.Multiplex.Brutal.UpMbps
		}
		if nc.Multiplex.Brutal.DownMbps > 0 {
			brutal["down_mbps"] = nc.Multiplex.Brutal.DownMbps
		}
		mux["brutal"] = brutal
	}

	base["multiplex"] = mux
}

// extractECHInbound extracts ECH config for sing-box server (inbound).
// sing-box InboundECHOptions needs: enabled, key (PEM array), key_path.
func extractECHInbound(tlsSettings map[string]interface{}) M {
	echRaw, ok := tlsSettings["ech"]
	if !ok {
		return nil
	}
	echMap, ok := echRaw.(map[string]interface{})
	if !ok {
		return nil
	}
	enabled, _ := echMap["enabled"].(bool)
	if !enabled {
		return nil
	}
	ech := M{"enabled": true}
	hasSource := false
	if key, _ := echMap["key"].(string); key != "" {
		ech["key"] = []string{key} // sing-box expects PEM as-is
		hasSource = true
	}
	if keyPath, _ := echMap["key_path"].(string); keyPath != "" {
		ech["key_path"] = keyPath
		hasSource = true
	}
	if !hasSource {
		nlog.Core().Warn("ECH enabled but no key or key_path provided")
	}
	return ech // let sing-box report a clear error if key is missing
}
