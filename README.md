# YZAgent-Next

验证、结果复用与发布步骤见[发布流程](docs/ci-release.md)。

本地配置与日志加密、恢复和查看命令见[隐私保护](docs/log-privacy.md)。

当前源码版本 v8.1.0，配套面板 0.87.0。普通节点支持 VMess TCP Reality 和传统 Shadowsocks 多用户 AES-GCM。Xray 支持 VMess 与 Trojan 的 XHTTP TLS、mKCP 和 Hysteria 传输，sing-box 支持 V2Ray QUIC TLS。Hysteria 2 带宽按客户端方向配置，服务端发送对应客户端下行，接收对应客户端上行。版本更新日志见 [CHANGELOG.md](CHANGELOG.md)。

[YZboard-Next](../YZboard-Next) 的节点程序，支持 `sing-box` / `xray-core` 双核心。

正式版从 `v1.13.1` 起采用 `v主版本.次版本.修订号`，不再添加 fork 后缀；历史版本继续用于升级和回滚。

本项目用于学习和研究。

## 功能

- 协议：V2Ray 系列、Trojan、Shadowsocks、Hysteria2、TUIC、AnyTLS
- 同步：WebSocket 推送与 REST 轮询；设备来源增量上报、五分钟续期与十分钟完整核对，见 [Next 设备同步](docs/next-user-limits.md)
- 用户管理：限速、设备数与连接数限制、超限事件上报、在线 IP 跟踪与热更新
- 部署模式：机器接入与本地独立运行
- 多实例：一个进程可以管理多个 Next 机器绑定，每台机器自动发现所属节点
- 自动防火墙：Linux 上按节点运行状态管理 UFW/firewalld 端口，保留手工规则和共享端口引用
- HY2 端口跳跃：由 Node 管理 nftables/iptables 转发，支持端口列表、范围及其组合；见 [配置说明](docs/firewall-port-hopping.md)
- 中转：Xray、sing-box 均可作为 VLESS/Hysteria2 入口或 Shadowsocks/VLESS 落地，两种内核可以混用；VLESS Encryption 仅用于两端都是 Xray 的链路
- HY2 ECH：`yz.22` 配合面板 `1.12.0` 支持 ECH 前置入口，已验证 sing-box／Mihomo 客户端、中转混淆、密钥轮换和流量累计
- 默认内核：新建使用 sing-box，VLESS 使用 Xray；机器模式按面板节点分别选择，已有配置保持原内核
- 时间校准：为依赖时间戳的 Shadowsocks 2022 链路提供进程内 NTP 校准
- sing-box 的 VLESS、VMess、Trojan 和 Shadowsocks 入站均支持连接多路复用。启用 TCP Brutal 时，节点服务器需加载 Linux `tcp-brutal` 内核模块。独立模式下，`standalone.node.multiplex.brutal` 的 `up_mbps` 和 `down_mbps` 分别填写服务端发送和接收带宽，单位为 Mbps。机器模式由面板自动换算方向。
- 内置内核：Xray 基于官方 `v26.11.9`，sing-box 基于官方 `v1.14.8`。实际使用的 YZ 提交可用 `yz-agent version` 查看。
- 可靠性：`yz.19` 让配置、重载和用户应用失败直接进入停止/失败状态，不自动恢复旧配置；同时保留空用户同步、内核重载和退出流量结算修复
- 故障隔离：单个节点端口冲突或配置错误只停止自身，其他节点继续服务；整体 `/healthz` 返回 503 表示至少有一项失败，不代表所有节点停止。

## 安装

下列配置适用于此源码构建的 Agent；发布包的行为以对应版本记录为准。安装包与固定来源以 GitHub Release 正式发布记录为准；Docker 镜像按独立授权发布，版本可能不同于最新安装包。

### Docker

```bash
docker run -d --restart=always --network=host --stop-timeout=150 \
  -e API_HOST=https://panel.example.com -e MACHINE_TOKEN -e MACHINE_ID=1 -e kernel=singbox \
  ghcr.io/p0me1oo/yz-agent:latest
```

退出时进程最多等待两分钟，完成在途报告、失败批次重试和最后流量上报。Compose 部署应设置 `stop_grace_period: 150s`，避免容器提前被强制结束。

### 安装器（Linux systemd / OpenRC）

`install.sh` 作为轻量引导脚本校验环境、下载并验签单二进制 `yz-agent`，随后委托 `yz-agent install` 原生完成配置落盘、服务注册与健康检查。Debian、Ubuntu 等 systemd 系统使用 `yz-agent.service`；Alpine Linux 使用 OpenRC 的 `yz-agent` 服务，并由 `supervise-daemon` 在进程异常退出后自动拉起。

