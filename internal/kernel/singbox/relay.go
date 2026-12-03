package singbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/probeauth"
	"github.com/sagernet/sing-box/adapter"
)

const relayLandingInboundTag = "relay-in"

type relayIdentity struct {
	UserID int
	UUID   string
}

// 线路身份只用于核心内部选路，日志中的名称不包含可用于认证的原始凭据。
func relayUserName(user model.UserSpec, routeID int) string {
	digest := sha256.Sum256([]byte(user.UUID))
	return fmt.Sprintf("relay-u%d-r%d-%x", user.ID, routeID, digest[:16])
}

// 与面板 applyVlessRoute 保持一致；HY2 必须保留原始字符串的大小写。
func relayCredential(user model.UserSpec, routeID int) string {
	if len(user.UUID) != 36 {
		return ""
	}
	return user.UUID[:14] + fmt.Sprintf("%04x", routeID) + user.UUID[18:]
}

func relayRouteIDs(nc *model.NodeSpec) []int {
	if !nc.IsRelayEntry() {
		return nil
	}
	ids := make([]int, 0, len(nc.Relay.Children)+1)
	ids = append(ids, nc.Relay.RouteID)
	for _, child := range nc.Relay.Children {
		ids = append(ids, child.RouteID)
	}
	return ids
}

func configureRelayUsers(inbound M, nc *model.NodeSpec, users []model.UserSpec) {
	if inbound == nil || !nc.IsRelayEntry() {
		return
	}
	routes := relayRouteIDs(nc)
	aliases := make([]M, 0, len(users)*len(routes))
	for _, user := range users {
		for _, routeID := range routes {
			if !user.AllowsRelayRoute(routeID) {
				continue
			}
			credential := relayCredential(user, routeID)
			alias := M{"name": relayAuthName(nc, user, routeID)}
			switch nc.Protocol {
			case "vless", "vmess":
				alias["uuid"] = credential
				if nc.Protocol == "vless" && nc.Flow != "" {
					alias["flow"] = nc.Flow
				}
			case "tuic":
				alias["uuid"], alias["password"] = credential, credential
			case "socks", "http", "naive":
				alias = M{"username": credential, "password": credential}
			case "shadowsocks":
				alias["password"] = model.RelayShadowsocksKey(credential, nc.Cipher)
			default:
				alias["password"] = credential
			}
			aliases = append(aliases, alias)
		}
	}
	inbound["users"] = aliases
}

func buildRelayRoutingRules(nc *model.NodeSpec, users []model.UserSpec) []M {
	if !nc.IsRelayEntry() || len(users) == 0 {
		return nil
	}
	rules := make([]M, 0, len(nc.Relay.Children)+1)
	add := func(routeID int, tag string) {
		names := make([]string, 0, len(users))
		for _, user := range users {
			if !user.AllowsRelayRoute(routeID) {
				continue
			}
			names = append(names, relayAuthName(nc, user, routeID))
		}
		if len(names) == 0 {
			return
		}
		rules = append(rules, M{"auth_user": names, "action": "route", "outbound": tag})
	}
	add(nc.Relay.RouteID, "direct")
	for _, child := range nc.Relay.Children {
		add(child.RouteID, child.Tag)
	}
	return rules
}

