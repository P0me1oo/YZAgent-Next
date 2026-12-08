package singbox

import (
	"context"
	"net"
	"os"
	"strings"
	"time"

	anytls "github.com/sagernet/sing-anytls"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/common/listener"
	"github.com/sagernet/sing-box/common/mux"
	"github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/common/uot"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	tpShadowaead2022 "github.com/sagernet/sing-box/third_party/sing-shadowsocks/shadowaead_2022"
	tpVLESS "github.com/sagernet/sing-box/third_party/sing-vmess/vless"
	"github.com/sagernet/sing-box/transport/v2ray"
	singShadowsocks "github.com/sagernet/sing-shadowsocks"
	"github.com/sagernet/sing-vmess/packetaddr"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	E "github.com/sagernet/sing/common/exceptions"
	F "github.com/sagernet/sing/common/format"
	"github.com/sagernet/sing/common/logger"
	singM "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/common/ntp"
	singUOT "github.com/sagernet/sing/common/uot"
)

// ProtocolContext 构造带有无竞态 AnyTLS、Vision 指针安全 VLESS 出站及 SS2022 关闭修复入站的协议注册表上下文。
func ProtocolContext(ctx context.Context) context.Context {
	return box.Context(
		ctx,
		newInboundRegistry(),
		newOutboundRegistry(),
		include.EndpointRegistry(),
		include.DNSTransportRegistry(),
		include.ServiceRegistry(),
		include.CertificateProviderRegistry(),
	)
}

func newInboundRegistry() *inbound.Registry {
	registry := include.InboundRegistry()
	inbound.Register[option.AnyTLSInboundOptions](registry, C.TypeAnyTLS, newAnyTLSInbound)
	inbound.Register[option.ShadowsocksInboundOptions](registry, C.TypeShadowsocks, newShadowsocksInbound)
	return registry
}

func newOutboundRegistry() *outbound.Registry {
	registry := include.OutboundRegistry()
	outbound.Register[option.AnyTLSOutboundOptions](registry, C.TypeAnyTLS, newAnyTLSOutbound)
	outbound.Register[option.VLESSOutboundOptions](registry, C.TypeVLESS, newVLESSOutbound)
	return registry
}

// ─── AnyTLS Inbound & Outbound (github.com/sagernet/sing-anytls) ────────────

var (
	_ adapter.TCPInjectableInbound                = (*anytlsInbound)(nil)
	_ adapter.UpdatableInbound[option.AnyTLSUser] = (*anytlsInbound)(nil)
	_ adapter.OutboundWithMultiplex               = (*anytlsOutbound)(nil)
	_ adapter.InterfaceUpdateListener             = (*anytlsOutbound)(nil)
)

type anytlsInbound struct {
	inbound.Adapter
	tlsConfig tls.ServerConfig
	router    adapter.ConnectionRouterEx
	logger    logger.ContextLogger
	listener  *listener.Listener
	service   *anytls.MultiService[string]
}

func newAnyTLSInbound(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.AnyTLSInboundOptions) (adapter.Inbound, error) {
	inb := &anytlsInbound{
		Adapter: inbound.NewAdapter(C.TypeAnyTLS, tag),
		router:  uot.NewRouter(router, logger),
		logger:  logger,
	}
	if options.TLS != nil && options.TLS.Enabled {
		tlsConfig, err := tls.NewServer(ctx, logger, common.PtrValueOrDefault(options.TLS))
		if err != nil {
			return nil, err
		}
		inb.tlsConfig = tlsConfig
	}
	var paddingScheme []byte
	if len(options.PaddingScheme) > 0 {
		paddingScheme = []byte(strings.Join(options.PaddingScheme, "\n"))
	}
	svc, err := anytls.NewMultiService[string](anytls.ServiceOptions{
		PaddingScheme: paddingScheme,
		Handler:       (*anytlsInboundHandler)(inb),
		Logger:        logger,
	})
	if err != nil {
		return nil, err
	}
	if err := svc.UpdateUsers(
		common.Map(options.Users, func(it option.AnyTLSUser) string { return it.Name }),
		common.Map(options.Users, func(it option.AnyTLSUser) string { return it.Password }),
	); err != nil {
		return nil, err
	}
	inb.service = svc
	inb.listener = listener.New(listener.Options{
		Context:           ctx,
		Logger:            logger,
		Network:           []string{N.NetworkTCP},
		Listen:            options.ListenOptions,
		ConnectionHandler: inb,
	})
	return inb, nil
}

