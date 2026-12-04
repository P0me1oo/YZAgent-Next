# YZAgent-Next v5.1.0

配套 YZboard Next v0.64.0，固定内核依赖保持不变。

- 移除节点 `device_ip_exclude`（不计设备数的来源名单）配置解析与运行时豁免逻辑，清理 `sing-box`、`xray`、直出 WireGuard、设备准入协调及在线来源跟踪中的名单排除分支。
- 所有通过认证的用户连接统一按真实来源（或已校验的可信 `PROXY protocol` 头）参与跨节点设备限额与入站 IP 统计；可信前置转发继续由 `accept_proxy_protocol` 与 `trusted_proxy_ips` 控制。

## 更新要求

请与面板 `YZboard Next v0.64.0` 同步更新；面板升级启动时会自动清理节点存量 `device_ip_exclude` 配置并递增受影响节点的修订号。若从 `<= v4.0.0` 旧版本升级，因接入认证已迁移至标准请求头并启用新版隐私策略协议，须在同一维护窗口一并升级面板与 Agent。

提供 Linux amd64、arm64 程序、安装脚本、构建来源核验清单、SHA-256 校验清单及 Ed25519 签名文件。
