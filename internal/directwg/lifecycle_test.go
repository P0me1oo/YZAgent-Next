package directwg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/kernel"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

type preparingKernel struct {
	kernel.ProxyKernel
	started chan context.Context
}

func (k *preparingKernel) Start(ctx context.Context, _ *model.NodeSpec, _ []model.UserSpec, _ kernel.TLSCert) error {
	k.started <- ctx
	<-ctx.Done()
	return ctx.Err()
}

func (k *preparingKernel) Reload(ctx context.Context, n *model.NodeSpec, u []model.UserSpec, c kernel.TLSCert) error {
	return k.Start(ctx, n, u, c)
}

func (*preparingKernel) ReadUserUsage(context.Context, []int) kernel.UsageSample {
	return kernel.UsageSample{}
}

func TestWrappedLifecycleCancelsPreparation(t *testing.T) {
	for _, operation := range []string{"start", "reload"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			base := &preparingKernel{started: make(chan context.Context, 1)}
			core := Wrap(base)
			apply := core.Start
			if operation == "reload" {
				apply = core.Reload
			}
			done := make(chan error, 1)
			go func() { done <- apply(ctx, &model.NodeSpec{Protocol: "vless"}, nil, kernel.TLSCert{}) }()
			select {
			case received := <-base.started:
				if received != ctx {
					t.Fatal("准备阶段丢失调用方上下文")
				}
			case <-time.After(time.Second):
				t.Fatal("未进入准备阶段")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("取消未传到底层: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("准备阶段未及时停止")
			}
		})
	}
}
