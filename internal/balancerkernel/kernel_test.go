package balancerkernel

import (
	"context"
	"net"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

func TestGatewayImplementsOnlyRuntime(t *testing.T) {
	var rt any = New()
	if _, ok := rt.(kernel.Runtime); !ok {
		t.Fatal("Gateway 必须实现 kernel.Runtime")
	}
	if _, ok := rt.(kernel.ProxyKernel); ok {
		t.Fatal("Gateway 不应携带 ProxyKernel 用户与计费桩方法")
	}
}

func TestGatewayLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	gw := New()
	t.Cleanup(gw.StopNow)
	node := &model.NodeSpec{
		Protocol:   "balancer",
		ListenIP:   "127.0.0.1",
		ServerPort: port,
		Balancer:   &balancer.Config{Network: "tcp"},
	}
	if err := gw.Start(context.Background(), node, nil, kernel.TLSCert{}); err != nil {
		t.Fatal(err)
	}
	if !gw.IsRunning() {
		t.Fatal("Start 后应处于运行态")
	}
	next := node.Clone()
	next.Balancer.Targets = []balancer.Target{{ID: 1, Address: "127.0.0.1:1", Priority: 1}}
	if err := gw.Reload(context.Background(), next, nil, kernel.TLSCert{}); err != nil {
		t.Fatal(err)
	}
	gw.StopNow()
	if gw.IsRunning() {
		t.Fatal("StopNow 后不应继续运行")
	}
}
