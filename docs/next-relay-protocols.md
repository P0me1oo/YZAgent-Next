# Next 代理内核转发协议

面板的完整矩阵、配置边界和计费规则见 [Next 中转线路](../../YZboard-Next/docs/relay.md)。本功能只适配 Next；面板和 Agent 使用同一版本的内部代理参数，不解析被替代的 VLESS 专用字段。

前置入站与落地协议独立。Xray 支持 VLESS、VMess、Trojan、SS2022、HY2、SOCKS5、HTTP；sing-box 另支持 TUIC、AnyTLS、Mieru 和 Naive 入口。Naive 出站没有编入当前 Agent；WireGuard 继续用于内部隧道。

前置连接启用 TLS 的 VLESS、VMess 或 Trojan 落地时，使用面板为该落地指定的指纹。面板下发的 ECH 公开配置采用 PEM 格式，Xray 前置取其中的 Base64 内容，sing-box 前置直接使用 PEM。

前置只安装用户获准线路的身份。Xray 对 VMess、Trojan、SS2022、SOCKS5、HTTP 的已认证身份还原用户和线路，再统一执行设备准入、连接限制、路由和逐线路统计；用户变化重建认证配置并撤销旧实例权限。VLESS、HY2 沿用核心的线路解析。sing-box 使用各协议实际的认证名称匹配线路，用户变更同时更新认证、路由和现有连接权限。

落地只安装面板生成的内部凭据。内部连接不作为普通用户申请设备名额、不上报第二份用户扣费。倍率、去重和迟到批次仍由 Next 现有分项流量协议处理。

原生 SOCKS5 UDP 使用动态端口，需返回地址和端口可达；NAT 与外部防火墙条件不能仅由协议选择保证。HTTP、SOCKS TLS、SS 插件内部链路按 TCP 使用。

## 联调构建

```sh
GO_BINARY=/path/to/go ../YZboard-Next/tools/build-protocol-test-agent.sh /tmp/task/yz-agent
```

脚本引用同级 YZAgent-Next、YZ-sing-box，使用临时模块文件，并包含 HTTPUpgrade、Trojan 分片及本次 HTTP/2 并发修复。正式 go.mod 锁定已发布的 YZ-sing-box v1.16.1，不指向本地目录。
