package accesslog

import "context"

type userContextKey struct{}

// 普通 WireGuard 的用户身份来自 Node 准入层，不写入核心认证字段。
func ContextWithUser(ctx context.Context, user int) context.Context {
	return context.WithValue(ctx, userContextKey{}, user)
}

func ContextUser(ctx context.Context) int {
	user, _ := ctx.Value(userContextKey{}).(int)
	return user
}
