package xray

import (
	"context"
	"net"
	"slices"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/stat"
)

type recordingDirectDialer struct {
	internet.Dialer
	targets []xnet.Destination
}

func (d *recordingDirectDialer) Dial(_ context.Context, target xnet.Destination) (stat.Connection, error) {
	d.targets = append(d.targets, target)
	return nil, nil
}

func TestProtectedDirectChecksAddressBeforeDialing(t *testing.T) {
	underlying := &recordingDirectDialer{}
	guard := &protectedDirectDialer{Dialer: underlying}
	for _, address := range []string{"0.0.0.0", "127.0.0.1", "::", "::1", "::ffff:10.0.0.1", "fe80::1"} {
		target := xnet.TCPDestination(xnet.IPAddress(net.ParseIP(address)), 443)
		if _, err := guard.Dial(context.Background(), target); err == nil {
			t.Fatalf("本机或内网地址 %s 应被拒绝", address)
		}
	}
	if len(underlying.targets) != 0 {
		t.Fatal("被拒绝的地址不应传给底层拨号器")
	}
	public := xnet.TCPDestination(xnet.IPAddress(net.ParseIP("1.1.1.1")), 443)
	if _, err := guard.Dial(context.Background(), public); err != nil || len(underlying.targets) != 1 || underlying.targets[0] != public {
		t.Fatalf("公网地址应原样传给底层拨号器，错误为 %v", err)
	}
}

func TestBuildRoutingAndDirectFinalRulesSharePrivateDestinationCIDRs(t *testing.T) {
	want := kernel.PrivateDestinationCIDRs()
	if !slices.Contains(want, "0.0.0.0/8") || !slices.Contains(want, "::/127") {
		t.Fatalf("统一拦截网段缺少未指定或回环范围: %v", want)
	}
	if slices.Contains(want, "::1/128") {
		t.Fatalf("::1/128 已由 ::/127 覆盖，不应重复出现: %v", want)
	}

	rules := buildRouting(nil, nil, nil, nil, nil)["rules"].([]M)
	if len(rules) == 0 {
		t.Fatal("buildRouting 未生成默认私网拦截规则")
	}
	gotRouteIPs, _ := rules[0]["ip"].([]string)
	if !slices.Equal(gotRouteIPs, want) {
		t.Fatalf("buildRouting 私网拦截网段漂移: got %v, want %v", gotRouteIPs, want)
	}

	outbounds := []M{{"protocol": "freedom", "tag": "direct"}}
	protectDirectOutbounds(outbounds, nil, true)
	settings, _ := outbounds[0]["settings"].(M)
	finalRules, _ := settings["finalRules"].([]M)
	if len(finalRules) != 1 {
		t.Fatalf("finalRules 数量异常: %v", finalRules)
	}
	gotFinalIPs, _ := finalRules[0]["ip"].([]string)
	if !slices.Equal(gotFinalIPs, want) {
		t.Fatalf("protectDirectOutbounds 私网拦截网段漂移: got %v, want %v", gotFinalIPs, want)
	}
}
