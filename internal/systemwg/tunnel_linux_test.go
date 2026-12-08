//go:build linux

package systemwg

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/listener"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	Mtd "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/protocol/socks"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func testPair(t *testing.T) (*model.RelayWireGuardConfig, *model.RelayWireGuardConfig) {
	t.Helper()
	a, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.StdEncoding.EncodeToString
	return &model.RelayWireGuardConfig{
		PrivateKey: enc(a.Bytes()), PeerPublicKey: enc(b.PublicKey().Bytes()), MTU: 1380,
		Address: []string{"10.253.0.1/32", "fd7a:797a::1/128"}, AllowedIPs: []string{"0.0.0.0/0", "::/0"},
	}, &model.RelayWireGuardConfig{
		PrivateKey: enc(b.Bytes()), PeerPublicKey: enc(a.PublicKey().Bytes()), MTU: 1380,
		Address: []string{"10.253.0.2/32", "fd7a:797a::2/128"}, AllowedIPs: []string{"10.253.0.1/32", "fd7a:797a::1/128"},
	}
}

// 真正创建两个网络空间和 WG 设备，检查 TCP 使用 BBR、UDP 往返及重复回收。
// 必须在具备网络空间权限和 TUN 的 Linux 测试环境运行，不跳过环境失败。
func TestSystemTCPAndUDP(t *testing.T) {
	for _, mtu := range []int{1280, 1420, 1500} {
		t.Run(strconv.Itoa(mtu), func(t *testing.T) { testSystemTCPAndUDP(t, mtu) })
	}
}