func buildRelayOutbounds(nc *model.NodeSpec) []M {
	if !nc.IsRelayEntry() {
		return nil
	}
	outbounds := make([]M, 0, len(nc.Relay.Children))
	for _, child := range nc.Relay.Children {
		protocol := strings.ToLower(strings.TrimSpace(child.Protocol))
		if protocol == "wireguard" {
			continue
		}
		outbound := M{"tag": child.Tag, "type": protocol, "server": child.Address, "server_port": child.Port}
		if protocol == "shadowsocks" {
			outbound["method"], outbound["password"] = child.Cipher, child.Password
		}
		if child.Proxy != nil {
			p := child.Proxy
			switch protocol {
			case "vless":
				outbound["uuid"], outbound["packet_encoding"] = p.ID, "xudp"
				if p.Flow != "" {
					outbound["flow"] = p.Flow
				}
			case "vmess":
				outbound["uuid"], outbound["security"] = p.ID, "aes-128-gcm"
			case "trojan", "anytls":
				outbound["password"] = p.ID
			case "hysteria":
				outbound["type"], outbound["password"] = "hysteria2", p.ID
				if p.UpMbps > 0 {
					outbound["up_mbps"] = p.UpMbps
				}
				if p.DownMbps > 0 {
					outbound["down_mbps"] = p.DownMbps
				}
				if p.ObfsPassword != "" {
					outbound["obfs"] = M{"type": "salamander", "password": p.ObfsPassword}
				}
			case "tuic":
				outbound["uuid"], outbound["password"] = p.ID, p.ID
				outbound["congestion_control"], outbound["udp_relay_mode"] = p.CongestionControl, p.UDPRelayMode
			case "socks", "http", "mieru":
				outbound["username"], outbound["password"] = p.ID, p.ID
				if protocol == "socks" {
					outbound["version"] = "5"
				}
				if protocol == "mieru" {
					outbound["transport"], outbound["traffic_pattern"] = p.Transport, p.TrafficPattern
				}
			}
			if protocol == "vless" || protocol == "vmess" || protocol == "trojan" {
				network, _ := model.NormalizeRelayVLESSNetwork(p.Network)
				applyTransport(outbound, &model.NodeSpec{Network: network, NetworkSettings: p.NetworkSettings})
			}
			if protocol == "shadowsocks" && p.Plugin != "" {
				outbound["plugin"] = p.Plugin
				options := "mode=websocket;mux=0"
				if path, _ := p.NetworkSettings["path"].(string); path != "" {
					options += ";path=" + path
				}
				if host, _ := p.NetworkSettings["host"].(string); host != "" {
					options += ";host=" + host
				}
				if p.TLS != 0 {
					options += ";tls"
					if host, _ := p.NetworkSettings["host"].(string); host == "" {
						options += ";host=" + fmt.Sprint(p.TLSSettings["server_name"])
					}
					if cert, _ := p.TLSSettings["certificate"].(string); cert != "" {
						cert = strings.ReplaceAll(strings.ReplaceAll(cert, "-----BEGIN CERTIFICATE-----", ""), "-----END CERTIFICATE-----", "")
						options += ";certRaw=" + strings.Join(strings.Fields(cert), "")
					}
				}
				outbound["plugin_opts"] = options
			} else if p.TLS != 0 {
				tls := relayClientTLS(p)
				if protocol == "tuic" || protocol == "hysteria" {
					if tls["alpn"] == nil {
						tls["alpn"] = []string{"h3"}
					}
				}
				outbound["tls"] = tls
			}
		}
		outbounds = append(outbounds, outbound)
	}
	return outbounds
}

// 落地只接受内部凭据；无面板用户时也必须正常监听，且不能重复上报用户流量。
func buildRelayLandingInbound(nc *model.NodeSpec, tc kernel.TLSCert) M {
	if nc.Relay.Protocol == "wireguard" {
		return nil
	}
	landing := *nc
	landing.Relay = nil
	landing.Protocol = strings.ToLower(strings.TrimSpace(nc.Relay.Protocol))
	if nc.Relay.ListenPort != 0 {
		landing.ServerPort = nc.Relay.ListenPort
	}
	if landing.ListenIP == "" {
		landing.ListenIP = "::"
	}
	if landing.Protocol == "shadowsocks" {
		return M{"type": "shadowsocks", "tag": relayLandingInboundTag, "listen": landing.ListenIP,
			"listen_port": landing.ServerPort, "udp_fragment": true,
			"method": nc.Relay.Cipher, "password": nc.Relay.Password}
	}
	if nc.Relay.Proxy == nil {
		return nil
	}
	landing.Network, _ = model.NormalizeRelayVLESSNetwork(landing.Network)
	inbound := buildInbound(&landing, []model.UserSpec{{UUID: nc.Relay.Proxy.ID}}, tc)
	inbound["tag"] = relayLandingInboundTag
	if users, ok := inbound["users"].([]M); ok {
		for _, user := range users {
			if _, named := user["name"]; named && landing.Protocol != "mieru" {
				user["name"] = "relay-transit"
			}
		}
	}
	return inbound
}

func (s *SingBox) GetRelayTraffic(context.Context) (map[int][2]int64, error) {
	return s.traffic.relaySnapshot(), nil
}

// WireGuard 使用端点而非已移除的旧版出站；用户态收发不创建系统网卡。
func buildRelayWireGuardEndpoints(nc *model.NodeSpec) []M {
	endpoint := func(tag string, w *model.RelayWireGuardConfig) M {
		peers := []M{{"public_key": w.PeerPublicKey, "allowed_ips": w.AllowedIPs, "persistent_keepalive_interval": w.Keepalive}}
		if len(w.Peers) > 0 {
			peers = nil
			for _, peer := range w.Peers {
				peers = append(peers, M{"public_key": peer.PublicKey, "allowed_ips": peer.AllowedIPs, "persistent_keepalive_interval": w.Keepalive})
			}
		}
		return M{"type": "wireguard", "tag": tag, "system": false,
			"private_key": w.PrivateKey, "address": w.Address, "mtu": w.MTU,
			"peers": peers}
	}
	var endpoints []M
	if nc.IsRelayLanding() && nc.Relay.Protocol == "wireguard" && nc.Relay.WireGuard != nil {
		e := endpoint(relayLandingInboundTag, nc.Relay.WireGuard)
		port := nc.Relay.ListenPort
		if port == 0 {
			port = nc.ServerPort
		}
		e["listen_port"] = port
		endpoints = append(endpoints, e)
	}
	if nc.IsRelayEntry() {
		for _, child := range nc.Relay.Children {
			if child.Protocol != "wireguard" || child.WireGuard == nil {
				continue
			}
			e := endpoint(child.Tag, child.WireGuard)
			peer := e["peers"].([]M)[0]
			peer["address"], peer["port"] = child.Address, child.Port
			endpoints = append(endpoints, e)
		}
	}
	return endpoints
}

