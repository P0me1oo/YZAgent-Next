package singbox

import (
	"context"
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

func configureRelayUsers(inbound M, nc *model.NodeSpec, users []model.UserSpec) {
	if inbound == nil || !nc.IsRelayEntry() {
		return
	}
	routes := nc.RelayRouteIDs()
	aliases := make([]M, 0, len(users)*len(routes))
	for _, user := range users {
		for _, routeID := range routes {
			if !user.AllowsRelayRoute(routeID) {
				continue
			}
			credential := model.RelayCredential(user, routeID)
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
		if m := child.Multiplex; m != nil && m.Enabled {
			outbound["multiplex"] = m
		}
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
	if landing.Protocol == "hysteria" && landing.Version == 0 {
		landing.Version = 2
	}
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
	return ct.sessions.RelayUserAlive(), nil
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
	return t.sessions.TrackRelaySource(userID, nodeID, sourceIP)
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
	loadKeys := make(map[string]int)
	nodes := make(map[string]int)
	if nc.IsRelayLanding() {
		userMap = make(map[string]int)
	} else if nc.IsRelayEntry() {
		userMap = make(map[string]int)
		routes := nc.RelayRouteIDs()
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
	ids := make([]int, 0, len(userMap))
	for _, uid := range userMap {
		if uid <= 0 {
			continue
		}
		ids = append(ids, uid)
		if t.users[uid] == nil {
			t.users[uid] = &userStats{userTraffic: t.traffic.user(uid)}
		}
	}
	t.usersMu.Unlock()
	t.sessions.EnsureUsers(ids...)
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
		return model.RelayCredential(user, route)
	default:
		return model.RelayUserName(user, route)
	}
}

func relayClientTLS(p *model.RelayProxyConfig) M {
	spec := kernel.ExtractRelayClientTLS(p)
	tls := M{"enabled": true, "server_name": spec.RawSNI}
	if spec.Mode == 1 {
		if spec.Certificate != "" {
			tls["certificate"] = []string{spec.Certificate}
		}
		if spec.RawALPN != nil {
			tls["alpn"] = spec.RawALPN
		}
		if spec.ECHConfig != "" {
			tls["ech"] = M{"enabled": true, "config": []string{spec.ECHConfig}}
		}
	}
	if spec.Fingerprint != "" && p.Network != "quic" {
		tls["utls"] = M{"enabled": true, "fingerprint": spec.Fingerprint}
	}
	if spec.Mode == 2 {
		shortID := spec.RawShortID
		if spec.ShortID != "" {
			shortID = spec.ShortID
		}
		tls["reality"] = M{"enabled": true, "public_key": spec.RawPubKey, "short_id": shortID}
	}
	return tls
}