func testSystemTCPAndUDP(t *testing.T, mtu int) {
	entry, landing := testPair(t)
	entry.MTU, landing.MTU = mtu, mtu
	u, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := u.LocalAddr().(*net.UDPAddr).Port
	_ = u.Close()
	r := &Runtime{}
	defer r.Close()
	b, err := newTunnel(landing, "", port)
	if err != nil {
		t.Fatal(err)
	}
	r.tunnels = append(r.tunnels, b)
	a, err := newTunnel(entry, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 0)
	if err != nil {
		t.Fatal(err)
	}
	r.tunnels = append(r.tunnels, a)
	startTestSocks(t, M{"type": "socks", "listen": "10.253.0.2", "listen_port": 1080, "netns": b.path()})
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatalf("重复启动失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dialer := &namespaceDialer{path: a.path()}
	c, err := dialer.DialContext(ctx, "tcp", Mtd.ParseSocksaddr("10.253.0.2:1080"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var algorithm string
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		algorithm, sockErr = unix.GetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION)
	}); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if sockErr != nil || algorithm != "bbr" {
		t.Fatalf("系统 TCP 未使用 BBR: %q %v", algorithm, sockErr)
	}
	client := socks.NewClient(dialer, Mtd.ParseSocksaddr("10.253.0.2:1080"), socks.Version5, "", "")
	tcpEcho, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpEcho.Close()
	go func() {
		c, err := tcpEcho.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()
	c, err = client.DialContext(ctx, "tcp", Mtd.ParseSocksaddr(tcpEcho.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	payload := bytes.Repeat([]byte("system-tcp"), 4096)
	if _, err := c.Write(payload); err != nil {
		t.Fatal(err)
	}
	received := make([]byte, len(payload))
	if _, err := io.ReadFull(c, received); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if !bytes.Equal(payload, received) {
		t.Fatal("TCP 内容不同")
	}
	udpEcho, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpEcho.Close()
	go func() {
		var buf [65535]byte
		n, addr, err := udpEcho.ReadFrom(buf[:])
		if err == nil {
			_, _ = udpEcho.WriteTo(buf[:n], addr)
		}
	}()
	c, err = client.DialContext(ctx, "udp", Mtd.ParseSocksaddr(udpEcho.LocalAddr().String()))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	udpPayload := bytes.Repeat([]byte("udp-check"), 500)
	if _, err := c.Write(udpPayload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65535)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf[:n], udpPayload) {
		t.Fatal("UDP 内容不同")
	}
	r.Close()
	r.Close()
}

type namespaceDialer struct{ path string }

func (d *namespaceDialer) DialContext(ctx context.Context, network string, destination Mtd.Socksaddr) (net.Conn, error) {
	return listener.ListenNetworkNamespace[net.Conn](ctx, d.path, func() (net.Conn, error) { return N.SystemDialer.DialContext(ctx, network, destination) })
}
func (d *namespaceDialer) ListenPacket(ctx context.Context, destination Mtd.Socksaddr) (net.PacketConn, error) {
	return listener.ListenNetworkNamespace[net.PacketConn](ctx, d.path, func() (net.PacketConn, error) { return N.SystemDialer.ListenPacket(ctx, destination) })
}

// 即使宿主支持双栈，单独禁用 TUN 的 IPv6 也必须能按前置池成员保留各自的 IPv4 路由。
func TestIPv4OnlyPoolInterface(t *testing.T) {
	_, cfg := testPair(t)
	cfg.Address, cfg.AllowedIPs = cfg.Address[:1], cfg.AllowedIPs[:1]
	tun, err := newTunnel(cfg, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tun.close()
	local4, _ := netlink.ParseAddr("10.253.0.3/32")
	local6, _ := netlink.ParseAddr("fd7a:797a::3/128")
	p1 := netip.MustParsePrefix("10.252.0.11/32")
	p2 := netip.MustParsePrefix("10.252.0.12/32")
	v6 := netip.MustParsePrefix("fd7a:797a:1::b/128")
	peers := []tunnelPeer{{routes: []netip.Prefix{v6, p1}}, {routes: []netip.Prefix{p2, netip.MustParsePrefix("fd7a:797a:1::c/128")}}}
	err = InNamespace(t.Context(), tun.path(), func() error {
		if err := os.WriteFile("/proc/sys/net/ipv6/conf/yz-wg0/disable_ipv6", []byte("1"), 0); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		h, err := netlink.NewHandle()
		if err != nil {
			return err
		}
		defer h.Close()
		link, err := h.LinkByName("yz-wg0")
		if err != nil {
			return err
		}
		if err := configureTunnelAddresses(h, link, []*netlink.Addr{local6}, peers); err == nil {
			return errors.New("接受了只有 IPv6 本地地址的隧道")
		}
		if err := configureTunnelAddresses(h, link, []*netlink.Addr{local4}, []tunnelPeer{{routes: []netip.Prefix{v6}}}); err == nil {
			return errors.New("接受了只有 IPv6 网段的对端")
		}
		if err := configureTunnelAddresses(h, link, []*netlink.Addr{local4, local6}, peers); err != nil {
			return err
		}
		if err := configureTunnelAddresses(h, link, []*netlink.Addr{local4}, peers); !errors.Is(err, unix.EEXIST) {
			return errors.New("重复配置 IPv4 地址没有返回地址已存在错误")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(peers[0].routes, []netip.Prefix{p1}) || !slices.Equal(peers[1].routes, []netip.Prefix{p2}) {
		t.Fatal("IPv4 网段没有按原对端保留")
	}
}

func TestInvalidKeyDoesNotAllocateNamespace(t *testing.T) {
	a, _ := testPair(t)
	a.PrivateKey = "invalid-test-key"
	if _, err := newTunnel(a, "", 0); err == nil {
		t.Fatal("错误密钥未拒绝")
	}
}

func TestEndpointDNSRefreshAndIPv4Normalization(t *testing.T) {
	endpoint, err := resolveEndpoint(t.Context(), "127.0.0.1", 51820)
	if err != nil || endpoint != "127.0.0.1:51820" {
		t.Fatalf("IPv4 endpoint changed family: %q %v", endpoint, err)
	}
	entry, _ := testPair(t)
	tunnel, err := newTunnel(entry, endpoint, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.close()
	tunnel.endpointHost = "relay.test"
	next := "[::1]:51821"
	tunnel.updateEndpoint(t.Context(), func(context.Context, string, int) (string, error) { return next, nil })
	state, err := tunnel.wg.IpcGet()
	if err != nil || !strings.Contains(state, "endpoint="+next) {
		t.Fatal("new endpoint not applied")
	}
	tunnel.updateEndpoint(t.Context(), func(context.Context, string, int) (string, error) { return "", errors.New("temporary DNS failure") })
	if tunnel.endpointAddress != next {
		t.Fatal("temporary DNS failure cleared endpoint")
	}
	if err := tunnel.start(); err != nil {
		t.Fatal(err)
	}
	done := tunnel.done
	tunnel.close()
	select {
	case <-done:
	default:
		t.Fatal("endpoint refresh task leaked")
	}
}

// 模拟 WG 端口被占用：启动失败必须回收网络空间，释放端口后同配置可恢复。
func TestStartFailureClosesNamespaceAndCanRecover(t *testing.T) {
	_, landing := testPair(t)
	occupied, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	port := occupied.LocalAddr().(*net.UDPAddr).Port
	failed, err := newTunnel(landing, "", port)
	if err != nil {
		t.Fatal(err)
	}
	r := &Runtime{tunnels: []*tunnel{failed}}
	defer r.Close()
	if err := r.Start(); err == nil {
		state, stateErr := failed.wg.IpcGet()
		bound := "unknown"
		for _, line := range strings.Split(state, "\n") {
			if strings.HasPrefix(line, "listen_port=") {
				bound = strings.TrimPrefix(line, "listen_port=")
			}
		}
		t.Fatalf("端口被占用时未拒绝启动: expected=%d bound=%s state_error=%v", port, bound, stateErr)
	}
	if failed.ns.IsOpen() {
		t.Fatal("启动失败后未关闭网络空间描述符")
	}
	r.Close()
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := newTunnel(landing, "", port)
	if err != nil {
		t.Fatal(err)
	}
	next := &Runtime{tunnels: []*tunnel{recovered}}
	defer next.Close()
	if err := next.Start(); err != nil {
		t.Fatalf("释放端口后未恢复: %v", err)
	}
}

// 隧道层测试使用独立 SOCKS 对端；生产 Runtime 不包含第二个核心。
func startTestSocks(t *testing.T, in M) {
	t.Helper()
	ctx := include.Context(context.Background())
	b, err := json.Marshal(M{"log": M{"disabled": true}, "inbounds": []M{in}, "outbounds": []M{{"type": "direct"}}})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := singJSON.UnmarshalExtendedContext[option.Options](ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
}
