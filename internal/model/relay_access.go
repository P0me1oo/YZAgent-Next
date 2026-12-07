package model

import (
	"slices"
	"strconv"
	"strings"
)

// 保留 nil 与空列表的区别，避免复制时把拒绝全部变成旧面板兼容模式。
func CloneRelayRoutes(routes []int) []int {
	if routes == nil {
		return nil
	}
	return append([]int{}, routes...)
}

func (u UserSpec) AllowsRelayRoute(route int) bool {
	return u.RelayRoutes == nil || slices.Contains(u.RelayRoutes, route)
}

// 线路顺序不影响权限，但缺省权限与明确的空权限必须有不同的摘要。
func (u UserSpec) RelayRoutesKey() string {
	if u.RelayRoutes == nil {
		return "null"
	}
	if len(u.RelayRoutes) == 0 {
		return "[]"
	}
	routes := CloneRelayRoutes(u.RelayRoutes)
	slices.Sort(routes)
	routes = slices.Compact(routes)
	var b strings.Builder
	b.WriteByte('[')
	for i, r := range routes {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(r))
	}
	b.WriteByte(']')
	return b.String()
}

func RelayPermissionsChanged(previous, next []UserSpec) bool {
	if len(previous) != len(next) {
		return true
	}
	old := make(map[int]string, len(previous))
	for _, user := range previous {
		old[user.ID] = user.RelayRoutesKey()
	}
	for _, user := range next {
		val, exists := old[user.ID]
		if !exists || val != user.RelayRoutesKey() {
			return true
		}
	}
	return false
}

func (n *NodeSpec) RelayRouteIDs() []int {
	if !n.IsRelayEntry() {
		return nil
	}
	routes := make([]int, 0, len(n.Relay.Children)+1)
	routes = append(routes, n.Relay.RouteID)
	for _, child := range n.Relay.Children {
		routes = append(routes, child.RouteID)
	}
	return routes
}