func (h *anytlsInbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	if h.tlsConfig != nil {
		if err := h.tlsConfig.Start(); err != nil {
			return err
		}
		scope.Add(h.tlsConfig.Close)
	}
	if err := h.listener.Start(); err != nil {
		return err
	}
	scope.Add(h.listener.Close)
	return nil
}

func (h *anytlsInbound) UpdateUsers(users []option.AnyTLSUser) error {
	return h.service.UpdateUsers(
		common.Map(users, func(it option.AnyTLSUser) string { return it.Name }),
		common.Map(users, func(it option.AnyTLSUser) string { return it.Password }),
	)
}

func (h *anytlsInbound) NewConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if h.tlsConfig != nil {
		tlsConn, err := tls.ServerHandshake(ctx, conn, h.tlsConfig)
		if err != nil {
			N.CloseOnHandshakeFailure(conn, onClose, err)
			h.logger.ErrorContext(ctx, E.Cause(err, "process connection from ", metadata.Source, ": TLS handshake"))
			return
		}
		conn = tlsConn
	}
	err := h.service.NewConnection(adapter.WithContext(ctx, &metadata), conn, metadata.Source, onClose)
	if err != nil {
		N.CloseOnHandshakeFailure(conn, onClose, err)
		h.logger.ErrorContext(ctx, E.Cause(err, "process connection from ", metadata.Source))
	}
}

type anytlsInboundHandler anytlsInbound

func (h *anytlsInboundHandler) NewConnectionEx(ctx context.Context, conn net.Conn, source singM.Socksaddr, destination singM.Socksaddr, onClose N.CloseHandlerFunc) {
	var metadata adapter.InboundContext
	metadata.Inbound = h.Tag()
	metadata.InboundType = h.Type()
	//nolint:staticcheck
	metadata.InboundDetour = h.listener.ListenOptions().Detour
	metadata.Source = source
	metadata.Destination = destination.Unwrap()
	if userName, _ := auth.UserFromContext[string](ctx); userName != "" {
		metadata.User = userName
		h.logger.InfoContext(ctx, "[", userName, "] inbound connection to ", metadata.Destination)
	} else {
		h.logger.InfoContext(ctx, "inbound connection to ", metadata.Destination)
	}
	h.router.RouteConnectionEx(ctx, conn, metadata, onClose)
}

type anytlsOutbound struct {
	outbound.Adapter
	dialer        tls.Dialer
	server        singM.Socksaddr
	tlsConfig     tls.Config
	clientOptions anytls.ClientOptions
	client        *anytls.Client
	uotClient     *singUOT.Client
	logger        log.ContextLogger
}

func newAnyTLSOutbound(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, options option.AnyTLSOutboundOptions) (adapter.Outbound, error) {
	out := &anytlsOutbound{
		Adapter: outbound.NewAdapterWithDialerOptions(C.TypeAnyTLS, tag, []string{N.NetworkTCP, N.NetworkUDP}, options.DialerOptions),
		server:  options.ServerOptions.Build(),
		logger:  logger,
	}
	if options.TLS == nil || !options.TLS.Enabled {
		return nil, C.ErrTLSRequired
	}
	if options.DialerOptions.TCPFastOpen {
		return nil, E.New("tcp_fast_open is not supported with anytls outbound")
	}
	tlsConfig, err := tls.NewClient(ctx, logger, options.Server, common.PtrValueOrDefault(options.TLS))
	if err != nil {
		return nil, err
	}
	out.tlsConfig = tlsConfig
	outboundDialer, err := dialer.NewWithOptions(dialer.Options{
		Context:        ctx,
		Options:        options.DialerOptions,
		RemoteIsDomain: options.ServerIsDomain(),
	})
	if err != nil {
		return nil, err
	}
	out.dialer = tls.NewDialer(outboundDialer, tlsConfig)
	out.clientOptions = anytls.ClientOptions{
		Password:                 options.Password,
		ClientMetadata:           options.ClientMetadata,
		DialOut:                  out.dialOut,
		IdleSessionCheckInterval: options.IdleSessionCheckInterval.Build(),
		IdleSessionTimeout:       options.IdleSessionTimeout.Build(),
		MinIdleSession:           options.MinIdleSession,
		Logger:                   logger,
	}
	return out, nil
}

