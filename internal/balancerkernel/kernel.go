package balancerkernel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/balancer"
	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

// Gateway 是独立的四层入口，仅实现 kernel.Runtime，不解析或重复扣除用户流量。
type Gateway struct {
	mu      sync.Mutex
	runtime *balancer.Runtime
	config  *model.NodeSpec
}

func New() *Gateway                  { return &Gateway{} }
func (*Gateway) Name() string        { return "balancer" }
func (*Gateway) Protocols() []string { return []string{"balancer"} }

func (g *Gateway) Start(ctx context.Context, node *model.NodeSpec, _ []model.UserSpec, _ kernel.TLSCert) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if node == nil || node.Balancer == nil || node.Protocol != "balancer" {
		return errors.New("调度入口配置缺失")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.runtime != nil {
		g.runtime.Close()
		g.runtime = nil
	}
	runtime, err := balancer.Start(net.JoinHostPort(node.ListenIP, fmt.Sprint(node.ServerPort)), *node.Balancer)
	if err != nil {
		return err
	}
	g.runtime = runtime
	g.config = clone(node)
	return nil
}

func clone(node *model.NodeSpec) *model.NodeSpec {
	result := *node
	result.Balancer = balancer.CloneConfig(node.Balancer)
	return &result
}

func (g *Gateway) Reload(ctx context.Context, node *model.NodeSpec, users []model.UserSpec, tls kernel.TLSCert) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	if g.runtime != nil && node != nil && node.Balancer != nil {
		previous, next := clone(g.config), clone(node)
		previous.Balancer.Targets, next.Balancer.Targets = nil, nil
		if reflect.DeepEqual(previous, next) {
			err := g.runtime.UpdateTargets(node.Balancer.Targets)
			if err == nil {
				g.config = clone(node)
			}
			g.mu.Unlock()
			return err
		}
	}
	g.mu.Unlock()
	return g.Start(ctx, node, users, tls)
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.runtime != nil {
		g.runtime.Close()
		g.runtime = nil
	}
}

func (g *Gateway) StopNow() { g.Stop() }

func (g *Gateway) IsRunning() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.runtime != nil && g.runtime.Running()
}

var _ kernel.Runtime = (*Gateway)(nil)