安装器的中文提示、安装摘要和依赖检测说明见[安装过程说明](docs/installer-output.md)。

```bash
# 机器模式
curl -fsSL https://github.com/P0me1oo/YZAgent-Next/releases/latest/download/install.sh | \
  sudo bash -s -- --panel https://panel.example.com --token TOKEN --machine-id 1
```

通过 `yz-agent bind add-machine` 添加机器。面板为每个节点选择内核，重复绑定时省略 `--kernel` 会保留已有机器的默认内核。

### 升级

已有 Next 机器绑定沿用机器编号、机器令牌和 `/etc/yz-agent` 目录。见[服务器流量保护](docs/server-traffic-protection.md)。

日常更新优先使用面板服务器管理的单台或批量升级，按操作结果和节点回报版本确认完成；本机维护直接使用 Go 原生单二进制升级命令 `yz-agent upgrade`（或运行 `sudo bash install.sh upgrade` 引导升级），版本与服务检查为：

```bash
yz-agent version
yz-agent service status
```

`latest` 只解析 GitHub 最新正式 Release，并固定目标 Tag 后再下载。`yz-agent upgrade` 与引导安装器都先读取已安装程序的版本；相同版本不下载、不替换、不重启，当前版本更高不自动降级。查询失败或版本无法识别时停止并提示原因。需要单独重启时使用 `yz-agent service restart`。

在节点上执行新面板的安装命令即可换绑。首次安装会创建绑定，已有相同面板地址和机器编号时更新该绑定及令牌。只有一个旧机器绑定时会自动替换，即使旧面板已经离线。已有多个绑定且目标是新机器时，安装器列出可选实例 ID，在同一条命令末尾加 `--replace-instance ID` 指定要替换的一项。同时接入另一个面板使用 `yz-agent bind add-machine`。

安装器先准备程序并验证新面板的机器编号和令牌，再切换服务。目标机器的首次整机心跳获面板确认后显示安装完成，空节点列表也可接入。启动失败或 180 秒内未获确认时回滚程序和配置，并报告原服务的恢复情况。单独升级继续使用本机健康检查。每个 Agent 进程共用一个本机健康检查端口，默认 `65530`，重装沿用原设置，显式传 `--health-port 0` 可关闭。`yz-agent list` 分别显示各绑定的状态。

Linux 下防火墙命令超时会终止本次命令及其子进程，避免遗留命令继续占用输出或修改规则。

在 Next 面板「Agent 安装命令」窗口可勾选填写可选的 GitHub 代理与自定义程序目录。未勾选或留空时直连，填写后使用 `代理地址/原始 GitHub 链接` 下载。代理仅支持 HTTPS 地址及路径前缀，不接受 HTTP、账号密码、查询参数或片段，覆盖安装脚本、最新正式版本查询、发布校验清单、数字签名与程序附件；不内置公共代理，不测速或自动切换来源。它只用于本次安装或升级，不写入 Agent 运行配置：

```bash
yz-agent upgrade --github-proxy https://proxy.example.com
# 引导安装器也接受同一参数
sudo bash install.sh upgrade --github-proxy https://proxy.example.com
```

在线下载强制校验 `SHA256SUMS` 与 Ed25519 数字签名 `SHA256SUMS.sig`，签名或 SHA-256 不匹配立即中止。

服务停止等待时间为 150 秒：systemd 使用 `TimeoutStopSec=150s`，OpenRC 使用 `retry="TERM/150/KILL/5"`。

### 自定义程序目录

安装器与 `yz-agent install` / `yz-agent upgrade` 支持 `--bin-dir /绝对路径`，仅安装唯一二进制 `yz-agent`。首次安装未指定时默认使用 `/usr/local/bin`，已有安装沿用 `/etc/yz-agent/bin-dir` 保存的目录。

已有安装可通过升级迁移到其他目录：

```bash
sudo yz-agent upgrade --bin-dir /boot/yz-agent
yz-agent config bin-dir
```

迁移会更新服务启动路径和 `/usr/bin/yz-agent` 管理入口，验证新服务健康后才清理原目录旧程序。OpenRC 日志写入 `/var/log/yz-agent.log`。程序目录记录在 `/etc/yz-agent/bin-dir`，绑定变更和元数据刷新不会重置它。

后续 `yz-agent upgrade` 自动使用保存的目录，无需重复传入路径；`yz-agent uninstall` 也读取同一记录，仅删除 `yz-agent` 程序与入口符号链接，不删除用户选择的目录或其中的其他文件。

程序目录必须是可执行、持久化的本地目录，所在文件系统需支持硬链接。路径支持字母、数字和 `/._-`，不能包含空格、特殊字符、重复的中间斜线或 `.`、`..` 路径段。systemd 会等待该目录挂载，OpenRC 会等待本地分区挂载。实现细节见 [自定义安装目录说明](docs/custom-install-directory.md)。