func (h *anytlsOutbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateInitialize {
		return nil
	}
	client, err := anytls.NewClient(h.clientOptions)
	if err != nil {
		return err
	}
	scope.Add(client.Close)
	h.client = client
	h.uotClient = &singUOT.Client{
		Dialer:  anytlsDialer(client.DialContext),
		Version: singUOT.Version,
	}
	return nil
}

type anytlsDialer func(ctx context.Context, destination singM.Socksaddr) (net.Conn, error)

func (d anytlsDialer) DialContext(ctx context.Context, _ string, destination singM.Socksaddr) (net.Conn, error) {
	return d(ctx, destination)
}

func (d anytlsDialer) ListenPacket(context.Context, singM.Socksaddr) (net.PacketConn, error) {
	return nil, os.ErrInvalid
}

func (h *anytlsOutbound) dialOut(ctx context.Context) (net.Conn, error) {
	return h.dialer.DialTLSContext(ctx, h.server)
}

func (h *anytlsOutbound) MultiplexEnabled() bool {
	return true
}

func (h *anytlsOutbound) InterfaceUpdated(context.Context) {
	if h.client != nil {
		h.client.Reset()
	}
}

func (h *anytlsOutbound) SetKeepIdleConnections(keep bool) {
	if h.client != nil {
		h.client.SetKeepIdleConnections(keep)
	}
}

func (h *anytlsOutbound) CloseIdleConnections() {
	if h.client != nil {
		h.client.CloseIdleConnections()
	}
}

func (h *anytlsOutbound) DialContext(ctx context.Context, network string, destination singM.Socksaddr) (net.Conn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = h.Tag()
	metadata.Destination = destination
	switch N.NetworkName(network) {
	case N.NetworkTCP:
		h.logger.InfoContext(ctx, "outbound connection to ", destination)
		return h.client.DialContext(ctx, destination)
	case N.NetworkUDP:
		h.logger.InfoContext(ctx, "outbound UoT packet connection to ", destination)
		return h.uotClient.DialContext(ctx, network, destination)
	}
	return nil, os.ErrInvalid
}

func (h *anytlsOutbound) ListenPacket(ctx context.Context, destination singM.Socksaddr) (net.PacketConn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = h.Tag()
	metadata.Destination = destination
	h.logger.InfoContext(ctx, "outbound UoT packet connection to ", destination)
	return h.uotClient.ListenPacket(ctx, destination)
}

// ─── VLESS Outbound (third_party/sing-vmess/vless) ──────────────────────────

var _ adapter.OutboundWithMultiplex = (*vlessOutbound)(nil)

type vlessOutbound struct {
	outbound.Adapter
	logger          logger.ContextLogger
	dialer          N.Dialer
	client          *tpVLESS.Client
	serverAddr      singM.Socksaddr
	multiplexDialer *mux.Client
	tlsConfig       tls.Config
	tlsDialer       tls.Dialer
	transport       adapter.V2RayClientTransport
	packetAddr      bool
	xudp            bool
}

