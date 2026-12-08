# YZAgent-Next v7.2.0

配套 `YZboard Next v0.77.0`，升级内置双内核基线，新增 sing-box 连接多路复用与 TCP Brutal、协议扩展参数下发，并修复纯 IPv4 WireGuard 中转与健康检查/日志边界问题。

- **连接多路复用、TCP Brutal 与 SS2022 复用竞态修复**：按面板配置为 sing-box 的 VLESS、VMess、Trojan、Shadowsocks 入站及代理中转前置出站启用连接复用、填充与 TCP Brutal（独立模式支持在 `standalone.node.multiplex.brutal` 配置服务端上下行带宽，机器模式由面板自动换算）；修复 Shadowsocks 2022 复用出站在服务端拒绝握手时并发读写与关闭连接的竞态。
- **内置双内核升级**：内置 Xray 升级至官方 `v26.11.9` 基线（`YZ-Xray-core v26.13.0`），sing-box 升级至官方 `v1.14.8` 基线（固定 `YZ-sing-box` 提交），同步适配新版直连解析与入站/出站生命周期接口。
- **面板协议扩展参数**：支持接收面板插件下发的协议扩展标量参数（`protocol_options`）并写入 sing-box 或 Xray 入站协议设置（如 Hysteria 2 忽略客户端声明带宽），用户认证与受保护核心参数继续由 Agent 严格管理。
- **纯 IPv4 WireGuard 中转修复**：修复 Linux 整机或隧道网卡禁用 IPv6 时系统 WireGuard 中转重载失败并停止入口的问题，禁用 IPv6 时自动仅配置 IPv4 地址与对端路由，双栈环境保持双栈行为。
- **健康检查、防火墙告警与日志优化**：修复 Linux 上 IPv6 通配 UDP 监听的双栈校验误判；手动立即健康检查保留运行会话标识并按目标落地后缀优先探测指定落地；落地防火墙待定告警按内容去重并消除重复措辞；过滤 sing-box 路由拦截出站（`outbound/block`）预期的 `operation not permitted` 报错日志。

## 更新说明

- 从 `v7.0.0` 可直接平滑升级；如需启用 sing-box 连接多路复用与 TCP Brutal，请同步升级面板至 `YZboard Next v0.76.0`，且启用 TCP Brutal 的节点服务器须为 Linux 并已加载 `tcp-brutal` 内核模块。
- 若从 `<= v6.x` 跨版本升级，仍须与面板在同一维护窗口同步更新。

提供 Linux amd64、arm64 程序、安装脚本、构建来源核验清单、SHA-256 校验清单及 Ed25519 签名文件。
