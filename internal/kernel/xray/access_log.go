package xray

import (
	"context"
	"reflect"
	"strings"
	"sync"

	"github.com/P0me1oo/YZ-Agent/internal/accesslog"
	"github.com/P0me1oo/YZ-Agent/internal/model"
	proxymanOutbound "github.com/xtls/xray-core/app/proxyman/outbound"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	xrayCore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/transport"
)

type blockLogContextKey struct{}
type accessLogRequestKey struct{}

type accessLogRequest struct {
	user int
	dest net.Destination
	once sync.Once
}

// 嵌入原处理器，保留拨号、WG 和出站查询等接口。
type accessLogOutbound struct {
	*proxymanOutbound.Handler
	blockLog *accesslog.Recorder
}

func init() {
	configType := reflect.TypeOf((*xrayCore.OutboundHandlerConfig)(nil))
	original := typeCreatorRegistry[configType]
	typeCreatorRegistry[configType] = func(ctx context.Context, config interface{}) (interface{}, error) {
		raw, err := original(ctx, config)
		blockLog, _ := ctx.Value(blockLogContextKey{}).(*accesslog.Recorder)
		handler, ok := raw.(*proxymanOutbound.Handler)
		if err != nil || blockLog == nil || !ok {
			return raw, err
		}
		return &accessLogOutbound{Handler: handler, blockLog: blockLog}, nil
	}
}

func (h *accessLogOutbound) Dispatch(ctx context.Context, link *transport.Link) {
	if request, _ := ctx.Value(accessLogRequestKey{}).(*accessLogRequest); request != nil {
		request.once.Do(func() {
			dest := request.dest
			if rule := model.PanelBlockID(h.Tag()); rule > 0 {
				domain, address := "", ""
				if dest.Address.Family().IsDomain() {
					domain = dest.Address.Domain()
				} else {
					address = dest.Address.IP().String()
				}
				h.blockLog.AddBlock(request.user, rule, domain, address, uint16(dest.Port), strings.ToLower(dest.Network.String()))
			}
		})
	}
	h.Handler.Dispatch(ctx, link)
}

// 后续报文检查调用实际命中的拦截出站，不重复登记连接或写入首次访问日志。
// 可选接口只使用原有核心类型，正式固定依赖和开发联调都能构建。
func (h *accessLogOutbound) BlockedDHTPacket(ctx context.Context, target net.Destination) {
	request, _ := ctx.Value(accessLogRequestKey{}).(*accessLogRequest)
	rule := model.PanelBlockID(h.Tag())
	if request == nil || rule <= 0 {
		return
	}
	domain, address := "", ""
	if target.Address.Family().IsDomain() {
		domain = target.Address.Domain()
	} else {
		address = target.Address.IP().String()
	}
	h.blockLog.AddBlock(request.user, rule, domain, address, uint16(target.Port), "udp")
}

func (x *Xray) SetBlockLog(recorder *accesslog.Recorder) { x.blockLog = recorder }

func (d *LimitDispatcher) accessContext(ctx context.Context, user int, dest net.Destination) context.Context {
	inbound := session.InboundFromContext(ctx)
	if d.blockLog == nil || inbound == nil || dest.Address == nil {
		return ctx
	}
	if user <= 0 && inbound.User != nil {
		d.mu.RLock()
		user = d.emailToUID[inbound.User.Email]
		d.mu.RUnlock()
	}
	if user <= 0 {
		user = accesslog.ContextUser(ctx)
	}
	ctx = context.WithValue(ctx, accessLogRequestKey{}, &accessLogRequest{
		user: user, dest: dest,
	})
	return ctx
}