func newVLESSOutbound(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, options option.VLESSOutboundOptions) (adapter.Outbound, error) {
	outboundDialer, err := dialer.New(ctx, options.DialerOptions, options.ServerIsDomain())
	if err != nil {
		return nil, err
	}
	out := &vlessOutbound{
		Adapter:    outbound.NewAdapterWithDialerOptions(C.TypeVLESS, tag, options.Network.Build(), options.DialerOptions),
		logger:     logger,
		dialer:     outboundDialer,
		serverAddr: options.ServerOptions.Build(),
	}
	if options.TLS != nil {
		out.tlsConfig, err = tls.NewClientWithOptions(tls.ClientOptions{
			Context:       ctx,
			Logger:        logger,
			ServerAddress: options.Server,
			Options:       common.PtrValueOrDefault(options.TLS),
			KTLSCompatible: common.PtrValueOrDefault(options.Transport).Type == "" &&
				!common.PtrValueOrDefault(options.Multiplex).Enabled &&
				options.Flow == "",
		})
		if err != nil {
			return nil, err
		}
		out.tlsDialer = tls.NewDialer(outboundDialer, out.tlsConfig)
	}
	if options.Transport != nil {
		out.transport, err = v2ray.NewClientTransport(ctx, out.dialer, out.serverAddr, common.PtrValueOrDefault(options.Transport), out.tlsConfig)
		if err != nil {
			return nil, E.Cause(err, "create client transport: ", options.Transport.Type)
		}
	}
	if options.PacketEncoding == nil {
		out.xudp = true
	} else {
		switch *options.PacketEncoding {
		case "":
		case "packetaddr":
			out.packetAddr = true
		case "xudp":
			out.xudp = true
		default:
			return nil, E.New("unknown packet encoding: ", *options.PacketEncoding)
		}
	}
	out.client, err = tpVLESS.NewClient(options.UUID, options.Flow, logger)
	if err != nil {
		return nil, err
	}
	out.multiplexDialer, err = mux.NewClientWithOptions((*vlessOutboundDialer)(out), logger, common.PtrValueOrDefault(options.Multiplex))
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (h *vlessOutbound) DialContext(ctx context.Context, network string, destination singM.Socksaddr) (net.Conn, error) {
	if h.multiplexDialer == nil {
		switch N.NetworkName(network) {
		case N.NetworkTCP:
			h.logger.InfoContext(ctx, "outbound connection to ", destination)
		case N.NetworkUDP:
			h.logger.InfoContext(ctx, "outbound packet connection to ", destination)
		}
		return (*vlessOutboundDialer)(h).DialContext(ctx, network, destination)
	}
	switch N.NetworkName(network) {
	case N.NetworkTCP:
		h.logger.InfoContext(ctx, "outbound multiplex connection to ", destination)
	case N.NetworkUDP:
		h.logger.InfoContext(ctx, "outbound multiplex packet connection to ", destination)
	}
	return h.multiplexDialer.DialContext(ctx, network, destination)
}

func (h *vlessOutbound) ListenPacket(ctx context.Context, destination singM.Socksaddr) (net.PacketConn, error) {
	if h.multiplexDialer == nil {
		h.logger.InfoContext(ctx, "outbound packet connection to ", destination)
		return (*vlessOutboundDialer)(h).ListenPacket(ctx, destination)
	}
	h.logger.InfoContext(ctx, "outbound multiplex packet connection to ", destination)
	return h.multiplexDialer.ListenPacket(ctx, destination)
}

func (h *vlessOutbound) MultiplexEnabled() bool {
	return h.multiplexDialer != nil
}

func (h *vlessOutbound) InterfaceUpdated(context.Context) {
	if h.transport != nil {
		h.transport.Close()
	}
	if h.multiplexDialer != nil {
		h.multiplexDialer.Reset()
	}
}

func (h *vlessOutbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage == adapter.StartStateInitialize {
		if h.transport != nil {
			scope.Add(h.transport.Close)
		}
		if h.multiplexDialer != nil {
			scope.Add(h.multiplexDialer.Close)
		}
	}
	return nil
}

type vlessOutboundDialer vlessOutbound

func (h *vlessOutboundDialer) dialRaw(ctx context.Context) (net.Conn, error) {
	if h.transport != nil {
		return h.transport.DialContext(ctx)
	}
	if h.tlsDialer != nil {
		return h.tlsDialer.DialTLSContext(ctx, h.serverAddr)
	}
	return h.dialer.DialContext(ctx, N.NetworkTCP, h.serverAddr)
}

func (h *vlessOutboundDialer) DialContext(ctx context.Context, network string, destination singM.Socksaddr) (net.Conn, error) {
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = h.Tag()
	metadata.Destination = destination
	conn, err := h.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	switch N.NetworkName(network) {
	case N.NetworkTCP:
		h.logger.InfoContext(ctx, "outbound connection to ", destination)
		return h.client.DialEarlyConn(conn, destination)
	case N.NetworkUDP:
		h.logger.InfoContext(ctx, "outbound packet connection to ", destination)
		if h.xudp {
			return h.client.DialEarlyXUDPPacketConn(conn, destination)
		}
		if h.packetAddr {
			if destination.IsDomain() {
				return nil, E.New("packetaddr: domain destination is not supported")
			}
			packetConn, err := h.client.DialEarlyPacketConn(conn, singM.Socksaddr{Fqdn: packetaddr.SeqPacketMagicAddress})
			if err != nil {
				return nil, err
			}
			return bufio.NewBindPacketConn(packetaddr.NewConn(packetConn, destination), destination), nil
		}
		return h.client.DialEarlyPacketConn(conn, destination)
	default:
		return nil, E.Extend(N.ErrUnknownNetwork, network)
	}
}

func (h *vlessOutboundDialer) ListenPacket(ctx context.Context, destination singM.Socksaddr) (net.PacketConn, error) {
	h.logger.InfoContext(ctx, "outbound packet connection to ", destination)
	ctx, metadata := adapter.ExtendContext(ctx)
	metadata.Outbound = h.Tag()
	metadata.Destination = destination
	conn, err := h.dialRaw(ctx)
	if err != nil {
		common.Close(conn)
		return nil, err
	}
	if h.xudp {
		return h.client.DialEarlyXUDPPacketConn(conn, destination)
	}
	if h.packetAddr {
		if destination.IsDomain() {
			return nil, E.New("packetaddr: domain destination is not supported")
		}
		pktConn, err := h.client.DialEarlyPacketConn(conn, singM.Socksaddr{Fqdn: packetaddr.SeqPacketMagicAddress})
		if err != nil {
			return nil, err
		}
		return packetaddr.NewConn(pktConn, destination), nil
	}
	return h.client.DialEarlyPacketConn(conn, destination)
}

// ─── Shadowsocks Inbound (SS2022 single/relay via third_party) ──────────────

func newShadowsocksInbound(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.ShadowsocksInboundOptions) (adapter.Inbound, error) {
	if (len(options.Users) > 0 || options.MultiUser) && len(options.Destinations) > 0 {
		return nil, E.New("users and destinations options must not be combined")
	}
	if options.Managed && (len(options.Users) > 0 || len(options.Destinations) > 0) {
		return nil, E.New("users and destinations options are not supported in managed servers")
	}
	// 多用户及非 SS2022 入站直接委派原生实现（MultiInbound 已内置 third_party SS2022）。
	if len(options.Users) > 0 || options.MultiUser || options.Managed || !common.Contains(tpShadowaead2022.List, options.Method) {
		return shadowsocks.NewInbound(ctx, router, logger, tag, options)
	}
	if len(options.Destinations) > 0 {
		return newSS2022RelayInbound(ctx, router, logger, tag, options)
	}
	return newSS2022SingleInbound(ctx, router, logger, tag, options)
}

var (
	_ adapter.TCPInjectableInbound = (*ss2022SingleInbound)(nil)
	_ adapter.TCPInjectableInbound = (*ss2022RelayInbound)(nil)
)

type ss2022SingleInbound struct {
	inbound.Adapter
	ctx      context.Context
	router   adapter.ConnectionRouterEx
	logger   logger.ContextLogger
	listener *listener.Listener
	service  singShadowsocks.Service
}

func newSS2022SingleInbound(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.ShadowsocksInboundOptions) (adapter.Inbound, error) {
	inb := &ss2022SingleInbound{
		Adapter: inbound.NewAdapter(C.TypeShadowsocks, tag),
		ctx:     ctx,
		router:  uot.NewRouter(router, logger),
		logger:  logger,
	}
	var err error
	inb.router, err = mux.NewRouterWithOptions(inb.router, logger, common.PtrValueOrDefault(options.Multiplex))
	if err != nil {
		return nil, err
	}
	udpTimeout := C.UDPTimeout
	if options.UDPTimeout != 0 {
		udpTimeout = time.Duration(options.UDPTimeout)
	}
	//nolint:staticcheck
	inb.service, err = tpShadowaead2022.NewServiceWithPassword(
		options.Method,
		options.Password,
		int64(udpTimeout.Seconds()),
		adapter.NewLegacyUpstreamHandler(adapter.InboundContext{}, inb.newConnection, inb.newPacketConnection, inb),
		ntp.TimeFuncFromContext(ctx),
	)
	if err != nil {
		return nil, err
	}
	inb.listener = listener.New(listener.Options{
		Context:                  ctx,
		Logger:                   logger,
		Network:                  options.Network.Build(),
		Listen:                   options.ListenOptions,
		ConnectionHandler:        inb,
		PacketHandler:            inb,
		ThreadUnsafePacketWriter: true,
	})
	return inb, nil
}

func (h *ss2022SingleInbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	if err := h.listener.Start(); err != nil {
		return err
	}
	scope.Add(h.listener.Close)
	return nil
}

//nolint:staticcheck
func (h *ss2022SingleInbound) NewConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	err := h.service.NewConnection(ctx, conn, adapter.UpstreamMetadata(metadata))
	N.CloseOnHandshakeFailure(conn, onClose, err)
	if err != nil {
		if E.IsClosedOrCanceled(err) {
			h.logger.DebugContext(ctx, "connection closed: ", err)
		} else {
			h.logger.ErrorContext(ctx, E.Cause(err, "process connection from ", metadata.Source))
		}
	}
}

