# YZAgent-Next

验证、结果复用与发布步骤见[发布流程](docs/ci-release.md)。

本地配置与日志加密、恢复和查看命令见[隐私保护](docs/log-privacy.md)。

当前源码版本 v5.1.2，配套 Next 0.67.1。版本更新日志见 [CHANGELOG.md](CHANGELOG.md)。

[YZboard-Next](../YZboard-Next) 的节点程序，支持 `sing-box` / `xray-core` 双核心。

正式版从 `v1.13.1` 起采用 `v主版本.次版本.修订号`，不再添加 fork 后缀；上游基线与固定核心依赖单独记录在 [兼容矩阵](YZ_COMPATIBILITY.md)。历史版本继续用于升级和回滚。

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
- sing-box：以官方 `v1.14.0` 为基线，`yz.21` 配套 `P0me1oo/YZ-sing-box v1.14.0-yz.2`，保留用户和路由热更新、Mieru，并修复中转检测发现的 gRPC 与 SS2022 关闭竞争；固定依赖和验证记录见 [兼容矩阵](YZ_COMPATIBILITY.md)
- 可靠性：`yz.19` 让配置、重载和用户应用失败直接进入停止/失败状态，不自动恢复旧配置；同时保留空用户同步、内核重载和退出流量结算修复，验证范围与 Linux 测试方法见 [修复验证](docs/node-reliability-validation.md)
- 故障隔离：单个节点端口冲突或配置错误只停止自身，其他节点继续服务；整体 `/healthz` 返回 503 表示至少有一项失败，不代表所有节点停止。

## 安装

下列配置适用于此源码构建的 Agent；发布包的行为以对应版本记录为准。安装包与固定来源以 GitHub Release 和 [兼容矩阵](YZ_COMPATIBILITY.md) 中的正式发布记录为准；Docker 镜像按独立授权发布，版本可能不同于最新安装包。

### Docker

```bash
docker run -d --restart=always --network=host --stop-timeout=150 \
  -e API_HOST=https://panel.example.com -e MACHINE_TOKEN -e MACHINE_ID=1 -e kernel=singbox \
  ghcr.io/p0me1oo/yz-agent:latest
```

退出时进程最多等待两分钟，完成在途报告、失败批次重试和最后流量上报。Compose 部署应设置 `stop_grace_period: 150s`，避免容器提前被强制结束。

### 安装器（Linux systemd / OpenRC）

安装器会自动识别正在运行的服务管理器。Debian、Ubuntu 等 systemd 系统使用
`yz-agent.service`；Alpine Linux 使用 OpenRC 的 `yz-agent` 服务，并由
`supervise-daemon` 在进程异常退出后自动拉起。

安装器的中文提示、安装摘要和依赖检测说明见[安装过程说明](docs/installer-output.md)。

```bash
# 机器模式
curl -fsSL https://github.com/P0me1oo/YZAgent-Next/releases/latest/download/install.sh | \
  sudo bash -s -- --mode machine --panel https://panel.example.com --token TOKEN --machine-id 1 --version latest
```

通过 `yz-agent bind add-machine` 添加机器。面板为每个节点选择内核，重复绑定时省略 `--kernel` 会保留已有机器的默认内核。

### 升级

已有 Next 机器绑定可沿用机器编号、机器令牌和实例目录。旧的节点令牌配置需要先在 Next 面板建立机器绑定并分配节点。切换前先结清旧面板的待报流量，旧批次将在本地保留供核对。见[服务器流量保护](docs/server-traffic-protection.md)。

从 cedar2025 原版或早期 YZ fork 首次迁移到本 fork：

```bash
curl -fsSL https://github.com/P0me1oo/YZAgent-Next/releases/latest/download/install.sh | \
  sudo bash -s -- upgrade --version latest
```

机器模式的日常更新优先使用面板“服务器管理”的单台或批量“升级”，按操作结果和节点回报版本确认完成；仅提交任务不算成功。入口条件见面板的[机器管理说明](../YZboard-Next/docs/agent-management.md)。本机维护也可使用 `yz-agent upgrade`，版本与服务检查为：

```bash
yz-agent version
yz-agent service status
```

尚未提供 `yz-agent` 命令的旧安装，使用上面的安装器升级命令。新安装不再单独安装 `xbctl`。

`latest` 只解析 GitHub 最新正式 Release，并固定目标 Tag 后再下载。默认命令与安装器升级都先读取已安装程序的版本；相同版本不下载、不替换、不重启，当前版本更高不自动降级。查询失败或版本无法识别时停止并提示原因。支持带或不带 `v` 的版本号，以及历史两段版本和 `-yz.N` 修订；两段版本补零，修订按数字比较，同基线的无后缀正式版高于 `-yz.N`。需要单独重启时使用 `yz-agent service restart`。