func (s *SingBox) GetRelayUserTraffic(context.Context) (map[int]map[int][2]int64, error) {
	return s.traffic.relayUserSnapshot(), nil
}

// GetRelayUserAlive 返回中转入口按实际出网节点拆分的在线来源。
func (s *SingBox) GetRelayUserAlive(context.Context) (map[int]map[int]map[string]bool, error) {
	ct := s.connTrackerSafe()
	if ct == nil {
		return nil, nil
	}
	return ct.relaySourceSnapshot(), nil
}

var _ kernel.RelayTrafficReader = (*SingBox)(nil)
var _ kernel.RelayUserTrafficReader = (*SingBox)(nil)
var _ kernel.RelayUserAliveReader = (*SingBox)(nil)

// GetConnectionSnapshot 读取用户连接计数，并按入口实际出网节点拆分。
func (s *SingBox) GetConnectionSnapshot(context.Context) (map[int]int, map[int]map[int]int, error) {
	ct := s.connTrackerSafe()
	if ct == nil {
		return nil, nil, nil
	}
	counts := make(map[int]int)
	ct.usersMu.RLock()
	for uid, stats := range ct.users {
		if n := stats.currentConns(); n > 0 {
			counts[uid] = n
		}
	}
	ct.usersMu.RUnlock()
	relay := make(map[int]map[int]int)
	ct.relaySourceMu.Lock()
	for key, ips := range ct.relaySources {
		for _, n := range ips {
			if n > 0 {
				if relay[key.userID] == nil {
					relay[key.userID] = make(map[int]int)
				}
				relay[key.userID][key.nodeID] += n
			}
		}
	}
	ct.relaySourceMu.Unlock()
	return counts, relay, nil
}

var _ kernel.ConnectionSnapshotReader = (*SingBox)(nil)

// relaySourceKey 标识中转入口上的用户和实际出网节点，节点 0 表示入口直连。
type relaySourceKey struct {
	userID int
	nodeID int
}

// trackRelaySource 在中转入口登记本连接的来源 IP，返回关闭时的回收函数；其他节点返回 nil。
// 出网节点取实际选中的出站，与中转流量归属使用同一判定。
func (t *ConnTracker) trackRelaySource(userID int, outbound adapter.Outbound, sourceIP string) func() {
	if userID <= 0 {
		return nil
	}
	t.usersMu.RLock()
	entry := t.relayEntry
	nodeID := 0
	if outbound != nil {
		nodeID = t.relayNodes[outbound.Tag()]
	}
	t.usersMu.RUnlock()
	if !entry {
		return nil
	}

	key := relaySourceKey{userID: userID, nodeID: nodeID}
	t.relaySourceMu.Lock()
	if t.relaySources == nil {
		t.relaySources = make(map[relaySourceKey]map[string]int)
	}
	if t.relaySources[key] == nil {
		t.relaySources[key] = make(map[string]int)
	}
	t.relaySources[key][sourceIP]++
	t.relaySourceMu.Unlock()

	return func() {
		t.relaySourceMu.Lock()
		defer t.relaySourceMu.Unlock()
		ips := t.relaySources[key]
		if ips == nil {
			return
		}
		if ips[sourceIP]--; ips[sourceIP] <= 0 {
			delete(ips, sourceIP)
		}
		if len(ips) == 0 {
			delete(t.relaySources, key)
		}
	}
}

func (t *ConnTracker) relaySourceSnapshot() map[int]map[int]map[string]bool {
	t.relaySourceMu.Lock()
	defer t.relaySourceMu.Unlock()
	if len(t.relaySources) == 0 {
		return nil
	}
	out := make(map[int]map[int]map[string]bool)
	for key, ips := range t.relaySources {
		if len(ips) == 0 {
			continue
		}
		if out[key.userID] == nil {
			out[key.userID] = make(map[int]map[string]bool)
		}
		set := make(map[string]bool, len(ips))
		for ip := range ips {
			set[ip] = true
		}
		out[key.userID][key.nodeID] = set
	}
	return out
}

func (t *ConnTracker) setNodeUsers(nc *model.NodeSpec, users []model.UserSpec) {
	t.replaceNodeUsers(nc, users)
	t.RefreshSpeedLimits()
}

