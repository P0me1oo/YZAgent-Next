package singbox

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	singM "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

func parseDirectSendThrough(settings map[string]any) (netip.Addr, error) {
	raw, exists := settings["send_through"]
	if !exists {
		return netip.Addr{}, nil
	}
	value, ok := raw.(string)
	address, err := netip.ParseAddr(strings.TrimSpace(value))
	address = address.Unmap()
	if !ok || err != nil || address.IsUnspecified() || address.IsMulticast() || address.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("settings.send_through must be a concrete IPv4 or IPv6 source address")
	}
	return address, nil
}

func applyDirectSendThrough(m M) error {
	source, err := parseDirectSendThrough(m)
	if err != nil {
		return err
	}
	if !source.IsValid() {
		return nil
	}
	bindField, familyStrategy, otherBind := "inet6_bind_address", "ipv6_only", "inet4_bind_address"
	if source.Is4() {
		bindField, familyStrategy, otherBind = "inet4_bind_address", "ipv4_only", "inet6_bind_address"
	}
	if value, exists := m[otherBind]; exists && value != nil {
		return fmt.Errorf("settings.send_through conflicts with settings.%s", otherBind)
	}
	if value, exists := m[bindField]; exists && value != nil {
		text, ok := value.(string)
		address, parseErr := netip.ParseAddr(strings.TrimSpace(text))
		if !ok || parseErr != nil || address.Unmap() != source {
			return fmt.Errorf("settings.send_through conflicts with settings.%s", bindField)
		}
	}
	if native, exists := m["domain_strategy"]; exists && native != nil && native != familyStrategy {
		return fmt.Errorf("settings.send_through conflicts with settings.domain_strategy")
	}
	if resolver, ok := m["domain_resolver"].(map[string]any); ok {
		if native, exists := resolver["strategy"]; exists && native != nil && native != "" && native != "as_is" && native != familyStrategy {
			return fmt.Errorf("settings.send_through conflicts with settings.domain_resolver.strategy")
		}
	}
	m[bindField] = source.String()
	m["domain_strategy"] = familyStrategy
	delete(m, "send_through")
	return nil
}

// 每个实例独立注册，单地址绑定与公网目标防护走包装出站；其余原生出站保持上游行为。
func directOutboundContext(ctx context.Context, custom []model.OutboundConfig, protected ...map[string]bool) (context.Context, error) {
	bindings := make(map[string]netip.Addr)
	for i, entry := range custom {
		if !model.IsDirectOutbound(entry.Protocol) {
			continue
		}
		source, err := parseDirectSendThrough(entry.Settings)
		if err != nil {
			return nil, fmt.Errorf("custom_outbounds[%d]: %w", i, err)
		}
		if source.IsValid() {
			bindings[entry.Tag] = source
		}
	}
	registry := newOutboundRegistry()
	registerDNSAccounting(registry)
	var guarded map[string]bool
	if len(protected) != 0 {
		guarded = protected[0]
	}
	if len(bindings) > 0 || len(guarded) > 0 {
		outbound.Register[option.DirectOutboundOptions](registry, C.TypeDirect,
			func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.DirectOutboundOptions) (adapter.Outbound, error) {
				base, err := direct.NewOutbound(ctx, router, logger, tag, options)
				if err != nil {
					return nil, err
				}
				source, restricted := bindings[tag]
				if !restricted && !guarded[tag] {
					return base, nil
				}
				return &sourceBoundDirect{Outbound: base.(*direct.Outbound), source: source, guarded: guarded[tag],
					dns: service.FromContext[adapter.DNSRouter](ctx), resolver: options.DomainResolver}, nil
			})
	}
	return box.Context(ctx, newInboundRegistry(), registry, include.EndpointRegistry(),
		include.DNSTransportRegistry(), include.ServiceRegistry(), include.CertificateProviderRegistry()), nil
}

// sing-box 只设置 inet4_bind_address 时，IPv6 拨号仍能走未绑定的默认出口。
// 这里保留 Xray sendThrough 的单一源地址约束，也覆盖路由已解析地址的快速路径。
type sourceBoundDirect struct {
	*direct.Outbound
	source   netip.Addr
	guarded  bool
	dns      adapter.DNSRouter
	resolver *option.DomainResolveOptions
}

func (s *sourceBoundDirect) checkDestination(destination singM.Socksaddr) error {
	if destination.Addr.IsValid() && s.source.IsValid() && destination.Addr.Unmap().Is4() != s.source.Is4() {
		return fmt.Errorf("destination address family is incompatible with send_through")
	}
	if destination.Addr.IsValid() && s.guarded && !kernel.IsPublicDestination(destination.Addr) {
		return fmt.Errorf("直连目标不在公网地址范围")
	}
	return nil
}

func (s *sourceBoundDirect) filterAddresses(destination singM.Socksaddr, addresses []netip.Addr) ([]netip.Addr, error) {
	if err := s.checkDestination(destination); err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return addresses, nil
	}
	filtered := make([]netip.Addr, 0, len(addresses))
	for _, address := range addresses {
		if address.IsValid() && s.checkDestination(singM.Socksaddr{Addr: address}) == nil {
			filtered = append(filtered, address.Unmap())
		}
	}
	if len(filtered) == 0 {
		if s.guarded {
			return nil, fmt.Errorf("直连域名没有符合地址族要求的公网地址")
		}
		return nil, fmt.Errorf("resolved addresses are incompatible with send_through")
	}
	return filtered, nil
}