//nolint:staticcheck
func (h *ss2022SingleInbound) NewPacket(buffer *buf.Buffer, source singM.Socksaddr) {
	if err := h.service.NewPacket(h.ctx, &ss2022StubPacketConn{h.listener.PacketWriter()}, buffer, singM.Metadata{Source: source}); err != nil {
		h.logger.Error(E.Cause(err, "process packet from ", source))
	}
}

func (h *ss2022SingleInbound) newConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext) error {
	h.logger.InfoContext(ctx, "inbound connection to ", metadata.Destination)
	metadata.Inbound = h.Tag()
	metadata.InboundType = h.Type()
	return h.router.RouteConnection(ctx, conn, metadata)
}

func (h *ss2022SingleInbound) newPacketConnection(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext) error {
	ctx = log.ContextWithNewID(ctx)
	h.logger.InfoContext(ctx, "inbound packet connection from ", metadata.Source)
	h.logger.InfoContext(ctx, "inbound packet connection to ", metadata.Destination)
	metadata.Inbound = h.Tag()
	metadata.InboundType = h.Type()
	return h.router.RoutePacketConnection(ctx, conn, metadata)
}

func (h *ss2022SingleInbound) NewError(ctx context.Context, err error) {
	common.Close(err)
	if E.IsClosedOrCanceled(err) {
		h.logger.DebugContext(ctx, "connection closed: ", err)
		return
	}
	h.logger.ErrorContext(ctx, err)
}

