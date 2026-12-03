package xray

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
)

type relayAlias struct{ UserID, Route int }

func relayAliasEntry(n *model.NodeSpec) bool {
	if !n.IsRelayEntry() {
		return false
	}
	switch n.Protocol {
	case "vmess", "trojan", "shadowsocks", "socks", "http":
		return true
	}
	return false
}

func relayAliasEmail(u model.UserSpec, route int) string {
	hash := sha256.Sum256([]byte(u.UUID))
	return fmt.Sprintf("relay@%d:%d:%x", u.ID, route, hash[:16])
}

func buildRelayEntryInbound(kcfg config.KernelConfig, n *model.NodeSpec, users []model.UserSpec, tc kernel.TLSCert) M {
	plain := *n
	plain.Relay = nil
	base := buildInbound(kcfg, &plain, nil, tc)
	accounts := []M{}
	field := "clients"
	if n.Protocol == "socks" || n.Protocol == "http" {
		field = "accounts"
	}
	for _, user := range users {
		for _, route := range n.RelayRouteIDs() {
			if !user.AllowsRelayRoute(route) {
				continue
			}
			alias := user
			alias.UUID = model.RelayCredential(user, route)
			inbound := buildInbound(kcfg, &plain, []model.UserSpec{alias}, tc)
			account := inbound["settings"].(M)[field].([]M)[0]
			account["email"] = relayAliasEmail(user, route)
			if n.Protocol == "shadowsocks" {
				account["password"] = model.RelayShadowsocksKey(alias.UUID, n.Cipher)
			}
			accounts = append(accounts, account)
		}
	}
	base["settings"].(M)[field] = accounts
	return base
}

// Copy the per-request identity; protocol accounts and multiplexed sessions are shared.
func (d *LimitDispatcher) relayContext(ctx context.Context) context.Context {
	aliases := d.relayAliases.Load()
	inbound := session.InboundFromContext(ctx)
	if aliases == nil || inbound == nil || inbound.User == nil {
		return ctx
	}
	alias, ok := (*aliases)[inbound.User.Email]
	if !ok {
		return ctx
	} // Unknown aliases fail the explicit access list.
	copyInbound, copyUser := *inbound, *inbound.User
	copyUser.Email = userEmail(alias.UserID)
	copyInbound.User = &copyUser
	copyInbound.VlessRoute = xnet.Port(alias.Route)
	return session.ContextWithInbound(ctx, &copyInbound)
}

func relayPermissionsChanged(previous, next []model.UserSpec) bool {
	old := map[int]string{}
	for _, u := range previous {
		old[u.ID] = u.RelayRoutesKey()
	}
	for _, u := range next {
		if old[u.ID] != u.RelayRoutesKey() {
			return true
		}
	}
	return len(previous) != len(next)
}