func (s *sourceBoundDirect) resolvePublic(ctx context.Context, destination singM.Socksaddr) ([]netip.Addr, error) {
	if s.dns == nil {
		return nil, fmt.Errorf("直连出站缺少域名解析器")
	}
	var options adapter.DNSQueryOptions
	if s.resolver != nil && s.resolver.Server != "" {
		var err error
		options, err = dialer.NewDNSQueryOptions(ctx, s.resolver, false)
		if err != nil {
			return nil, err
		}
	}
	addresses, err := s.dns.Lookup(ctx, destination.Fqdn, options)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("直连域名没有可用的公网地址")
	}
	return s.filterAddresses(destination, addresses)
}

func (s *sourceBoundDirect) DialContext(ctx context.Context, network string, destination singM.Socksaddr) (net.Conn, error) {
	if err := s.checkDestination(destination); err != nil {
		return nil, err
	}
	if s.guarded && destination.IsFqdn() {
		addresses, err := s.resolvePublic(ctx, destination)
		if err != nil {
			return nil, err
		}
		return s.Outbound.DialParallel(ctx, network, destination, addresses)
	}
	// 映射地址须按实际 IPv4 地址拨号，否则上游会选到未绑定的 IPv6 拨号器。
	return s.Outbound.DialContext(ctx, network, destination.Unwrap())
}

func (s *sourceBoundDirect) ListenPacket(ctx context.Context, destination singM.Socksaddr) (net.PacketConn, error) {
	if err := s.checkDestination(destination); err != nil {
		return nil, err
	}
	if s.guarded && destination.IsFqdn() {
		addresses, err := s.resolvePublic(ctx, destination)
		if err != nil {
			return nil, err
		}
		destination.Addr, destination.Fqdn = addresses[0], ""
	}
	conn, err := s.Outbound.ListenPacket(ctx, destination.Unwrap())
	return s.wrapPacketConn(ctx, conn, err)
}

func (s *sourceBoundDirect) ListenPacketWithDestination(ctx context.Context, destination singM.Socksaddr) (net.PacketConn, netip.Addr, error) {
	if s.guarded && destination.IsFqdn() {
		return s.ListenSerialNetworkPacket(ctx, destination, nil, nil)
	}
	if err := s.checkDestination(destination); err != nil {
		return nil, netip.Addr{}, err
	}
	conn, address, err := s.Outbound.ListenPacketWithDestination(ctx, destination.Unwrap())
	conn, err = s.wrapPacketConn(ctx, conn, err)
	return conn, address, err
}

func (s *sourceBoundDirect) DialParallel(ctx context.Context, network string, destination singM.Socksaddr, addresses []netip.Addr) (net.Conn, error) {
	filtered, err := s.checkedAddresses(ctx, destination, addresses)
	if err != nil {
		return nil, err
	}
	return s.Outbound.DialParallel(ctx, network, destination.Unwrap(), filtered)
}

func (s *sourceBoundDirect) DialParallelNetwork(ctx context.Context, network string, destination singM.Socksaddr, addresses []netip.Addr,
	strategy *C.NetworkStrategy, fallbackDelay time.Duration,
) (net.Conn, error) {
	filtered, err := s.checkedAddresses(ctx, destination, addresses)
	if err != nil {
		return nil, err
	}
	return s.Outbound.DialParallelNetwork(ctx, network, destination.Unwrap(), filtered, strategy, fallbackDelay)
}

func (s *sourceBoundDirect) ListenSerialNetworkPacket(ctx context.Context, destination singM.Socksaddr, addresses []netip.Addr,
	strategy *C.NetworkStrategy,
) (net.PacketConn, netip.Addr, error) {
	filtered, err := s.checkedAddresses(ctx, destination, addresses)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	conn, address, err := s.Outbound.ListenSerialNetworkPacket(ctx, destination.Unwrap(), filtered, strategy)
	conn, err = s.wrapPacketConn(ctx, conn, err)
	return conn, address, err
}

func (s *sourceBoundDirect) checkedAddresses(ctx context.Context, dest singM.Socksaddr, addresses []netip.Addr) ([]netip.Addr, error) {
	if s.guarded && dest.IsFqdn() && len(addresses) == 0 {
		return s.resolvePublic(ctx, dest)
	}
	return s.filterAddresses(dest, addresses)
}

func (s *sourceBoundDirect) wrapPacketConn(ctx context.Context, conn net.PacketConn, err error) (net.PacketConn, error) {
	if err != nil {
		return nil, err
	}
	return &sourceBoundPacketConn{NetPacketConn: bufio.NewPacketConn(conn), source: s, ctx: ctx}, nil
}

type sourceBoundPacketConn struct {
	N.NetPacketConn
	source *sourceBoundDirect
	ctx    context.Context
}

func (c *sourceBoundPacketConn) checkedDestination(destination singM.Socksaddr) (singM.Socksaddr, error) {
	if c.source.guarded && destination.IsFqdn() {
		addresses, err := c.source.resolvePublic(c.ctx, destination)
		if err != nil {
			return singM.Socksaddr{}, err
		}
		destination.Addr, destination.Fqdn = addresses[0], ""
	}
	return destination.Unwrap(), c.source.checkDestination(destination)
}

func (c *sourceBoundPacketConn) WriteTo(payload []byte, destination net.Addr) (int, error) {
	addr, err := c.checkedDestination(singM.SocksaddrFromNet(destination))
	if err != nil {
		return 0, err
	}
	if addr.Addr.IsValid() {
		destination = addr.UDPAddr()
	}
	return c.NetPacketConn.WriteTo(payload, destination)
}

// 保留原生包接口中的域名与目标地址，不能经 net.UDPAddr 丢失域名信息。
func (c *sourceBoundPacketConn) WritePacket(buffer *buf.Buffer, destination singM.Socksaddr) error {
	checked, err := c.checkedDestination(destination)
	if err != nil {
		buffer.Release()
		return err
	}
	return c.NetPacketConn.WritePacket(buffer, checked)
}