## 管理命令

`yz-agent` 不带参数显示帮助；`yz-agent run -c PATH` 启动节点。

常用命令：

```bash
yz-agent list                          # 查看全部实例
yz-agent status                        # 查看运行状态
yz-agent install --panel URL --token TOKEN --machine-id 1
yz-agent upgrade                       # 原生单二进制升级与回滚
yz-agent bind add-machine --panel-url URL --token TOKEN --machine-id 1
yz-agent service restart
yz-agent doctor time                   # 检查 NTP 来源与协议时间偏移
```

`yz-agent service status|start|stop|restart|enable|disable|logs` 会使用当前系统的服务管理器。
systemd 日志由 journal 提供；OpenRC 的 `yz-agent` 日志写入 `/var/log/yz-agent.log`。安装、升级、
卸载和节点绑定变更不需要手工改用 `rc-service` 或 `systemctl`。

安装器和 `yz-agent upgrade` 从 `P0me1oo/YZAgent-Next` 的 GitHub Release 下载当前架构唯一二进制 `yz-agent-linux-{arch}`，并校验 `SHA256SUMS` 与 `SHA256SUMS.sig`。

## 配置

单台机器可使用顶层配置，多台机器使用 `instances` 格式，示例见 `config.yml.example`。Docker 配置和数据挂载的容器目标目录使用 `/etc/yz-agent`，宿主机的数据来源保持原有内容。

## 扩展说明

- 节点运行检查、证书状态与套餐临时限速：[docs/node-operations.md](docs/node-operations.md)
- 用户流量口径、DNS 接管与权限撤销：[docs/traffic-accounting.md](docs/traffic-accounting.md)

- 自动防火墙和 HY2 端口跳跃：[docs/firewall-port-hopping.md](docs/firewall-port-hopping.md)
- Xray REALITY 最低客户端版本：[docs/xray-reality.md](docs/xray-reality.md)
- Xray REALITY 防盗用模式：[docs/reality-anti-abuse.md](docs/reality-anti-abuse.md)
- VLESS/HY2 前置入口与中转落地：[docs/relay.md](docs/relay.md)
- 进程内 NTP 时间校准：[docs/time-sync.md](docs/time-sync.md)
- 自定义路由：[docs/custom-routes.md](docs/custom-routes.md)
- 自定义出站：[docs/custom-outbounds.md](docs/custom-outbounds.md)
- DNS 服务商与 ACME DNS-01：[docs/dns-providers.md](docs/dns-providers.md)

## 面板协议扩展字段

面板 0.75.0 起也能通过插件声明为现有协议补充标量参数。Agent 7.1.0 将服务端参数写入 sing-box 入站或 Xray 入站的协议设置，用户认证和监听仍由 Agent 管理。[节点字段声明](../YZboard-Next/docs/plugins.md#协议扩展字段)

## YZboard Next 的 Shadowsocks 插件

Xray 入站支持 `v2ray-plugin` WebSocket（可带 TLS）。面板需下发 `plugin: v2ray-plugin`、`plugin_opts: mode=websocket;mux=0`、`network: ws` 及对应路径、Host 和 TLS 配置；客户端同步禁用插件复用。插件链路仅保证 TCP。sing-box 入站和其他插件组合会在配置校验时明确拒绝。

## 许可证

MPL-2.0.

## 端口转发

Realm／nftables 配置、运行条件、恢复机制及 TCP 拥塞算法展示见[端口转发说明](docs/port-forwarding.md)。

### 远程维护能力回报

标准 Linux 安装由 root 运行，使用 systemd 或 OpenRC 管理。新控制心跳分别回报重启、升级能力和固定原因码；普通账户、非标准服务、执行工具缺失、登记路径与当前程序不一致时，面板可以显示具体原因。升级还要求完整安装配置，实际执行前重新确认对应能力。现有不识别新字段的面板仍读取原有管理标记，仅在重启和升级都支持时启用远程维护。

非标准测试实例应先确认同机已有安装，再迁入标准流程并保留机器绑定和状态；存在其他标准 Agent 时不得直接覆盖或自动合并。

空闲节点不生成新的计费批次；只有新增计量或限制事件时才创建账单，已有待确认账单继续原编号重试。固定账单仅冻结和计算摘要一次，周期保存复用不可变副本，保留加密落盘和重启恢复。

计费保存期间，节点采样继续在内存中累积。文件编码、加密和同步由独立保存锁排序，发送前仍确认账单已经持久化，写入失败保留原批次重试。检查点合并及清空会同步移除文件校验缓存；缓存最多 4096 条，淘汰后下次访问重新检查文件归属，不降低加密校验要求。
