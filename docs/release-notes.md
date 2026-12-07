# YZAgent-Next v6.0.0

配套 `YZboard Next v0.71.0`，采用唯一单二进制 `yz-agent` 分发并统一双内核协议与运行服务架构。

- **运行服务与双内核架构重构**：节点服务按配置同步、流量上报、日志、设备协调与内核生命周期拆分，共享双内核协议编译、直连防护与连接准入；移除本地 `compat/` 三方副本，改由 `sing-box` 协议注册层直接接入上游 `sagernet/sing-anytls` 与 `YZ-sing-box` 内置模块；合并冷启动重复握手与快照拉取，统一日志轮转与批次持久化。
- **原生单二进制安装与运维**：新增 `yz-agent install` / `uninstall` / `upgrade` 等原生 Go 运维命令，大幅精简 `install.sh` 引导脚本，移除独立 `xbctl`、`xboard-node` 别名程序及 `/etc/xboard-node` 旧目录迁移兼容；移除手工 cgroup `GOMAXPROCS` 覆盖。
- **稳定性修复与用量增强**：修复系统 WireGuard 在隧道启动时固定监听端口被占用可能回退随机端口的竞争问题；控制面配置拉取遇 `409` 版本冲突最多自动退避重试三次；实时用量上报新增单 IP 连接数（`ip_connections`）。
- **接入协议瘦身与配置校验收紧**：移除握手旧能力协商字段、节点启动前旧配置预取（`/config`）、旧主机监控开关及旧机器状态上报接口（`/machine/status`）；`accept_proxy_protocol` 开启时强制要求非空合法 `trusted_proxy_ips`，移除 `custom_outbounds` 废弃驼峰别名与跨内核自动转换、移除 `xhttp` 的 `splithttp` 旧别名及 `cert.auto_tls`。

## 更新要求

1. **同步升级**：本次包含与面板的双向不兼容协议变更，**必须与 `YZboard Next v0.71.0` 在同一维护窗口同步升级**，不可与 `<= v0.69.0` 旧版面板混用。
2. **分发产物变化**：正式发布附件精简为 `yz-agent-linux-amd64`、`yz-agent-linux-arm64` 及配套构建来源核验清单、安装脚本、SHA-256 校验清单与 Ed25519 签名文件，不再附带 `xbctl` 与 `xboard-node`。

提供 Linux amd64、arm64 程序、安装脚本、构建来源核验清单、SHA-256 校验清单及 Ed25519 签名文件。