type ss2022RelayInbound struct {
	inbound.Adapter
	ctx          context.Context
	router       adapter.ConnectionRouterEx
	logger       logger.ContextLogger
	listener     *listener.Listener
	service      *tpShadowaead2022.RelayService[int]
	destinations []option.ShadowsocksDestination
}

func newSS2022RelayInbound(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.ShadowsocksInboundOptions) (adapter.Inbound, error) {
	inb := &ss2022RelayInbound{
		Adapter:      inbound.NewAdapter(C.TypeShadowsocks, tag),
		ctx:          ctx,
		router:       uot.NewRouter(router, logger),
		logger:       logger,
		destinations: options.Destinations,
	}
	var err error
	inb.router, err = mux.NewRouterWithOptions(inb.router, logger, common.PtrValueOrDefault(options.Multiplex))
	if err != nil {
		return nil, err
	}
	udpTimeout := C.UDPTimeout
	if options.UDPTimeout != 0 {
		udpTimeout = time.Duration(options.UDPTimeout)
	}
	//nolint:staticcheck
	svc, err := tpShadowaead2022.NewRelayServiceWithPassword[int](
		options.Method,
		options.Password,
		int64(udpTimeout.Seconds()),
		adapter.NewLegacyUpstreamHandler(adapter.InboundContext{}, inb.newConnection, inb.newPacketConnection, inb),
	)
	if err != nil {
		return nil, err
	}
	if err := svc.UpdateUsersWithPasswords(
		common.MapIndexed(options.Destinations, func(index int, _ option.ShadowsocksDestination) int { return index }),
		common.Map(options.Destinations, func(user option.ShadowsocksDestination) string { return user.Password }),
		common.Map(options.Destinations, option.ShadowsocksDestination.Build),
	); err != nil {
		return nil, err
	}
	inb.service = svc
	inb.listener = listener.New(listener.Options{
		Context:                  ctx,
		Logger:                   logger,
		Network:                  options.Network.Build(),
		Listen:                   options.ListenOptions,
		ConnectionHandler:        inb,
		PacketHandler:            inb,
		ThreadUnsafePacketWriter: true,
	})
	return inb, nil
}