从 `v2.19.3` 起，安装、升级和失败恢复最多等待服务就绪 180 秒，单次本机健康检查最多 2 秒且不经过代理。所有节点就绪后才算成功；服务退出或到期仍未就绪时，继续报错并执行原恢复流程。Linux 下防火墙命令超时会终止本次命令及其子进程，避免遗留命令继续占用输出或修改规则。

旧版本执行 `yz-agent upgrade` 时仍使用旧程序内嵌的安装器。需要从本次健康检查失败中恢复时，先使用新版本 `install.sh` 的 `upgrade` 入口完成一次升级，沿用原配置，无需重新绑定面板或填写令牌；成功后继续使用上面的日常升级命令。

当前源码使用显式 GitHub 代理：在 Next 面板新建服务器或生成安装命令时，可填写「GitHub 代理（可选）」。留空直连，填写后使用 `代理地址/原始 GitHub 链接` 下载。代理覆盖安装脚本、最新正式版本查询、发布校验清单和程序附件；不内置公共代理，不测速或自动切换来源。

面板生成的命令先把完整安装脚本下载到临时目录，成功后才执行，结束后清理本次临时文件。脚本下载失败时显示中文原因、直连或指定代理、curl 退出码和重试方式，不执行部分下载内容。安装器和升级命令连接建立最多等待 10 秒，版本查询总时限 30 秒，附件下载总时限 2 分钟。

代理支持 HTTP 或 HTTPS 地址及路径前缀，不接受账号密码、查询参数或片段。它只用于本次安装或升级，不写入 Agent 运行配置；后续本机升级需要时显式传入：

```bash
yz-agent upgrade --github-proxy https://proxy.example.com
# 已下载的安装器也接受同一参数
sudo bash install.sh upgrade --github-proxy https://proxy.example.com
```

面板远程升级未指定代理时使用直连。代理需要同时支持 GitHub 发布页的版本跳转和 Release 附件。程序下载失败保留原程序，日志说明失败阶段、所用来源和原始错误。发布清单和程序经第三方代理获取时，需要信任该代理。

获取到 `SHA256SUMS` 时执行 SHA-256 核验，哈希不匹配立即停止。当前来源无法提供有效清单时，沿用现有行为：明确提示后跳过校验，继续检查程序版本并保留安装失败恢复流程。清单写入失败、缺少目标附件条目或哈希不匹配不会触发跳过。清单缺失时依次尝试正式和历史附件名。

旧版程序和已复制的旧安装命令不会自动获得新逻辑。手工编写的 `curl ... | bash` 命令也不会继承面板生成命令的脚本下载保护，建议使用新版面板生成的命令。

需要回滚或重装固定版本时显式传入旧 Tag，例如
`yz-agent upgrade --version v1.13.1`。回退后会恢复该版本的程序、服务、管理命令与配置目录。

迁移会重新生成标准服务文件，停止等待时间为 150 秒：systemd 使用 `TimeoutStopSec=150s`，OpenRC 使用 `retry="TERM/150/KILL/5"`。自行修改的服务文件会进入安装备份，外部 systemd drop-in 等自定义设置需要另行核对。

### 自定义程序目录（v1.13-yz.23 起）

安装器支持 `--bin-dir /绝对路径`，只安装一个 `yz-agent` 程序（历史版本分别使用 `xboard-node` 和 `xbctl`）。首次安装时在原有安装参数中增加该选项；未指定时，新安装继续使用 `/usr/local/bin`，已有安装沿用保存的目录。

取得对应版本的安装器后，已有安装可以通过升级迁移到其他目录，例如：

```bash
sudo bash ./install.sh upgrade --bin-dir /boot/yz-agent
yz-agent config bin-dir
```

迁移会更新服务启动路径和 `yz-agent` 管理入口，验证新服务后才清理原程序。旧 `/etc/xboard-node` 目录连同实例数据搬到 `/etc/yz-agent`，配置中的受支持文件路径一并更新。OpenRC 日志写入 `/var/log/yz-agent.log`，旧日志保留原位置。程序目录记录在 `/etc/yz-agent/bin-dir`，绑定变更和元数据刷新不会重置它。

后续 `yz-agent upgrade --version <固定版本>` 自动使用保存的目录，无需重复传入路径；`yz-agent uninstall` 和安装器卸载也读取同一记录，仅删除对应程序，不删除用户选择的目录或其中的其他文件。

程序目录必须是可执行、持久化的本地目录，所在文件系统需支持硬链接。路径支持字母、数字和 `/._-`，不能包含空格、特殊字符、重复的中间斜线或 `.`、`..` 路径段。systemd 会等待该目录挂载，OpenRC 会等待本地分区挂载。

升级临时文件直接写到程序分区；旧程序使用硬链接保留，正常升级峰值约为两套程序大小，不再额外复制第三套。下载、校验、替换或启动失败会清理本次临时文件并按阶段恢复原安装；恢复失败则保留恢复文件并报告位置。旧版遗留的 `.new`、`.bak` 文件不自动清理。