func (t *ConnTracker) replaceNodeUsers(nc *model.NodeSpec, users []model.UserSpec) {
	users = model.WithHealthProbeUsers(nc, users)
	probeNames := make(map[string]bool)
	identities := make(map[string]relayIdentity)
	userMap := buildUserMap(users)
	if nc.Protocol == "naive" && nc.NaiveUsername != "uuid" && nc.HealthProbeIdentity() != nil {
		userMap["-1"] = probeauth.UserID
	}
	loadKeys := make(map[string]int)
	nodes := make(map[string]int)
	if nc.IsRelayLanding() {
		userMap = make(map[string]int)
	} else if nc.IsRelayEntry() {
		userMap = make(map[string]int)
		routes := relayRouteIDs(nc)
		for _, user := range users {
			for _, route := range routes {
				if !user.AllowsRelayRoute(route) {
					continue
				}
				name := relayAuthName(nc, user, route)
				userMap[name] = user.ID
				identities[name] = relayIdentity{UserID: user.ID, UUID: user.UUID}
			}
		}
		for _, child := range nc.Relay.Children {
			nodes[child.Tag] = child.NodeID
			loadKeys[child.Tag] = child.LoadKey()
		}
	}
	t.usersMu.Lock()
	for name, id := range userMap {
		if id == probeauth.UserID {
			probeNames[name] = true
		}
	}
	t.probeNames = probeNames
	t.relayLoadKeys = loadKeys
	t.uuidMap, t.identities, t.relayNodes = userMap, identities, nodes
	t.relayEntry = nc.IsRelayEntry()
	t.relayAccounting = nc.IsRelayEntry() && nc.Relay.Accounting == "routes"
	t.anonymous = nc.IsDirectWireGuard() || nc.IsRelayLanding()
	for _, uid := range userMap {
		if uid <= 0 {
			continue
		}
		if t.users[uid] == nil {
			t.users[uid] = &userStats{userTraffic: t.traffic.user(uid), ips: make(map[string]int)}
		}
	}
	t.usersMu.Unlock()
	var allowed map[string]bool
	if nc.IsRelayEntry() {
		allowed = make(map[string]bool, len(userMap))
		for name := range userMap {
			allowed[name] = true
		}
	}
	t.relayAccess.Replace(allowed)
}

// 使用实际选中的出站归属流量；管理员覆盖选路时不能计入原计划的落地。
func (t *ConnTracker) resolveUser(name string, outbound adapter.Outbound) (string, int, *userStats, relayCounters, bool) {
	t.usersMu.RLock()
	uid := t.uuidMap[name]
	user := t.users[uid]
	canonical := name
	if identity, ok := t.identities[name]; ok {
		canonical = identity.UUID
	}
	nodeID, loadKey := 0, 0
	if outbound != nil {
		nodeID = t.relayNodes[outbound.Tag()]
		loadKey = t.relayLoadKeys[outbound.Tag()]
	}
	// 旧 QUIC 会话保留原认证名称；普通节点也必须拒绝已删除或轮换的身份。
	allowed := uid > 0 || t.anonymous
	countDirect := t.relayAccounting
	t.usersMu.RUnlock()
	if nodeID == 0 && !countDirect {
		return canonical, uid, user, relayCounters{}, allowed
	}
	return canonical, uid, user, t.traffic.relayCounters(uid, nodeID, loadKey), allowed
}

func relayAuthName(nc *model.NodeSpec, user model.UserSpec, route int) string {
	switch nc.Protocol {
	case "socks", "http", "naive", "mieru":
		return relayCredential(user, route)
	default:
		return relayUserName(user, route)
	}
}

func relayClientTLS(p *model.RelayProxyConfig) M {
	settings := p.TLSSettings
	if p.TLS == 2 {
		settings = p.RealitySettings
	}
	tls := M{"enabled": true, "server_name": settings["server_name"]}
	if p.TLS == 1 {
		if certificate, _ := settings["certificate"].(string); certificate != "" {
			tls["certificate"] = []string{certificate}
		}
		if alpn := settings["alpn"]; alpn != nil {
			tls["alpn"] = alpn
		}
		if ech, _ := settings["ech_config"].(string); ech != "" {
			tls["ech"] = M{"enabled": true, "config": []string{ech}}
		}
	}
	if fingerprint, _ := settings["fingerprint"].(string); fingerprint != "" {
		tls["utls"] = M{"enabled": true, "fingerprint": fingerprint}
	}
	if p.TLS == 2 {
		tls["reality"] = M{"enabled": true, "public_key": settings["public_key"], "short_id": settings["short_id"]}
		if tls["utls"] == nil {
			tls["utls"] = M{"enabled": true, "fingerprint": "chrome"}
		}
	}
	return tls
}
