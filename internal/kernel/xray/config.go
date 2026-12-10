package xray

import (
	"encoding/base64"
	"fmt"
	"maps"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	xrayTLS "github.com/xtls/xray-core/transport/internet/tls"
)

// M is a shorthand for building JSON-like maps
type M = map[string]interface{}

func buildConfig(kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	cfg, _ := buildConfigWithGuards(kcfg, nc, users, tc)
	return cfg
}

func buildConfigWithGuards(kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) (M, map[string]bool) {
	users = model.WithHealthProbeUsers(nc, users)
	level, _ := config.ResolveKernelLogLevel(kcfg.LogLevel, nc.KernelLogLevel)
	var outbounds []M
	tags := make(map[string]bool)

	// Panel-defined custom outbounds (structured, converted to Xray native)
	for _, co := range nc.CustomOutbounds {
		outbounds = append(outbounds, outboundConfigToXray(co))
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

	// Internal transit outbounds, one per logical node behind this entry.
	for _, ro := range buildRelayOutbounds(nc) {
		if tag, _ := ro["tag"].(string); tag != "" {
			tags[strings.ToLower(tag)] = true
		}
		outbounds = append(outbounds, ro)
	}

	// Add default outbounds only if not already defined (Issue #1: Panel priority)
	if !tags["direct"] {
		outbounds = append([]M{{"protocol": "freedom", "tag": "direct"}}, outbounds...)
	}
	if !tags["block"] {
		// block is often added after direct but before others for safety
		outbounds = append(outbounds, M{"protocol": "blackhole", "tag": "block"})
	}
	for _, rule := range nc.Routes {
		if rule.Action == "block" && rule.ID > 0 && !tags[model.PanelBlockTag(rule.ID)] {
			tags[model.PanelBlockTag(rule.ID)] = true
			outbounds = append(outbounds, M{"protocol": "blackhole", "tag": model.PanelBlockTag(rule.ID)})
		}
	}

	if nc.AccessPolicyVersion == 1 {
		for i, out := range outbounds {
			if out["tag"] == "direct" {
				outbounds = append([]M{out}, append(outbounds[:i], outbounds[i+1:]...)...)
				break
			}
		}
	}
	cfg := M{
		"log": M{
			"loglevel": xrayLogLevel(level),
			"error":    "",
			"access":   "",
		},
		"stats": M{},
		"policy": M{
			"levels": M{
				"0": M{
					"statsUserUplink":   true,
					"statsUserDownlink": true,
				},
			},
			"system": M{
				"statsInboundUplink":    true,
				"statsInboundDownlink":  true,
				"statsOutboundUplink":   true,
				"statsOutboundDownlink": true,
			},
		},
		"outbounds": outbounds,
	}

	inbound := buildInbound(kcfg, nc, users, tc)
	var guardRules []M
	if inbound != nil {
		settings, _ := inbound["settings"].(M)
		stream, _ := inbound["streamSettings"].(M)
		nc.AddProtocolOptions(settings, stream)
		// 面板路由按协议匹配时依赖内核嗅探；只识别协议，不改写目标地址。
		// 未使用协议匹配的节点不开启，避免服务器先发数据的连接多等一次嗅探。
		if len(model.RouteSniffProtocols(nc.Routes)) > 0 {
			inbound["sniffing"] = M{"enabled": true}
		}
		inbounds := []M{inbound}
		// REALITY 防盗用：把回源改接到只监听本机的专用入口，由它按白名单放行。
		if guard := applyRealityGuard(nc, inbound); guard != nil {
			inbounds = append(inbounds, guard.inbound)
			guardRules = guard.rules
		}
		cfg["inbounds"] = inbounds
	} else if !nc.IsDirectWireGuard() {
		nlog.Core().Warn("xray: unsupported protocol, no inbound configured — node will not accept connections",
			"protocol", nc.Protocol,
			"supported", "vmess, vless, trojan, shadowsocks, hysteria, socks, http")
	}

	// Merge panel routes and static config routes
	relayRules, relayEntryRules := buildRelayRoutingRules(nc)
	cfg["routing"] = buildRouting(nc.Routes, nc.CustomRouteRules, mergeRouteList(nc.CustomRoutes, kcfg.CustomRoute), relayRules, guardRules, relayEntryRules...)

	mergeCustomXray(cfg, kcfg)
	applySourcePolicy(cfg, nc)
	return cfg, protectDirectOutbounds(outbounds, kcfg.CustomOutbound, nc.PanelManaged)
}

func protectDirectOutbounds(outbounds, local []M, panelManaged bool) map[string]bool {
	localTags := make(map[string]bool, len(local))
	for _, outbound := range local {
		if tag, ok := outbound["tag"].(string); ok {
			localTags[tag] = true
		}
	}
	protected := make(map[string]bool)
	for _, outbound := range outbounds {
		if outbound["protocol"] != "freedom" {
			continue
		}
		tag, _ := outbound["tag"].(string)
		settings, _ := outbound["settings"].(M)
		if localTags[tag] || !panelManaged && settings["finalRules"] != nil {
			// 本机原生配置仍可为内部服务指定例外。
			continue
		}
		protected[tag] = true
		settings = cloneWithout(settings, []string{"finalRules"})
		settings["finalRules"] = []M{{"action": "block", "ip": kernel.PrivateDestinationCIDRs(), "blockDelay": "0"}}
		outbound["settings"] = settings
	}
	return protected
}

// outboundConfigToXray converts a structured OutboundConfig (from the panel)
// into an Xray outbound object. Xray uses a nested layout where protocol-
// specific fields go inside a "settings" key, and chain proxying uses "proxySettings".
func outboundConfigToXray(oc model.OutboundConfig) M {
	protocol := oc.Protocol
	switch {
	case model.IsDirectOutbound(protocol):
		protocol = "freedom"
	case model.IsBlockOutbound(protocol):
		protocol = "blackhole"
	}

	m := M{
		"protocol": protocol,
		"tag":      oc.Tag,
	}

	// sendThrough 绑定出站源地址，在 xray 里是 outbound 顶层字段而不是 settings 的一项，
	// 因此从 settings 里提升上来；settings 是共享数据，提升时复制一份再删。
	settings := oc.Settings
	for _, key := range model.SendThroughKeys {
		value, ok := settings[key]
		if !ok {
			continue
		}
		if text, isText := value.(string); !isText || strings.TrimSpace(text) == "" {
			continue
		}
		m["sendThrough"] = value
		settings = cloneWithout(settings, model.SendThroughKeys)
		break
	}

	if len(settings) > 0 {
		m["settings"] = settings
	}
	if oc.ProxyTag != "" {
		m["proxySettings"] = M{"tag": oc.ProxyTag}
	}
	return m
}

// cloneWithout 复制 settings 并去掉指定键，避免改动调用方持有的 map。
func cloneWithout(settings map[string]any, drop []string) map[string]any {
	out := make(map[string]any, len(settings))
	for k, v := range settings {
		out[k] = v
	}
	for _, k := range drop {
		delete(out, k)
	}
	return out
}

func mergeRouteList(a, b []map[string]any) []map[string]any {
	res := make([]map[string]any, 0, len(a)+len(b))
	res = append(res, a...)
	res = append(res, b...)
	return res
}

// mergeCustomXray deep-merges a custom Xray config file into the generated config.
// Merge strategy (compatible with V2bX/XrayR custom DNS etc.):
//   - dns: custom replaces auto-generated
//   - outbounds: custom entries appended
//   - routing.rules: custom rules prepended (matched first)
//   - policy, api: custom deep-merges
//   - inbounds: NOT merged (panel-managed, authoritative)
func mergeCustomXray(cfg M, kcfg config.KernelConfig) {
	custom, err := kernel.LoadCustomConfig(kcfg.CustomConfig)
	if err != nil {
		nlog.Core().Error("failed to load custom xray config", "error", err)
		return
	}
	if custom == nil {
		return
	}

	// dns — custom replaces (same as V2bX DnsConfigPath)
	if v, ok := custom["dns"]; ok {
		cfg["dns"] = v
	}

	// outbounds — append custom entries
	if v, ok := custom["outbounds"]; ok {
		if existing, ok := cfg["outbounds"].([]M); ok {
			cfg["outbounds"] = kernel.MergeAppendList(existing, v)
		}
	}

	// routing — merge sub-fields
	if customRouting, ok := custom["routing"]; ok {
		if customRoutingMap, ok := customRouting.(map[string]any); ok {
			mergeCustomXrayRouting(cfg, customRoutingMap)
		}
	}

	// other top-level keys (policy, api, transport, etc.) — custom overrides,
	// but we protect auto-generated inbounds, stats, log, routing, outbounds
	protected := map[string]bool{
		"inbounds": true, "outbounds": true, "routing": true,
		"dns": true, "log": true, "stats": true, "policy": true,
	}
	for k, v := range custom {
		if !protected[k] {
			cfg[k] = v
		}
	}
}

func mergeCustomXrayRouting(cfg M, customRouting map[string]any) {
	routing, ok := cfg["routing"].(M)
	if !ok {
		routing = M{}
		cfg["routing"] = routing
	}

	// rules — custom rules prepended (so they match before panel rules)
	if v, ok := customRouting["rules"]; ok {
		if existing, ok := routing["rules"].([]M); ok {
			routing["rules"] = kernel.MergePrependList(existing, v)
		}
	}

	// domainStrategy, balancers, etc. — custom overrides
	for k, v := range customRouting {
		if k == "rules" {
			continue
		}
		routing[k] = v
	}
}

func xrayLogLevel(singboxLevel string) string {
	switch singboxLevel {
	case "trace", "debug":
		return "debug"
	case "info":
		return "info"
	case "warn":
		return "warning"
	case "error":
		return "error"
	case "disabled", "none":
		return "none"
	case "fatal", "panic":
		return "error"
	default:
		return "warning"
	}
}

func buildInbound(kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	// A landing node only serves the internal transit inbound; panel users never reach it.
	if nc.IsRelayLanding() {
		return buildRelayLandingInbound(kcfg, nc, tc)
	}
	if relayAliasEntry(nc) {
		return buildRelayEntryInbound(kcfg, nc, users, tc)
	}
	return buildProtocolInbound(kcfg, nc, users, tc)
}

func buildProtocolInbound(kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	listenAddr := "::"
	if nc.ListenIP != "" {
		listenAddr = nc.ListenIP
	}
	base := M{
		"tag":      nc.Protocol + "-in",
		"listen":   listenAddr,
		"port":     nc.ServerPort,
		"protocol": nc.Protocol,
		"streamSettings": M{
			"sockopt": M{
				"reusePort": true,
			},
		},
	}

	switch nc.Protocol {
	case "vmess":
		return buildVMess(base, kcfg, nc, users, tc)
	case "vless":
		return buildVLESS(base, kcfg, nc, users, tc)
	case "trojan":
		return buildTrojan(base, kcfg, nc, users, tc)
	case "shadowsocks":
		inbound := buildShadowsocks(base, nc, users)
		if nc.Plugin == "v2ray-plugin" {
			applyStreamSettings(inbound, kcfg, nc, tc)
		}
		return inbound
	case "socks":
		inbound := buildSocks(base, users)
		if nc.TLS == 1 {
			applyStreamSettings(inbound, kcfg, nc, tc)
		}
		return inbound
	case "http":
		return buildHTTP(base, kcfg, nc, users, tc)
	case "hysteria":
		return buildHysteria(base, nc, users, tc)
	default:
		return nil
	}
}

// userEmail returns the stats-tracking email for a user.
// Format: "user@<id>" so we can parse back the user ID from stats counters.
func userEmail(userID int) string {
	return fmt.Sprintf("user@%d", userID)
}

func buildVMess(base M, kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	clients := make([]M, 0, len(users))
	for _, u := range users {
		clients = append(clients, M{
			"id":      u.UUID,
			"alterId": 0,
			"email":   userEmail(u.ID),
		})
	}
	base["settings"] = M{"clients": clients}

	applyStreamSettings(base, kcfg, nc, tc)
	return base
}

func buildVLESS(base M, kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	clients := make([]M, 0, len(users))
	for _, u := range users {
		client := M{
			"id":    u.UUID,
			"email": userEmail(u.ID),
		}
		if nc.Flow != "" {
			client["flow"] = nc.Flow
		}
		clients = append(clients, client)
	}
	decryption := "none"
	if nc.Decryption != "" {
		decryption = nc.Decryption
	}
	base["settings"] = M{
		"clients":    clients,
		"decryption": decryption,
	}

	applyStreamSettings(base, kcfg, nc, tc)
	return base
}

func buildTrojan(base M, kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	clients := make([]M, len(users))
	for i := range users {
		u := &users[i]
		clients[i] = M{
			"password": u.UUID,
			"email":    userEmail(u.ID),
		}
	}
	base["settings"] = M{"clients": clients}

	applyStreamSettings(base, kcfg, nc, tc)

	// Trojan requires TLS or Reality to be enabled.
	// If the panel didn't explicitly set TLS=1 or TLS=2, but we have certs,
	// we should enable a default TLS config to ensure the inbound can start.
	ss, _ := base["streamSettings"].(M)
	if security, ok := ss["security"].(string); !ok || (security != "tls" && security != "reality") {
		node := *nc
		node.TLS = 1
		applyStreamSettings(base, kcfg, &node, tc)
	}

	return base
}

func buildShadowsocks(base M, nc *model.NodeSpec, users []model.UserSpec) M {
	keySize, isSS2022 := kernel.SS2022KeySize(nc.Cipher)

	clients := make([]M, 0, len(users))

	if isSS2022 {
		// SS2022: server key at top level, per-user key must be Base64 of fixed-length raw bytes.
		// Only blake3-aes-* supports multi-user in Xray; chacha20 variant is single-user only.
		for i := range users {
			u := &users[i]
			clients = append(clients, M{
				"password": kernel.DeriveSS2022UserKey(u.UUID, keySize),
				"email":    userEmail(u.ID),
			})
		}
		base["settings"] = M{
			"method":   nc.Cipher,
			"password": nc.ServerKey,
			"clients":  clients,
			"network":  "tcp,udp",
		}
	} else {
		// Traditional ciphers: multi-user via clients array.
		// Each entry must carry its own "method" field for Xray to parse correctly.
		for i := range users {
			u := &users[i]
			clients = append(clients, M{
				"method":   nc.Cipher,
				"password": u.UUID,
				"email":    userEmail(u.ID),
			})
		}
		base["settings"] = M{
			"method":  nc.Cipher,
			"clients": clients,
			"network": "tcp,udp",
		}
	}
	return base
}

func buildSocks(base M, users []model.UserSpec) M {
	base["protocol"] = "socks"
	accounts := make([]M, 0, len(users))
	for _, u := range users {
		accounts = append(accounts, M{
			"user":  u.UUID,
			"pass":  u.UUID,
			"email": userEmail(u.ID),
		})
	}
	base["settings"] = M{
		"auth":     "password",
		"accounts": accounts,
		"udp":      true,
	}
	return base
}

func buildHTTP(base M, kcfg config.KernelConfig, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	base["protocol"] = "http"
	accounts := make([]M, 0, len(users))
	for _, u := range users {
		accounts = append(accounts, M{
			"user":  u.UUID,
			"pass":  u.UUID,
			"email": userEmail(u.ID),
		})
	}
	base["settings"] = M{
		"accounts": accounts,
	}

	if nc.TLS == 1 {
		applyStreamSettings(base, kcfg, nc, tc)
	}
	return base
}

// buildHysteria creates a Hysteria v2 inbound for xray-core.
func buildHysteria(base M, nc *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	if nc.Version != 2 {
		nlog.Core().Warn("xray: only supports hysteria v2, skipping v1 inbound")
		return nil
	}

	clients := make([]M, 0, len(users))
	for _, u := range users {
		clients = append(clients, M{
			"auth":  u.UUID,
			"email": userEmail(u.ID),
		})
	}
	base["settings"] = M{
		"version": nc.Version,
		"clients": clients,
	}

	ss := M{
		"network": "hysteria",
		"hysteriaSettings": M{
			"version":        nc.Version,
			"udpIdleTimeout": 60,
		},
	}

	finalMask := M{}
	if nc.UpMbps > 0 || nc.DownMbps > 0 {
		quicParams := M{}
		// The panel's client download is the server's send rate.
		if nc.DownMbps > 0 {
			quicParams["brutalUp"] = fmt.Sprintf("%d mbps", nc.DownMbps)
		}
		if nc.UpMbps > 0 {
			quicParams["brutalDown"] = fmt.Sprintf("%d mbps", nc.UpMbps)
		}
		finalMask["quicParams"] = quicParams
	}
	if nc.Obfs == "salamander" {
		// 与客户端订阅使用同一份混淆参数，不能只把它下发给客户端。
		finalMask["udp"] = []M{{
			"type":     "salamander",
			"settings": M{"password": nc.ObfsPassword},
		}}
	}
	if len(finalMask) > 0 {
		ss["finalMask"] = finalMask
	}

	if tc.HasCert() {
		ss["security"] = "tls"
		tlsCert := M{
			"certificate": []string{string(tc.CertPEM)},
			"key":         []string{string(tc.KeyPEM)},
		}
		tlsSettings := M{
			"certificates": []M{tlsCert},
			"alpn":         []string{"h3"},
		}
		if echKeys := kernel.ExtractECHServerKeys(nc.TLSSettings); echKeys != "" {
			tlsSettings["echServerKeys"] = echKeys
		}
		ss["tlsSettings"] = tlsSettings
	} else {
		nlog.Core().Warn("hysteria requires TLS certificate files; configure cert_mode (self, file, http, dns, or content)")
	}

	if nc.GetProxyProtocol() {
		ss["sockopt"] = M{"acceptProxyProtocol": true}
	}

	base["streamSettings"] = ss
	return base
}

func applyStreamSettings(base M, kcfg config.KernelConfig, nc *model.NodeSpec, tc kernel.TLSCert) {
	transportAuth := ""
	if nc.IsRelayLanding() && nc.Relay.Proxy != nil {
		transportAuth = nc.Relay.Proxy.TransportAuth
	}
	ss := buildTransportStreamSettings(nc.Network, nc.NetworkSettings, transportAuth)
	network, _ := model.NormalizeRelayVLESSNetwork(nc.Network)

	// TLS
	if nc.TLS == 1 {
		spec := kernel.ExtractServerTLS(nc)
		tlsSettings := M{}
		if len(spec.ALPN) > 0 {
			tlsSettings["alpn"] = spec.ALPN
		}
		if spec.ServerName != "" {
			tlsSettings["serverName"] = spec.ServerName
		}
		if echKeys := spec.ECH.XrayServerKeys(); echKeys != "" {
			tlsSettings["echServerKeys"] = echKeys
		}
		if network == "hysteria" {
			tlsSettings["alpn"] = []string{"h3"}
		}
		if tc.HasCert() {
			tlsCert := M{
				"certificate": []string{string(tc.CertPEM)},
				"key":         []string{string(tc.KeyPEM)},
			}
			tlsSettings["certificates"] = []M{tlsCert}
		}
		ss["security"] = "tls"
		ss["tlsSettings"] = tlsSettings
	} else if nc.TLS == 2 {
		ss["security"] = "reality"
		ss["realitySettings"] = buildRealitySettings(kcfg, nc)
	}

	// Proxy Protocol
	if nc.GetProxyProtocol() {
		sockopt, ok := base["streamSettings"].(M)["sockopt"].(M)
		if !ok {
			sockopt = M{}
		}
		sockopt["acceptProxyProtocol"] = true
		ss["sockopt"] = sockopt
	}

	applyVLESSInboundTCPHealth(ss, nc)
	base["streamSettings"] = ss
}

// 用户侧 TCP 连接通过保活确认存活，避免换网后的失效来源长时间占用设备名额。
// 无业务流量但仍能回应探测的连接继续保留，名额仍由原有关闭回调回收。
func applyVLESSInboundTCPHealth(stream M, node *model.NodeSpec) {
	if node.Protocol != "vless" || node.IsRelayLanding() || node.UsesXHTTP3() {
		return
	}
	switch stream["network"] {
	case "tcp", "ws", "grpc", "httpupgrade", "xhttp":
	default:
		return
	}
	socket, _ := stream["sockopt"].(M)
	if socket == nil {
		socket = M{}
	}
	socket["tcpKeepAliveIdle"] = 30
	socket["tcpKeepAliveInterval"] = 10
	// Xray 将此值按毫秒交给 Linux，约束未确认数据及保活失败的等待。
	socket["tcpUserTimeout"] = 60000
	stream["sockopt"] = socket
}

func buildRealitySettings(kcfg config.KernelConfig, nc *model.NodeSpec) M {
	// minClientVer is always emitted: xray-core falls back to its own built-in
	// floor (26.3.27) when the field is absent, which would reject older clients.
	reality := M{
		"show":         false,
		"minClientVer": kcfg.RealityMinClientVersion(),
	}

	spec := kernel.ExtractServerReality(nc)
	if !spec.HasSettings {
		return reality
	}
	if spec.HasPrivateKey {
		reality["privateKey"] = spec.PrivateKey
	}
	if spec.HasShortIDs {
		reality["shortIds"] = spec.ShortIDs
	}
	if spec.HasDest {
		reality["dest"] = spec.Dest
	}
	if spec.HasServerName {
		reality["serverNames"] = []string{spec.ServerName}
	}
	return reality
}

// buildRouting assembles the rule list in priority order:
//  0. REALITY 防盗用规则 — 安全边界，不允许被面板路由覆盖或绕开
//  1. structured custom route rules (explicit panel overrides)
//  2. raw custom routes (native escape hatch)
//  3. built-in private/loopback blocklist
//  4. 面板拦截规则 — 同时约束入口直出与中转流量
//  5. 中转规则，再执行面板直连与分流规则
//  6. 中转入口自身编号的直连规则 — 排在面板路由之后，入口绑定的路由才能作用于入口自身用户
func buildRouting(rules []model.RouteRule, customRouteRules []model.CustomRouteRule, customRules []map[string]any, relayRules []M, guardRules []M, relayEntryRules ...M) M {
	var xrayRules []M

	// 防盗用规则必须排在所有面板规则之前，否则管理员的通用规则会放行或阻断伪装回源。
	xrayRules = append(xrayRules, guardRules...)

	// Structured custom routes now take the highest priority for panel-managed overrides.
	for _, rule := range customRouteRules {
		if rule.Disabled {
			continue
		}
		xrayRules = append(xrayRules, compileCustomRouteRule(rule)...)
	}

	// Raw custom routes remain the escape hatch, but no longer outrank structured rules.
	for _, cr := range customRules {
		xrayRules = append(xrayRules, M(cr))
	}

	xrayRules = append(xrayRules, M{
		"type":        "field",
		"ip":          kernel.PrivateDestinationCIDRs(),
		"outboundTag": "block",
	})

	// 面板禁令先执行，避免中转线路的整体匹配跳过入口拦截。
	for _, rule := range rules {
		if rule.Action == "block" {
			xrayRules = append(xrayRules, compilePanelRouteRule(rule)...)
		}
	}
	xrayRules = append(xrayRules, relayRules...)
	for _, rule := range rules {
		if rule.Action != "block" {
			xrayRules = append(xrayRules, compilePanelRouteRule(rule)...)
		}
	}

	xrayRules = append(xrayRules, relayEntryRules...)

	domainStrategy := "AsIs"
	if kernel.RoutesNeedIP(rules) {
		domainStrategy = "IPOnDemand"
	}
	return M{
		"domainStrategy": domainStrategy,
		"rules":          xrayRules,
	}
}

// compilePanelRouteRule 把一条面板路由编译为 Xray 规则。
// 域名和 IP 各生成一条规则，二者任一命中即可；协议、端口和网络写入每条规则，必须同时满足。
// 只有附加条件时生成一条不限目标地址的规则；没有任何条件的路由不生成规则。
func compilePanelRouteRule(rule model.RouteRule) []M {
	parsed, ok, err := kernel.ParsePanelRoute(rule)
	if err != nil {
		nlog.Core().Warn("xray: panel route skipped", "id", rule.ID, "error", err)
		return nil
	}
	if !ok {
		return nil
	}

	outbound := kernel.PanelRouteOutbound(rule, false)
	newRule := func() M {
		compiled := M{"type": "field", "outboundTag": outbound}
		if len(parsed.Conditions.Protocols) > 0 {
			compiled["protocol"] = kernel.CopyStrings(parsed.Conditions.Protocols)
		}
		if len(parsed.Conditions.Ports) > 0 {
			compiled["port"] = strings.Join(parsed.Conditions.Ports, ",")
		}
		if len(parsed.Conditions.Networks) > 0 {
			compiled["network"] = strings.Join(parsed.Conditions.Networks, ",")
		}
		return compiled
	}

	var compiled []M
	if len(parsed.XrayDomains) > 0 {
		domainRule := newRule()
		domainRule["domain"] = parsed.XrayDomains
		compiled = append(compiled, domainRule)
	}
	if len(parsed.XrayIPs) > 0 {
		ipRule := newRule()
		ipRule["ip"] = parsed.XrayIPs
		compiled = append(compiled, ipRule)
	}
	if !parsed.HasAddress {
		compiled = append(compiled, newRule())
	}
	return compiled
}

func compileCustomRouteRule(rule model.CustomRouteRule) []M {
	if rule.Disabled {
		return nil
	}
	base := M{"type": "field", "outboundTag": kernel.CustomRouteOutbound(rule.Action)}
	for field, values := range map[string][]string{"port": rule.Match.Ports, "network": rule.Match.Networks, "sourcePort": rule.Match.SourcePorts} {
		if len(values) > 0 {
			base[field] = strings.Join(values, ",")
		}
	}
	if len(rule.Match.SourceCIDRs) > 0 {
		base["source"] = kernel.CopyStrings(rule.Match.SourceCIDRs)
	}
	domains := kernel.CopyStrings(rule.Match.Domains)
	for _, suffix := range rule.Match.DomainSuffixes {
		if suffix = strings.TrimSpace(suffix); suffix != "" {
			domains = append(domains, "domain:"+suffix)
		}
	}
	var rules []M
	if len(domains) > 0 {
		entry := maps.Clone(base)
		entry["domain"] = domains
		rules = append(rules, entry)
	}
	if len(rule.Match.IPCIDRs) > 0 {
		entry := maps.Clone(base)
		entry["ip"] = kernel.CopyStrings(rule.Match.IPCIDRs)
		rules = append(rules, entry)
	}
	if len(rules) == 0 && len(base) > 2 {
		rules = append(rules, base)
	}
	return rules
}

// validateHysteriaECHKeys 校验实际生成的密钥，避免再次读取文件时与配置内容不一致。
func validateHysteriaECHKeys(nc *model.NodeSpec, cfg M) error {
	if nc.Protocol != "hysteria" || nc.Version != 2 {
		return nil
	}
	ech, _ := nc.TLSSettings["ech"].(map[string]any)
	if ech["enabled"] != true {
		return nil
	}
	var encoded string
	inbounds, _ := cfg["inbounds"].([]M)
	for _, inbound := range inbounds {
		if inbound["protocol"] != "hysteria" {
			continue
		}
		stream, _ := inbound["streamSettings"].(M)
		tlsSettings, _ := stream["tlsSettings"].(M)
		encoded, _ = tlsSettings["echServerKeys"].(string)
		break
	}
	if encoded == "" {
		return fmt.Errorf("hysteria2 ECH: missing or unreadable server keys")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fmt.Errorf("hysteria2 ECH: invalid server key encoding")
	}
	keys, err := xrayTLS.ConvertToGoECHKeys(data)
	if err != nil || len(keys) == 0 {
		return fmt.Errorf("hysteria2 ECH: invalid server key list")
	}
	for _, key := range keys {
		if len(key.PrivateKey) == 0 || len(key.Config) == 0 {
			return fmt.Errorf("hysteria2 ECH: invalid server key entry")
		}
	}
	return nil
}