自定义目录下不能直接降级到不支持该功能的旧版本。需要降级时，使用支持此选项的安装器先迁回 `/usr/local/bin`。若程序目录位于旧配置目录内部，应先把程序移到独立目录再进行改名迁移。强制结束安装进程后，应先检查遗留锁和恢复文件，再进行下一次安装。实现与验证范围见 [自定义安装目录说明](docs/custom-install-directory.md)。

## 管理命令

`yz-agent` 不带参数显示帮助；`yz-agent run -c PATH` 启动节点，`yz-agent -c PATH` 保留为旧启动参数的兼容入口。

常用命令：

```bash
yz-agent list                          # 查看全部实例
yz-agent status                        # 查看运行状态
yz-agent bind add-machine --panel-url URL --token TOKEN --machine-id 1
yz-agent service restart
yz-agent doctor time                   # 检查 NTP 来源与协议时间偏移
```

`yz-agent service status|start|stop|restart|enable|disable|logs` 会使用当前系统的服务管理器。
systemd 日志由 journal 提供；OpenRC 的 `yz-agent` 日志写入 `/var/log/yz-agent.log`。安装、升级、
卸载和节点绑定变更不需要手工改用 `rc-service` 或 `systemctl`。

安装器和 `yz-agent upgrade` 从 `P0me1oo/YZAgent-Next` 的同一个 GitHub Release 下载当前架构的统一程序，并使用 `SHA256SUMS` 校验。新版本以 `yz-agent-linux-*` 为正式附件名，同时保留内容相同的 `xboard-node-linux-*` 和独立 `xbctl-linux-*` 迁移附件供旧升级器使用。历史 Tag 和附件保持原名。

## 配置

单台机器可使用顶层配置，多台机器使用 `instances` 格式，示例见 `config.yml.example`。Docker 配置和数据挂载的容器目标目录使用 `/etc/yz-agent`，宿主机的数据来源保持原有内容。

## 扩展说明

- 节点运行检查、证书状态与套餐临时限速：[docs/node-operations.md](docs/node-operations.md)
- 用户流量口径、DNS 接管与权限撤销：[docs/traffic-accounting.md](docs/traffic-accounting.md)

- 自动防火墙和 HY2 端口跳跃：[docs/firewall-port-hopping.md](docs/firewall-port-hopping.md)
- Xray REALITY 最低客户端版本: [docs-xray-reality.md](docs-xray-reality.md)
- Xray REALITY 防盗用模式：[docs-reality-anti-abuse.md](docs-reality-anti-abuse.md)
- VLESS/HY2 前置入口与中转落地：[docs-relay.md](docs-relay.md)
- HY2 ECH 握手、中转与构建验证：[docs/hy2-ech-validation.md](docs/hy2-ech-validation.md)
- 自定义路由：[docs-custom-routes.md](docs-custom-routes.md)
- 自定义出站：[docs-custom-outbounds.md](docs-custom-outbounds.md)
- DNS 服务商与 ACME DNS-01：[docs-dns-providers.md](docs-dns-providers.md)

## YZboard Next 的 Shadowsocks 插件

Xray 入站支持 `v2ray-plugin` WebSocket（可带 TLS）。面板需下发 `plugin: v2ray-plugin`、`plugin_opts: mode=websocket;mux=0`、`network: ws` 及对应路径、Host 和 TLS 配置；客户端同步禁用插件复用。插件链路仅保证 TCP。sing-box 入站和其他插件组合会在配置校验时明确拒绝。

## 许可证

MPL-2.0.

## 端口转发

Realm／nftables 配置、运行条件、恢复机制及 TCP 拥塞算法展示见[端口转发说明](docs/port-forwarding.md)。

### 远程维护能力回报

标准 Linux 安装由 root 运行，使用 systemd 或 OpenRC 管理。新控制心跳分别回报重启、升级能力和固定原因码；普通账户、非标准服务、执行工具缺失、登记路径与当前程序不一致时，面板可以显示具体原因。升级还要求完整安装配置，实际执行前重新确认对应能力。现有不识别新字段的面板仍读取原有管理标记，仅在重启和升级都支持时启用远程维护。

非标准测试实例应先确认同机已有安装，再迁入标准流程并保留机器绑定和状态；存在其他标准 Agent 时不得直接覆盖或自动合并。

空闲节点不生成新的计费批次；只有新增计量或限制事件时才创建账单，已有待确认账单继续原编号重试。固定账单仅冻结和计算摘要一次，周期保存复用不可变副本，保留加密落盘和重启恢复。性能对照见[面板与 Agent 性能优化](../YZboard-Next/docs/performance-optimization-20261203.md)。

计费保存期间，节点采样继续在内存中累积。文件编码、加密和同步由独立保存锁排序，发送前仍确认账单已经持久化，写入失败保留原批次重试。检查点合并及清空会同步移除文件校验缓存；缓存最多 4096 条，淘汰后下次访问重新检查文件归属，不降低加密校验要求。