func (h *ss2022RelayInbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	if err := h.listener.Start(); err != nil {
		return err
	}
	scope.Add(h.listener.Close)
	return nil
}

//nolint:staticcheck
func (h *ss2022RelayInbound) NewConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	err := h.service.NewConnection(ctx, conn, adapter.UpstreamMetadata(metadata))
	N.CloseOnHandshakeFailure(conn, onClose, err)
	if err != nil {
		if E.IsClosedOrCanceled(err) {
			h.logger.DebugContext(ctx, "connection closed: ", err)
		} else {
			h.logger.ErrorContext(ctx, E.Cause(err, "process connection from ", metadata.Source))
		}
	}
}

//nolint:staticcheck
func (h *ss2022RelayInbound) NewPacket(buffer *buf.Buffer, source singM.Socksaddr) {
	if err := h.service.NewPacket(h.ctx, &ss2022StubPacketConn{h.listener.PacketWriter()}, buffer, singM.Metadata{Source: source}); err != nil {
		h.logger.Error(E.Cause(err, "process packet from ", source))
	}
}

func (h *ss2022RelayInbound) newConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext) error {
	destinationIndex, loaded := auth.UserFromContext[int](ctx)
	if !loaded {
		return os.ErrInvalid
	}
	destination := h.destinations[destinationIndex].Name
	if destination == "" {
		destination = F.ToString(destinationIndex)
	} else {
		metadata.User = destination
	}
	h.logger.InfoContext(ctx, "[", destination, "] inbound connection to ", metadata.Destination)
	metadata.Inbound = h.Tag()
	metadata.InboundType = h.Type()
	//nolint:staticcheck
	metadata.InboundDetour = h.listener.ListenOptions().Detour
	return h.router.RouteConnection(ctx, conn, metadata)
}

func (h *ss2022RelayInbound) newPacketConnection(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext) error {
	destinationIndex, loaded := auth.UserFromContext[int](ctx)
	if !loaded {
		return os.ErrInvalid
	}
	destination := h.destinations[destinationIndex].Name
	if destination == "" {
		destination = F.ToString(destinationIndex)
	} else {
		metadata.User = destination
	}
	ctx = log.ContextWithNewID(ctx)
	h.logger.InfoContext(ctx, "[", destination, "] inbound packet connection from ", metadata.Source)
	h.logger.InfoContext(ctx, "[", destination, "] inbound packet connection to ", metadata.Destination)
	metadata.Inbound = h.Tag()
	metadata.InboundType = h.Type()
	//nolint:staticcheck
	metadata.InboundDetour = h.listener.ListenOptions().Detour
	return h.router.RoutePacketConnection(ctx, conn, metadata)
}

func (h *ss2022RelayInbound) NewError(ctx context.Context, err error) {
	common.Close(err)
	if E.IsClosedOrCanceled(err) {
		h.logger.DebugContext(ctx, "connection closed: ", err)
		return
	}
	h.logger.ErrorContext(ctx, err)
}

type ss2022StubPacketConn struct {
	N.PacketWriter
}

func (c *ss2022StubPacketConn) ReadPacket(*buf.Buffer) (singM.Socksaddr, error) { panic("stub!") }
func (c *ss2022StubPacketConn) Close() error                                    { return nil }
func (c *ss2022StubPacketConn) LocalAddr() net.Addr                             { panic("stub!") }
func (c *ss2022StubPacketConn) SetDeadline(time.Time) error                     { panic("stub!") }
func (c *ss2022StubPacketConn) SetReadDeadline(time.Time) error                 { panic("stub!") }
func (c *ss2022StubPacketConn) SetWriteDeadline(time.Time) error                { panic("stub!") }
