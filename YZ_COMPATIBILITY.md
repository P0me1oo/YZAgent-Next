# YZAgent-Next 适配范围

当前源码只适配同级 YZboard-Next 后端，通过机器身份接入，使用分项计量和完整节点快照。接口依据见[后端路由](../YZboard-Next/internal/panel/agent.go)和[实时通信](../YZboard-Next/internal/panel/socket.go)。

| 功能 | Next 使用的通道 |
| --- | --- |
| 机器接入、发现与管理 | HTTP 握手、机器节点列表、地址、状态、心跳控制及删除确认。节点请求携带同一机器身份和所属节点编号。 |
| 节点配置与用户 | HTTP 节点配置、用户名单、组合快照和分块。WebSocket 推送完整或分块快照，节点列表变化会触发重新发现。 |
| 状态、设备与计费 | 机器和节点分别建立状态会话。设备准入、同步和分项流量通过 WebSocket 或 HTTP 取得回执，机器流量单独上报。 |
| 日志、隐私与运维 | 机器与节点运行日志、路由拦截日志、文件保护、转发配置及健康报告各有独立 HTTP 接口。远程重启、升级和 REALITY 诊断随机器控制心跳交换。 |

节点配置中的协议、核心、证书、中转及路由字段同时由 Next 快照和本地核心读取。已有未分项的流量缓存无法从总量还原直出和入口用量，Agent 保留原批次供核对。

## 历史版本记录

**v2.59.0** 本地开发版配套 Next 0.47.0，修复组合快照的用户凭据同步，并以受限系统身份进行链路诊断；普通用户、计费协议及固定核心依赖保持原兼容关系。尚未发布、部署。诊断身份只在当前节点的短时探测窗口内使用。

**v2.58.1** 本地开发版修复证书恢复、独立加载及地理规则库准备取消，保持 v2.58.0 的通信协议和固定核心依赖，尚未发布、部署。见[可靠性说明](docs/node-reliability-validation.md)。

**v2.58.0** 本地开发版与 Next 0.41.0 使用分项流量协议 `scoped-v2`。能力在握手时协商，既有 YZboard 面板继续使用原有发送路径。切换到新 Next 前应在原面板结清待报数据。[服务器计量](docs/server-traffic-protection.md)

**v2.57.0** 本地开发版与 YZboard 2.32.0、Next 0.39.0 共用服务器删除确认协议。仅一端升级时，Agent 保留未获得心跳签名确认的绑定。[自动解绑](docs/machine-binding-deletion.md)

**v2.56.0** 本地开发版支持 Next 0.36.0 与管理台 0.33.0 的服务器月流量保护，继续使用固定版本的 Xray 和 sing-box。[计量与保护范围](docs/server-traffic-protection.md)

**v2.55.0** 本地开发版支持 Next 0.34.0 与管理台 0.32.0 的用户实时详情。能力由节点状态回执协商。旧面板、租约到期或不支持批量读取的核心沿用原采样和上报路径。双核心继续使用 `go.mod` 中固定的依赖。[采样与兼容说明](docs/next-user-usage.md)

**v2.54.0** 本地开发版支持 Next 0.33.0 与管理台 0.31.0 的机器级服务器监控。旧面板继续使用原有采样和状态协议，见[主机监控说明](docs/host-monitoring.md)。

**v2.48.0** 已正式发布，配套 YZboard 2.28.0 / Dash 0.110.0，并兼容 Next / Dash 0.24.0；未更新运行节点。固定来源、完整 CI 与 13 份附件核验见[发布记录](docs/release-v2.48.0.md)。增加来源限制能力声明、必要实时测量与独立执行状态；保持旧面板版本化防火墙协议与固定核心依赖。完整数据库、受影响包竞态、原生双栈及双核心快照验证见 [Next 验收记录](../YZboard-Next/YZboard-Next/docs/relay-firewall-acceptance.md)。

**v2.47.0** 为配套面板 2.28.0 / Dash 0.110.0 的本地开发版本，未发布、未部署。中转来源核对及独立端口限制见[说明](docs/relay-firewall.md)，正式核心依赖不变，旧面板无版本策略时保持原行为。包含工作区已有 Next 适配改动，验证范围见[记录](../YZboard/docs/relay-firewall-validation.md)。

v2.46.0 为配套 Next 0.22.0 的本地开发版本，尚未发布或部署。新增有界配置分块、转发撤销与本机目标授权；核心依赖保持不变。见[Next 修复兼容](docs/next-security-fixes.md)。

Agent v2.44.0 已发布，运行节点未升级；配套面板 2.25.0 / Dash 0.107.0 已更新生产。固定来源与完整核验见[发布记录](docs/release-v2.44.0.md)。

v2.44.1 本地开发新增 YZboard Next 0.18.0 跨节点 IP 协调的初始化保护：机器节点首次握手失败时等待重试，避免未确认能力便加载有限额用户。控制平面、许可管理及面板客户端相关测试和控制平面静态检查通过；已部署 Huawei-SG、YT-HK 独立 Next 测试实例，未创建正式发布。见 [Next 用户限制兼容](docs/next-user-limits.md)。

本次发布版本 **v2.44.0** 提供路由分类转换与拦截顺序，配套面板 2.25.0 / Dash 0.107.0。包含尚未单独发布的 v2.43.0 改动，正式核心依赖保持不变；说明与兼容边界见[服务端路由](docs/server-route-presets.md)。正式附件与验证结果以后续发布记录为准，下方保留既有版本记录。

[v2.42.0](docs/release-v2.42.0.md) 已正式发布并设为 Latest，包含 Linux 双栈监听检查修复，以及 Xray 的 SS2022 v2ray-plugin WebSocket／TLS 入站适配。客户端必须关闭插件复用，插件链路仅保证 TCP。正式版本、固定源码、检查与附件以[发布记录](docs/release-v2.42.0.md)为准；核心保持 YZ-sing-box v1.16.0 和 YZ-Xray-core v26.12.0。以下保留历史版本的验证记录。

## v2.43.0 OpenRC 远程管理修复（2026-11-21，本地未发布、未部署）

修复 v2.41.0 引入的 OpenRC 进程识别错误：`supervise-daemon` 的 PID 文件保存守护进程编号，Agent 是其子进程。新增核对 OpenRC 服务保存的实际子进程、父进程关系和守护程序身份；进程记录必须为当前运行用户持有的受保护普通文件，拒绝符号链接、可写或异常记录。systemd 继续使用服务主进程编号判断。

配套面板及两个核心的固定依赖不变。当前源码候选版本沿用工作区已有的 v2.43.0；修复机制、验证和首次恢复边界见 [OpenRC 远程管理](docs/openrc-remote-management.md)。尚未发布安装包或更新 SID 56。

## v2.41.0 审查修复正式发布（2026-11-19）

固定源码 `c9a7d18e4d3207197ef35ce16a817185cbd78326`。Go 1.27.3、Linux amd64、Zig 0.15.2 和正式功能标签下，41 包完整竞态回归的 1081 个顶层用例、10 组安装脚本检查通过，6 项既有环境用例按条件跳过；见[完整清单](docs/release-v2.41.0-tests.json)。双架构 13 份正式附件匿名下载与摘要核验通过，构建固定到干净提交，见[发布](docs/release-v2.41.0.md)及[附件](docs/release-v2.41.0-verification.json)。

实际依赖保持 YZ-sing-box v1.16.0 与 YZ-Xray-core v26.12.0，没有本地核心替换。面板管理的直连目标、证书路径、云凭据及 sing-box 地理规则、Reality 防盗用的兼容限制见[修复结果](docs/audit-recheck-20261118.md#七本地修复结果)。通过面板「服务器管理」的升级入口更新节点，以操作结果和回报版本确认完成；固定回退版本 v2.40.1。

## v2.40.1 发布检查发现的监听网络空间修复

汇总 v2.40.0 全部本地更新，并修复 WireGuard 网络空间创建可能使主线程退出后连接表失真的问题。读取期间锁定当前线程，按该线程网络空间及同一进程描述符识别监听；归属仍使用实际进程编号，不扩大到其他进程或改变面板通信。新增独立网络空间回归在旧实现中失败，修复后验证实际监听及进程归属。两个核心和锁定依赖不变，机制与实施记录见[健康检查](docs/healthcheck-logging.md)。固定源码 `6d4f1dd6c156719e7f4f8a8cc22db08bda027099` 的 41 包完整竞态检查通过，合计含固定依赖 1116 项通过、6 项环境跳过，正式构建及 13 份附件核验通过，详见[发布记录](docs/release-v2.40.1.md)。

## v2.40.0 健康检查日志修复（2026-11-17，本地未发布、未部署）

修复成功的本机监听检查产生 Reality 握手错误，以及重复尝试不可用地址产生落地错误的问题。监听检查读取实际进程拥有的 TCP 监听，读取失败显示未检查；健康目标初次优先 IPv4，各出站在最新已校验 DNS 答案中优先复用最近成功地址，保留 IPv6 回退、HTTPS 证书校验和原八秒预算。配置、目标变化、关闭检查及核心停止时清理记录。只调整探测方式和尝试顺序，未全局过滤日志；首次或链路变化时的真实失败仍可能记录。

Go 1.27.3 / Linux amd64 / Zig 0.15.2：健康检查与服务层完整并发回归 140 项通过，2 项既有原生来源隔离用例按环境跳过；双核心、日志和配置相关并发检查 15 项通过，无数据竞争。真实 Reality 入站覆盖两种核心及普通／隐私模式，检查不制造错误，sing-box 的真实无效连接仍正常记录。相关静态检查、Linux amd64 / arm64 构建及固定核心来源核对通过。

两个核心、正式锁定依赖、面板通信及数据库结构不变，无新增面板版本要求。来源为 `78e3af7d992f241bdb8a3f77716c89c80de483b3` 加当前工作区修改，构建明确标记 `vcs.modified=true`；机制、验证及构建摘要见[修复记录](docs/healthcheck-logging.md)。没有提交、推送、发布或服务器更新。

## v2.40.0 日志保存与上传优化（2026-11-17，本地未发布、未部署）

配套面板 2.23.0。运行日志缓存按队列修订号、文件状态和保护密钥保存；加密日志复用句柄并保留外部变更及损坏检查，隐私关闭、重载和退出时回收。握手新增可选最低上传等级，较低等级在脱敏和入队前筛选；本地等级、固定批次位置和 Xray 崩溃事件保持。旧 Agent 忽略字段，旧面板或未知等级沿用原行为。原日志格式、机器密钥、两个核心及固定依赖不变。

相关并发回归、双核心与启动专项、面板日志回归及四次重复微基准通过；范围、环境和实际收益见[日志优化验证](docs/log-performance-optimization.md)。未执行产品完整发布矩阵或生产开关对照，不把微基准比例作为整机 CPU 收益。

## v2.39.0 隐私运行日志加密（2026-11-17，本地未发布）

本地审查修复：访问记录缓存和上报批次核对面板持久保存的停用代次，清理前崩溃或离线期间切换不会恢复旧记录；节点重建初始化当前连接的编号基线，保留有效待报批次。七包完整并发检测、双核心及普通 WireGuard 实连专项、五包静态检查和 Linux amd64 构建通过；面板 SQLite 相关 150 项通过、1 项按环境跳过，MariaDB 11.4.8 同组 151 项全部通过。来源和命令见[审查修复验证](../YZboard/docs/access-policy-verification.md)。

配套面板 2.22.0、管理端 0.104.0。复用已认证机器的内存密钥，Agent、Xray、sing-box 日志逐条加密保存，密钥接口确认的策略同时用于启动出口；原始记录不进入终端或系统服务日志。运行日志队列继续加密、按原批次重试，关闭模式后保留历史日志密文。访问记录开关通过握手、机器控制及 HTTP/WebSocket 状态回执更新，停用时停止采集、缓存和上报，并清理旧队列。

访问记录联动补充：四包 212 个顶层竞态用例通过，2 项既有原生来源 SOCKS 环境检查跳过；双核心及普通 WireGuard 的 6 个实连专项通过，无数据竞争。覆盖关闭期间继续转发、快速重新开启丢弃旧队列、失败与损坏缓存、退出不恢复采集。相关静态检查及 Linux amd64 Agent 构建通过，面板契约与具体复验记录见[联动验证](../YZboard/docs/access-policy-verification.md)。

Go 1.27.3 / 临时 Zig 0.15.2：最终九包 300 个顶层用例通过、两个原生来源隔离用例按条件跳过，无数据竞争；双核心日志并发专项、九包静态检查及 Linux amd64 / arm64 构建通过。正式固定依赖仍为 YZ-sing-box v1.16.0、YZ-Xray-core v26.12.0。源码状态、范围及跳过说明见[验证记录](../YZboard/docs/privacy-log-verification.md)，机制见[隐私日志](docs/log-privacy.md)。未提交、推送、发布或部署。

## v2.38.1 健康检查地址回退（2026-11-16，本地未发布）

基于 `eaed060c4fe642c28ca79ce42ae539dfcca7855f` 加本次工作区修改。修复在 Agent 层完成，面板通信与 YZ-sing-box v1.16.0、YZ-Xray-core v26.12.0 的固定依赖不变。保留全部已校验的 DNS 答案，去重并交替尝试 IPv4、IPv6；连接或 TLS 请求失败后回退，任一地址返回 HTTPS 2xx 即为成功。HTTP 错误直接保留，不跟随重定向。单条出站共享八秒预算，延迟包含回退耗时；机制见[节点运行检查](docs/node-operations.md)。

新用例在旧首地址逻辑下复现失败，修复后 Go 1.27.3 / Linux amd64 / 临时 Zig 0.15.2、正式功能标签的健康检查及服务层竞态回归通过，122 个顶层用例成功，无数据竞争。两项既有原生来源 SOCKS 用例因缺少专用 rootfs、隔离客户端及网络命名空间按条件跳过，不属于本次健康检查验证。双核心真实探测及用户计费隔离的一个顶层用例、Xray/sing-box 两个子场景均通过。

验证命令如下，使用 `CC` 指向临时 Zig 的 `cc -target x86_64-linux-gnu.2.36`；单元超时验证使用 `testing/synctest`，HTTPS 用独立本地证书与测试服务，不访问生产身份。

```sh
go test -mod=readonly -race -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./internal/healthcheck ./internal/service -count=1 -timeout 5m
go test -mod=readonly -race -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./internal/kernel/singbox -run '^TestOperationsProbeBothCoresExcludesUserAccounting$' -count=1 -timeout 1m
```

Linux amd64、arm64 Agent 和 amd64 兼容管理程序构建通过，实际候选版本为 v2.38.1。构建元数据确认 `CGO_ENABLED=0`、工作区基线提交及 `vcs.modified=true`，两个 Agent 架构的核心模块来源与固定依赖一致。源码与构建摘要、跳过清单见[验证记录](docs/health-address-fallback-verification.json)。本次未执行整仓回归、提交、推送、发布或生产部署；临时工具链、测试日志和验证程序在交付前清理。

## v2.38.0 固定双核心与发布验证（2026-11-16）

正式依赖为 YZ-sing-box `v1.16.0` / `ad0c0cfbc7c3827f3058aa666d9f1a3b0e0fd085` 与 YZ-Xray-core `v26.12.0` / `36f4516090e3e2fe88dcbe0840126582cd6fb795`，Xray 模块使用对应完整提交的伪版本；不保留本地核心路径。包括所有下述 DHT、日志与用户流量计量修复，及旧 UDP 会话撤权后捕获日志身份的回归。

Go 1.27.3、Linux amd64、Zig 0.15.2、正式功能标签下，整仓竞态检查 41 包、1018 个顶层用例通过，无失败；6 个既有原生防火墙/端口环境用例跳过。8 包固定依赖竞态与 10 份安装器检查通过；受影响双核心 DHT/撤权/DNS/协议切换实连专项通过。来源、具体跳过和源码摘要见[验证记录](docs/traffic-accounting-verification.json)。下文保留实现阶段验证历史，不代表最终依赖仍停留旧版本。

固定版本已公开发布，50 台在线可管理机器通过面板升级入口更新至 v2.38.0；一条离线旧记录保留。详见[正式发布](docs/release-2.38.0.md)与[生产部署](../YZboard/docs/deployment-2.19.0.md)。

## 用户流量计量与撤权修复（2026-11-16，本地未发布）

候选版本沿用 `v2.38.0`，基于 `0ce56d23ef0c04282bf0d22d2d5698f16e408090` 的当前工作区，并保留已有 DHT 与拦截日志修改。本次修复在 Agent 层完成，正式 `go.mod`、`go.sum` 和两个核心构建标识不变，不需要新核心发布才能生效。

修复普通节点撤权后的旧 Hysteria2/TUIC 会话新请求、DNS 接管 TCP/UDP 计数、普通 WireGuard 的成功写入交错，以及同进程协议切换的累计和回收。旧普通连接继续按原身份计数，中转落地和外层 WG 认证保持原职责；面板通信格式不变。机制和用例见 [用户流量计量](docs/traffic-accounting.md)。

Go 1.27.3 / Linux amd64 / 临时 Zig 0.14.1、正式功能标签下，新增专项并发测试通过；包含双核心实际协议切换、Hysteria2/TUIC 旧会话新 TCP/UDP 请求、DNS 原生 UDP/XUDP 与缓存应答、成功写入和历史回收交错。受影响的 directwg、sing-box、Xray、服务、流量累计、面板客户端、控制层、机器和机器流量共 9 包完整竞态回归通过，554 个顶层用例通过，无断言失败或数据竞争。

3 个既有环境用例跳过：Xray 随机分配端口未落入专用测试端口段；两个原生来源 SOCKS 用例需要隔离客户端、专用 rootfs 和网络命名空间。本次没有补跑这些原生防火墙隔离测试。受影响范围的静态检查除 Xray 外通过；Xray 既有取消函数路径告警位于 `internal/kernel/xray/dispatcher.go:267`，该文件与基线提交一致，完整范围的 `go vet` 因此未通过。

Linux amd64 / arm64 验证构建通过，候选版本均为 `v2.38.0`，`CGO_ENABLED=0`、`vcs.revision=0ce56d23ef0c04282bf0d22d2d5698f16e408090`、`vcs.modified=true`；实际核心来源分别为 YZ-sing-box `v1.15.1` 和 YZ-Xray-core `v0.0.0-20261103192507-3c480b0c0d73`。源码摘要、用例范围和构建校验值见 [核验记录](docs/traffic-accounting-verification.json)。这是未提交工作区的本地验证；尚未提交、推送、发布或部署。

## DHT 识别、拦截与日志适配（2026-11-16，本地未发布）

候选版本：Agent `v2.38.0`、YZ-sing-box `v1.16.0`、YZ-Xray-core `v26.12.0`。工作区起点分别为 `0ce56d23ef0c04282bf0d22d2d5698f16e408090`、`3c602031097cc8e5a690c3b57c7a37ee67caf6c7`、`3c480b0c0d736157547f80036c0eb4687d3f1586`，验证对象包含本次未提交修改。

两个核心负责严格识别标准 DHT 及常见扩展，复用 BT 路由顺序和原有条件，并检查同会话后续 UDP、XUDP 与中转。Agent 仅接收确认后的拦截观察事件，复用已有身份及日志队列；面板不做流量识别。本地优化已补充合法扩展、首包混合 UDP 与条件匹配修复，恢复批量读取并降低解析和扫描开销。验证范围、命令及结果见 [DHT 验证记录](docs/dht-validation.md)，测量见 [DHT 性能记录](docs/dht-performance.md)。

正式 `go.mod`、`go.sum`、核心构建标识和监听配置不变；联调通过独立临时模块文件显式引用两个本地核心。新核心尚无本次完整固定提交，不能把本地验证等同于正式依赖已经生效；需在源码发布后固定新核心再构建发布 Agent。本次未提交、推送、部署或运行镜像发布。

## v2.37.2 Shadowsocks 中转 UDP 分片（2026-11-14，已发布）

正式发布、验证范围和 12 份附件公开下载核验见[发布记录](docs/release-2.37.2.md)。固定源码
`e004d8d2199b392284d7d2006d149ed69df2b3bc`，本次未升级运行节点。

sing-box 自动生成的 Shadowsocks 中转落地监听显式允许 UDP 分片，其他监听默认参数保持。
面板和两个核心依赖不变，只需更新受影响落地节点的 Agent；见[中转说明](docs-relay.md#落地节点)。

Go 1.27.3、正式功能标签下，双核心配置及 sing-box 中转 TCP/UDP、重载和用户更新专项已通过。
新增实际监听检查确认 IPv4、IPv6 均允许分片；回放旧生成逻辑时两项均因禁止分片失败。
核心构建标识和升级版本判断专项通过。

## v2.37.1 设备锁竞争重试（2026-11-13，已发布）

正式发布与验证见[发布记录](docs/release-2.37.1.md)。

配套面板 2.16.6，对设备接口的 503 保留同序号和快照退避重试，原截止时间、权限撤销及 409 / 412 语义保持。旧面板忽略新增声明，双核心固定依赖不变。面板客户端与设备协调两个包的 Go 1.27.3 竞态回归通过，见[设备锁竞争恢复](docs/device-lock-retry.md)。

## v2.37.0 已删除机器自动解绑（2026-11-10，已发布）

[正式发布与安装包核验](docs/release-2.37.0.md)：固定提交 `371e42710335748fa4841c8933e173bcf2ea9832`，41 包/1,001 项完整竞态回归、12 项原生防火墙、依赖兼容、Mihomo 和安装器检查通过，12 份附件下载校验完成；未升级服务器。

配套面板 2.14.0 的绑定状态接口及删除凭据迁移，核实带随机挑战的删除确认后清理配置、独占凭据及安装摘要。启动、安装合并和运行期间均覆盖；旧接口、停用、鉴权失败和升级前已删除的无凭据身份保留。最后一个绑定删除后等待新绑定；持久化数据保留，两个核心依赖不变，见[自动解绑](docs/machine-binding-deletion.md)。

Go 1.27.3 / Linux amd64、正式功能标签下，绑定确认、配置、隐私、管理命令、机器、面板客户端、控制层、服务层及主入口共九个受影响包的竞态回归通过；新增身份覆盖保护补测通过。真实进程验证启动清理、等待绑定、重新绑定及运行中清理；安装器健康、隐私、默认内核、20 个目录场景及 72 个名称迁移/回滚场景通过。修正目录测试的服务发现范围，避免读取宿主机现有服务。amd64 构建通过，`CGO_ENABLED=0`、`vcs.modified=true`，来源为工作区修改；上述为前期开发验证，正式发布结果见本节发布记录；本次未更新生产。

## v2.36.2 设备续期基线修复（2026-11-10，已发布）

[Release v2.36.2](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.36.2) 已发布并设为 Latest，固定源码 `18ec8feeddec48f408cb81aec34edbdbafa31be1`。完整竞态回归 40 包、989 项通过；四种原生防火墙组合 12 项、Mihomo 两项、依赖兼容八包/43 项及八组安装器验证通过。Actions 因账号账单锁定未启动。正式附件来源、公开下载核验和既有测试限制见[发布记录](docs/release-2.36.2.md)。本次未升级生产节点或发布镜像。

准入携带完整快照时使此前的续期基线失效；准入在途或同步期间开始新的准入时，迟到同步确认不能重新激活旧基线。重新确认完整状态后恢复轻量续期，不改变线上的请求格式、许可期限、设备限制和两个核心依赖。

开发验证：设备协调、面板客户端两包完整竞态检查通过；Xray、sing-box、普通 WireGuard、控制层和服务层的设备/许可专项竞态检查通过。amd64/arm64 验证构建及主入口版本核对通过，记录见[开发核验](docs/device-renewal-baseline-verification.json)。这是未提交源码的开发验证记录，正式发布以固定提交的发布记录为准。配套面板已独立部署 2.12.5；本次由用户自行升级运行节点。机制见[设备同步基线](https://github.com/P0me1oo/YZ-Agent/blob/v2.48.0/docs/device-renewal-baseline.md)。

## v2.36.1 错误日志补全（2026-11-09，已发布）

固定源码 `70dfd6deb7d52891eaffb5c98eee004364d26840`，双架构 12 份附件公开下载与校验通过。完整回归首轮 985 项通过、1 项系统 WG 检查失败后同提交单项及整包 10 轮复验通过；依赖、Mihomo、四组合防火墙和安装器验证完成，Actions 因账单锁定未启动。限制及来源见[发布记录](docs/release-2.36.1.md)。未升级生产节点或发布镜像。

补齐控制轮询、日志链路、运行状态持久化及采样故障诊断；保留隐私保护、固定批次重试和核心依赖，与现有面板兼容。面板自身诊断已独立以 2.12.3 部署修补版交付，范围和验证见[日志管理](docs/log-management.md)。

## v2.36.0 正式发布（2026-11-08）

[Release v2.36.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.36.0) 已发布并标记为 Latest，固定源码 `a9c48981ee93ddb830cb30e4b5ae42e3fb4aff82`。配套面板 2.11.0、管理端 0.95.0，在路由页面按用户查询；Agent 上报接口兼容面板 2.10.0 起的能力声明。

- Go 1.27.3 / Linux amd64 / GCC 14 的正式标签完整竞态回归 40 包、978 个顶层用例通过，无数据竞争；原生防火墙辅助项在四组合 12 项隔离验证中补验通过，1 项既有随机端口范围检查因环境条件跳过。依赖兼容 8 包/43 项、Mihomo 两项、安装器 8 组及语法检查通过。
- 固定源码构建 Linux amd64/arm64，版本、VCS revision、架构、CGO_ENABLED=0、vcs.modified=false 和两个核心模块来源一致；12 份正式附件均已匿名下载，11 项 SHA256SUMS 全部通过。
- GitHub Actions 因账号账单锁定未启动，本次使用本机验证和固定源码构建；没有发布 Docker 镜像或升级运行中的 Agent。回退版本 v2.35.0；见[发布记录](docs/release-2.36.0.md)和[核验数据](docs/release-2.36.0-verification.json)。

## v2.36.0 路由拦截记录（2026-11-08，开发验证记录）

支持面板 `2.10.0` 起的上报接口，推荐配套面板 `2.11.0`、管理端 `0.95.0` 的路由页用户汇总。功能范围、队列边界和新增/移除拦截规则时的核心重建行为见[说明](docs/route-block-logs.md)。两个核心固定依赖未改变。

- Go `1.27.3` / Linux amd64，使用 `with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api` 正式功能标签。`go test -mod=readonly -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./internal/accesslog ./internal/panel ./internal/controlplane ./internal/service ./internal/model` 五包普通测试通过，覆盖有界队列、旧访问记录、缓存和隐私存储、能力握手、确认与失败重试；新增拦截缓存验证无用户的落地记录恢复、规则/网络字段与容量上限。
- `go test` 双核心专项 `-run '^TestBlockLog'` 通过，真实本机 VLESS/Shadowsocks 的 TCP、UDP、BT 与端口拦截、正常放行、关闭采集仍保持拦截、重载规则编号、四种入口/落地核心组合均验证。修复首轮发现的 Xray 网络名称大小写漏记；重载夹具使用独立的新配置，符合控制层实际调用方式。
- 核心配置、规则编译、热路由、既有访问记录和普通 WireGuard 专项执行后，更新原断言中的公共拦截标签为规则独立标签，失败项单独复验通过；未跳过断言。普通 WireGuard 新专项确认 TCP 在拨号阶段被拒绝时仍取得记录，TCP/UDP 均保留真实用户、节点和规则编号，旧访问记录不重复。
- Linux amd64 正式标签构建通过，`CGO_ENABLED=0`、`vcs.revision=7ad842033d2d687e1ad8c3b92f20e080b5f8aabe`、`vcs.modified=true`，构建来源为该提交加本地修改。产物 SHA-256 `cb8c4627715318bddfcf8ed915324957e2c9f43005a828a7d2957c51eea351e2`；sing-box `v1.15.1`、Xray `v0.0.0-20261103192507-3c480b0c0d73` 的模块来源已核对。
- 本次未运行全仓完整回归、竞态检查或生产节点联调；不是正式发布安装包，没有提交、推送、发布或升级服务器。临时构建和测试服务在交付前清理。

## v2.35.0 正式发布（2026-11-08）

[Release v2.35.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.35.0) 已发布并标记为 Latest，固定源码 `e5249417c0a4c8b3eb56162f3fcc825c3482462c`。包含 Lite 主机监控切换及每个 IP 连接数；配套 Solid-US LA 已部署的面板 2.9.0、管理端 0.93.0。

- 复用下文同一程序源码的 7 包竞态与面板双数据库相关验证；补充 Xray、directwg 全包及 sing-box 连接/设备专项竞态，167 个顶层用例通过、1 个随机端口范围用例跳过，无数据竞争。8 组安装升级脚本通过。
- 固定提交构建 Linux amd64/arm64，12 份正式附件均已匿名下载，11 项 SHA256SUMS 全部通过；四份构建信息的完整 revision、架构、CGO_ENABLED=0、vcs.modified=false 核对一致，两个核心来源保持不变。amd64 Agent、xbctl 实际版本与完整提交匹配。
- [GitHub Actions](https://github.com/P0me1oo/YZ-Agent/actions/runs/42453194679) 因账号账单锁定未启动，测试步骤数为 0。本次按已授权的发布范围采用本地验证和构建，未新增完整 CI、外部 Mihomo、四组原生防火墙或生产节点联调结果。
- 没有发布 Docker 镜像或升级运行中的 Agent。使用面板“服务器管理 → 升级”更新，以回报 v2.35.0 确认完成；最近正式回退版本 v2.33.1。固定附件摘要和详细范围见[发布记录](docs/release-2.35.0.md)。

## v2.35.0 Lite 主机监控切换（2026-11-08，开发验证）

配套面板 2.9.0，沿用管理端 0.93.0。新增 `host_monitoring` 策略，机器与全部节点共享；关闭后跳过主机采集并过滤报告中的 CPU/内存/磁盘/网速/负载，保留代理业务、进程指标、控制和流量保护。解绑或停用自动恢复，网络失败保持上次策略，旧面板无字段时沿用原行为。详见 [主机监控切换](docs/host-monitoring.md)。

- Go 1.27.3 / Linux amd64，正式构建标签：`go test -mod=readonly -race -count=1 -timeout 5m -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./internal/monitor ./internal/panel ./internal/controlplane ./internal/machine ./internal/service ./internal/tracker ./internal/machinetraffic`，7 包通过，无数据竞争。使用临时解包 GCC 14，不安装或修改系统软件。
- 新增检查证明关闭时不调用系统采集器、机器/节点策略同步、旧面板和失败响应兼容、HTTP/WS 回执停报与恢复、空机器心跳、重试原批次过滤、节点流量/连接/IP/设备/运行状态保持。临时链接环境首轮缺少 libc 路径，补齐后上述命令通过。
- `CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=true -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./cmd/yz-agent` 成功，实际版本 v2.35.0；来源为工作区基线 `21a2b82d4b24c0a78ed660fa5b0326e4258b515f` 加未提交改动，`vcs.modified=true`。YZ-sing-box v1.15.1、YZ-Xray-core v0.0.0-20261103192507-3c480b0c0d73 固定依赖不变。
- 面板双数据库各 109 项、1091 断言通过。未执行全项目回归、arm64 构建、双核心完整联调或生产节点验证；临时构建仅用于验证，未发布安装包、提交、推送或部署。

## v2.34.0 每个 IP 的连接数（2026-11-08，本地未发布）

配套面板 2.8.0、管理端 0.93.0。新增 `ip_connection_counts`（用户 ID → 完整公网来源 IP → 活跃连接数），两种内核复用连接引用计数，Xray 包含排空中的旧实例，普通 WireGuard 使用连接建立时登记的来源。实时及兼容 HTTP 通道均发送；空快照清空，采样失败撤销旧样本，IPv6 保留完整地址，设备名额和计费不变。

Go 1.27.3 / Linux amd64，`CGO_ENABLED=0`，使用 `with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api` 构建标签：

- `go test -mod=readonly -count=1`：`internal/kernel/xray`、`internal/directwg`、`internal/service`、`internal/tracker`、`internal/controlplane`、`internal/panel` 六个包通过。新增检查覆盖同源多连接、不同 IPv6、重复关闭、热重载旧实例、WireGuard 来源保持、采集失败/不支持、HTTP 上报及实时空快照。
- `internal/kernel/singbox` 使用 `-run 'IPConnection|Connection|ConnTracker|Device|ConnLimit|RelaySource|RelayUserAlive|Snapshot' -timeout 5m`，相关连接、设备和快照检查通过。首轮全包运行进入无关的慢健康检查后终止，未声明 sing-box 全包通过；Xray 新测试首次误用布尔返回值导致编译失败，修正断言后整个 Xray 包通过。
- `go build -mod=readonly -trimpath -buildvcs=true ... ./cmd/yz-agent` 成功。产物实际来源为当前未提交工作区，`vcs.modified=true`；模块仍为 YZ-sing-box v1.15.1 与 YZ-Xray-core v0.0.0-20261103192507-3c480b0c0d73，未更换核心依赖。

未运行全项目回归、竞态检测、arm64 构建或真实公网节点联调；本次不是发布或服务器升级，未提交、推送、Tag 或 Release。协议与展示规则见 [中转说明](docs-relay.md#每个来源-ip-的连接数)。

## v2.33.1 运行检查修复与优化（2026-11-07，已发布，未部署）

[Release v2.33.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.33.1)，固定源码 `b61051f2abfae5d94b9a82f2d21048018e52ea37`。12 份附件下载及校验通过，两种架构、版本、核心模块来源与 vcs.modified=false 核对一致；Actions 因账单锁定未启动，按确认采用本地检查手动发布。未新增完整 CI、外部 Mihomo 或四组原生防火墙验证；详见[配套发布记录](../YZboard/docs/release-2.6.1.md)。

配套面板 2.6.1、管理端 0.91.1。修复采样抖动、HTTP/3 监听、慢出站误报及停机旧结果，缓存规则摘要并消除重复运行状态。正式标签下 autospeed、healthcheck、limiter、service 全包与双核心相关专项竞态通过；核心固定依赖不变。本版已发布、未部署；验证范围见[运行检查](docs/node-operations.md)。

## v2.32.1 安全依赖更新（2026-11-07，本地未发布）

- Brotli 1.2.8、klauspost/compress 1.20.3、Chi 5.5.0、MongoDB 驱动 1.17.10、x/net 0.62.0；x/crypto 固定到 `v0.58.1-0.20261009181718-2f1f834330b2`，与 0.58.0 的源码差异仅为未使用的 openpgp 目录。两个核心及本地兼容模块固定来源保持。
- Go 1.27.3，正式构建标签完整竞态：38 个包、941 个顶层用例通过，无数据竞争；6 个依赖特定环境的用例跳过。8 个核心/兼容包竞态与安装器八组脚本通过。首轮普通测试误用默认 10 分钟总时限，在正常健康检查等待期间超时；最终按项目 20 分钟时限完成，sing-box 包耗时 685 秒。
- 最低工具链、CI、Socket 检查及 Docker 构建从 Go 1.27.1 统一至 1.27.3，覆盖标准库 HTTP/2、TLS 与证书信任等公告；复用同一 Go 1.27.3 的测试结果。没有构建或发布 Docker 镜像。
- govulncheck v1.9.0 对主入口及 internal 包按正式构建标签扫描，无安全公告命中。没有执行外部 Mihomo 或四组真实防火墙集成。
- Linux amd64、arm64 构建成功，CGO_ENABLED=0；实际模块仍为 YZ-sing-box v1.15.1、YZ-Xray-core `v0.0.0-20261103192507-3c480b0c0d73`。VCS revision 为 `8622d86cc5c3e565de344f5c668ad86038cfb97e`，vcs.modified=true；amd64 实际版本 2.32.1。这是未提交工作区的验证构建，没有发布安装包或部署节点。
- 按用户要求保留校验清单获取失败时的镜像降级行为。配套面板 2.5.2 的凭据、流量授权修复和详细检查见[修复记录](../YZboard/docs/security-fixes-20261107.md)。

## v2.32.0 正式发布（2026-11-06）

- [Release v2.32.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.32.0) 已发布，固定源码 `e9aa39b297a670ce99ce5042cf9979a429f2b002`，配套面板 2.3.0、管理端 0.88.0。包括此前全部隐私开关恢复改动和 XHTTP 参数、分流、ALPN、HTTP/3 UDP 防火墙适配。
- [固定来源发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/42066161712) 的完整并发回归、兼容模块、Mihomo、安装器与 UFW/firewalld × nftables/iptables 四组原生防火墙均通过；amd64、arm64 构建及 Release 成功。
- 12 份安装附件已下载，11 项 SHA256SUMS 校验全部通过；兼容入口与 Agent 字节一致，两种架构及四份构建信息的完整提交、CGO_ENABLED=0、vcs.modified=false 匹配。amd64 Agent 与 xbctl 实际版本均为 v2.32.0。Agent SHA-256：amd64 `b31e99ca041945a7ebf26d1cef79871d35bab2623454a8cfd8da98db52f12c74`，arm64 `eb4a6f4d0e3b8db111029f1677861511b74b13ec7e4751c5ab821dcd0a41ccfb`。
- 正式核心依赖仍为 YZ-sing-box v1.15.1 和 YZ-Xray-core v0.0.0-20261103192507-3c480b0c0d73。按本次范围仅发布安装包，不升级 Agent 节点。


## v2.32.0 XHTTP 参数适配（2026-11-05，本地未发布）

- 配套面板 2.3.0、管理端 0.88.0。统一 extra 优先级、旧会话/连接池字段和 PHP 空对象，启动前调用固定核心校验；下载端口接受数字字符串，Reality 下载补齐默认 chrome 指纹。
- XHTTP ALPN 下发到普通及中转流配置，原生 HTTP/3 使用 UDP 防火墙计划并拒绝 TCP PROXY 头。VLESS 未启用 Encryption 时，XHTTP 不允许 Vision；正常空 Flow 和已有有效 Encryption 参数保留。
- Go 1.27.3：internal/xhttp、internal/model、internal/kernel/xray、internal/firewall 四个包测试通过。实际传输覆盖四种模式、TLS HTTP/2、HTTP/3、三个分流模式的独立 TLS 下载及反向代理请求计数；两份面板 PHP 订阅结果通过实际核心配置构建。
- Xray 正式依赖仍为 v0.0.0-20261103192507-3c480b0c0d73，sing-box 依赖不变。没有发布产物、更新服务器或执行新的核心依赖升级。


## v2.31.0 隐私保护开关（2026-11-05，发布准备）

- 配套面板 2.2.0、管理端 0.87.0。支持反复开关、运行日志恢复、受管理文件及配置备份解密、关闭后整机冷启动；保留身份隔离和文件写入屏障。两个核心及固定依赖不变。
- Go 1.27.3：隐私、配置、日志、面板通信、主启动入口、证书、运行日志队列及访问记录八个包的并发检测通过；覆盖关闭后无缓存密钥冷启动、文件写入屏障、失败重试、跨机器密钥拒绝及多实例隔离。Xray、sing-box、安装维护、机器与节点服务相关测试通过，双核心隐私及自定义配置补查、相关 go vet 通过。
- 仅验证本地受影响路径，没有执行服务器写操作或真实整机重启。
- 发布前执行固定源码完整验证；服务器更新另按本次授权的目标执行。

## v2.30.1 Vision 计量修复正式发布（2026-11-04）

- 保留已认证用户的 Vision 内核 splice；核心通过包装回调执行限速，并按实际写出字节更新全部计数器，修复中转嵌套计数遗漏及长连接计量延迟。
- Agent 关闭登记提供包装链解包接口，保留快速复制。YZ-Xray-core `v26.11.1` 正式依赖为 `v0.0.0-20261103192507-3c480b0c0d73`，完整来源 `3c480b0c0d736157547f80036c0eb4687d3f1586`，包含 32 位 Linux 兼容及格式修正；YZ-sing-box 仍固定为 `v1.15.1`。
- [Release v2.30.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.30.1) 已正式发布，固定 Agent 源码 `d553bc5d5d3ab57b5a622c898fe15ae466e89116`。默认依赖、模块校验和核心构建标识已更新；专项记录见 [Vision 流量计量](docs/vision-accounting.md)。
- [固定来源验证](https://github.com/P0me1oo/YZ-Agent/actions/runs/41707738940) 全部必需任务成功：全仓和兼容模块并发回归、Mihomo、安装器与四组原生防火墙通过；日志记录 1,864 条测试及子测试通过、47 条包级成功。普通 WG 精确流量断言等待写入回调完成，未修改生产统计或放宽字节数。
- [发布流水线](https://github.com/P0me1oo/YZ-Agent/actions/runs/41710775597) 复用同一提交的成功检查，双架构构建及固定来源验证通过，Release 已发布 12 份附件。Docker 任务明确跳过，未发布镜像或更新服务器；按用户要求未执行公开附件下载、校验、运行版本及模块来源复核。

## v2.30.0 调度探测与可靠性修复正式发布（2026-11-03）

- [Release v2.30.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.30.0) 已正式发布，时间 `2026-11-02T16:32:48Z`（北京时间 2026-11-03），固定源码 `ec5926e8e482b8890db11a9a63a671c7a013c788`。基于 `f371baf`，包含既有独立落地探测和本次 15 项可靠性修复；没有遗漏未提交实现。
- [发布流水线](https://github.com/P0me1oo/YZ-Agent/actions/runs/41479660982) 所有必需任务成功：Go `1.27.1` 全仓与兼容模块并发检测、Mihomo WireGuard/Reality、八组安装器，以及 UFW/firewalld × nftables/iptables 四组原生防火墙通过。主验证日志包含 47 条包级成功、1,848 条测试及子测试通过记录，没有数据竞争报告。
- 12 份原始附件已匿名下载，GitHub 大小、公开摘要和 `SHA256SUMS` 的 11 项全部匹配；安装器与固定提交逐字节一致，旧 `xboard-node` 名称附件与对应 Agent 字节一致。两份核验附件见 [verification.json](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.30.0/verification.json) 及[摘要](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.30.0/verification.json.sha256)，共 14 份附件。
- Agent 和历史管理工具的 ELF、VCS revision、`vcs.modified=false`、Linux/目标架构及 `CGO_ENABLED=0` 均核对；下载的构建记录与二进制实际信息一致。amd64 两份程序运行 `-v` 显示 `v2.30.0` 和正确完整来源；arm64 核验架构与元数据，未进行原生运行。
- 核心固定依赖保持 YZ-Xray-core `v26.11.0` / `v0.0.0-20261031144429-b56aa7997c7e`（上游 `v26.10.31`），以及 YZ-sing-box `v1.15.1`。原生统计模块在 Agent 内接入固定接口，没有改变核心仓库或引入本地路径依赖。
- Agent SHA-256：amd64 `35ac3104b0db5beb02075a583b874b157904536106efe2c532b1c04ec9eabc2d`；arm64 `3e30d870fa440c16849cdf9948c9a9930f6f516d099293eaea2a22dcdf761c32`。
- 调度功能配套面板 `1.114.0`、管理端 `0.84.0`，其他修复继续兼容原有面板。改动、同机基准和证书/增量恢复边界见 [可靠性修复](docs/reliability-review-2026-11.md)。初始本地 10 分钟超时已由完整包和正式流水线检查覆盖，没有删除或弱化失败用例。
- 日常更新使用面板“服务器管理”的单台或批量“升级”，核对操作结果和节点回报 `v2.30.0`。上一正式版 [v2.29.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.29.0) 可获取；回滚前正常退出并合并增量，异常退出遗留增量时先用支持该格式的版本恢复。
- 本次 Docker 任务明确跳过，没有推送镜像或修改镜像别名，没有更新服务器或生产数据。文档补记复用本次固定来源结果，不再次执行完整回归。

## v2.29.0 Xray 升级与计量确认超时正式发布（2026-11-02）

- [Release v2.29.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.29.0) 已正式发布，时间 `2026-11-02T01:47:46Z`，固定来源 `069d0303930ad9ed2e4ad1c3492f880024f48ccd`。包含已发布 `v2.28.3`、Xray 升级分支与本地 `32688999c951cabc071f1d941f6e658b9cac749d` 的 180 秒代理计量确认修复，配套面板 `1.112.0`。
- [发布流水线](https://github.com/P0me1oo/YZ-Agent/actions/runs/41372782536) 全部必需任务成功：Linux / Go `1.27.1` 全仓与兼容模块竞态、Mihomo WireGuard/Reality、安装器，以及 UFW/firewalld × nftables/iptables 四组原生防火墙均通过。Test 日志含 46 条包级成功、1,792 条测试及子测试通过记录；5 条需要原生防火墙环境的跳过记录保留，由四组隔离防火墙检查覆盖，没有跳过或弱化本次用例。本机 Go `1.27.3` 的全部 Go 模块校验通过。
- 12 份安装附件已匿名下载，GitHub 大小、摘要及 `SHA256SUMS` 的 11 项全部匹配；安装器与固定提交逐字节一致，两个架构的旧名称兼容附件与 Agent 字节一致。两份核验附件已上传，总计 14 份，见 [verification.json](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.29.0/verification.json) 及其校验文件。
- 四份 Agent/管理工具的实际 ELF、完整 VCS revision、`vcs.modified=false`、`CGO_ENABLED=0`、`-trimpath=true`、Linux/目标架构和实际 Go `1.27.1` 均已核对，下载构建信息与程序实际元数据一致。amd64 两份程序已本机运行 `-v`，显示 `v2.29.0` 与正确完整来源；arm64 完成构建和 ELF/元数据核验，未执行原生运行。
- Agent 实际依赖为 YZ-Xray-core `v26.11.0` / `v0.0.0-20261031144429-b56aa7997c7e`，固定核心 `b56aa7997c7ee6afe79664e13d64984da6a60f1c`，上游 `v26.10.31` / `a4a3dff5b20c2faae567b742c172c7b95e75c083`；sing-box 继续固定 YZ `v1.15.1`。没有开发期相邻核心路径替换，Node 随源码固定的兼容模块保留。
- Agent SHA-256：amd64 `6d11be9f3925b2bf7d620e0a7c53ba3473f265d55750c43f6e5ebdb851de8938`；arm64 `ae27a95c93f4a379392b9940c6c47451d360704d40a8aec73d303f6e62a9a4a3`。有效面板确认超时由 30 秒延长至 180 秒，31 秒与 179 秒保持可用、180 秒保护、未增长确认续期及恢复用例通过；超限和计量/持久化异常仍立即保护。
- 本次 Docker 任务明确跳过，没有推送镜像或更新镜像别名；安装包 Release 已独立完成。镜像发布须单独授权，以正式固定 Tag 手工显式开启。没有更新生产服务器或修改生产数据。
- 先更新配套面板，再通过面板“服务器管理”的“升级”入口更新相关 Agent，并以实际节点回报版本确认成功。上一正式版 [v2.28.3](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.28.3) / `361a57ce8625e9d7bdb2d8fec79af7f2291c3b4e` 可获取；回退将恢复旧 Xray 和 30 秒计量确认期限。

以下保留历史开发与发布核验记录，v2.29.0 最终来源和状态以上方正式记录为准。后补文档复用同一固定来源结果，不重跑完整回归。

## v2.26.0 工作区计量确认超时调整（2026-11-01，开发记录，已纳入 v2.29.0）

- 当前 `dev` 基于 `ed15db8` / `v2.26.0`，保留已有 README 和 CHANGELOG 修改，只将代理模式的有效面板确认超时从 30 秒改为 180 秒；配套面板 `1.112.0`。没有合入其他分支、改变核心依赖或发布版本标签。
- Go `1.27.3` 下执行 `CGO_ENABLED=0 GOTOOLCHAIN=local go test -mod=readonly -v ./internal/machinetraffic` 通过。补充 31 秒及 179 秒保持可用、180 秒停止、累计未增长的有效确认续期检查，原有跨月、超限、存储失败和恢复路径继续通过。
- 面板相关 156 项、3602 条断言及 60 秒调度、5 秒 TCP 检查验证见[面板兼容记录](../YZboard/YZ_COMPATIBILITY.md)。本次未运行完整竞态或发布回归，未生成安装包、提交、推送或部署；旧 Agent 的 30 秒行为仍需配套更新后改变。

## v2.29.0 Xray v26.10.31 固定依赖（2026-10-31，开发记录，已正式发布）

- Agent 起点为 `000dc0d4498ce23c61c04abe44869e02f3d430aa`，包含已发布 `v2.28.3` 的全部功能；独立分支 `upgrade/xray-v26.10.31` 保留原工作区已有修改。
- 核心起点为 `610390d105c8f08bf4f3e756d3abb03d7c7cea32`，目标为 YZ-Xray-core `v26.11.0`，固定官方上游 `v26.10.31` / `a4a3dff5b20c2faae567b742c172c7b95e75c083`。保留 YZ 统计、限速、PROXY 信任名单、SS2022 时间与连接释放和 REALITY 双模式兼容。
- 核心固定为 `b56aa7997c7ee6afe79664e13d64984da6a60f1c`，已推送至 `P0me1oo/YZ-Xray-core`；Go 模块为 `v0.0.0-20261031144429-b56aa7997c7e`，模块校验值为 `h1:ws1plFBIRyNkRjkIRmeVflD+XSBYeH2UXCLv1QOwmt8=`。`go.mod`、`go.sum` 和构建标识统一指向该固定来源，不保留开发期本地核心替换。
- sing-box 保持 YZ-sing-box `v1.15.1`，面板通信、配置下发和状态回传格式不变。Linux/amd64、Go `1.27.3`、完整功能标签下，核心入口、Xray、sing-box、服务、面板通信、模型和机器管理共 7 个包的竞态测试通过，覆盖真实双核心中转、流量与在线来源回收、闲置连接、热更新、重载及错误恢复。
- Linux amd64、arm64 开发构建通过，实际 ELF 架构、Go 版本、关闭 CGO、`-trimpath=true`、VCS 起点及 `vcs.modified=true` 已核对；开发产物不作为正式发布附件。
- 固定依赖后，版本标识、Xray 适配和 Agent 主程序测试通过，管理工具编译通过；从 Agent 模块运行的 MPTCP 默认监听回归通过。下载模块中的 1,241 个文件与核心固定提交逐文件一致，未包含协作规则，全部 Go 模块校验通过。
- Agent 功能源提交为 `ab0baa27fc9cbb32e9de49b282aa95dbabd58609`。从干净提交构建的 Linux amd64、arm64 Agent 和管理工具共四份程序通过 ELF、完整 VCS revision、`vcs.modified=false`、`CGO_ENABLED=0` 与 `-trimpath=true` 核验；Agent 实际模块为上述固定新核心，sing-box 仍为 `v1.15.1`。amd64 两份程序实际执行版本入口，显示 `v2.29.0`、Xray 上游 `v26.10.31`、YZ fork `v26.11.0` 和正确完整来源。
- 本地固定来源 Agent SHA-256：amd64 `17e9b37000d83cde35b28065bde5642de289dc9dae4c6bbd925b543aeaaea4fb`，arm64 `69acecde9ba34fe18133a6ed6b614731b28fdb284d9ba989a50351894a2809f2`。这些是本地构建核验值，未作为正式附件发布；后补文档复用已有验证，不重复协议回归。
- 上游核心完整测试、兼容补丁竞态、REALITY 互通、MPTCP 默认监听回归和双架构构建通过，详情见核心 `YZ_FORK.md`。尚未运行 Agent 全仓、外置 Mihomo 或四组原生防火墙发布检查；未发布或部署。

## v2.28.3 设备空闲许可归还与正式发布（2026-10-30）

- [Release v2.28.3](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.28.3) 已发布，固定来源 `361a57ce8625e9d7bdb2d8fec79af7f2291c3b4e`，最终配套面板 `1.111.8`。面板 `1.111.7` 为保留的中间标签，未完成发布；协议初稿中的该版本号由本节更新。
- [发布流水线](https://github.com/P0me1oo/YZ-Agent/actions/runs/41009580982) 全部成功：Go `1.27.1` 完整竞态、两个核心和兼容模块、Mihomo WireGuard 客户端、安装器，以及 UFW/firewalld × nftables/iptables 四组原生防火墙均通过；两架构安装包及镜像从同一固定提交构建。
- 12 份原始附件已匿名下载；GitHub 大小和 SHA-256 均匹配，`SHA256SUMS` 的 11 项全部通过。两个架构的旧名称兼容附件与 `yz-agent` 字节一致；ELF 架构、实际构建元数据、完整提交、`CGO_ENABLED=0`、`vcs.modified=false` 及四份构建信息核对通过。amd64 的 `yz-agent`、`xbctl` 已独立执行版本入口；两架构镜像版本由流水线实际运行核对。
- Agent SHA-256：amd64 `74caa7b8c69643b032fbb9b43bcd39e7e9e38dcb23f82fb620fba0ae3eaab6f2`；arm64 `ca64c43be3f0a1955f82827127ca931c5b5ecbfc66755a8c2df2487f96311428`。固定依赖仍为 YZ-sing-box `v1.15.1` 和 YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`。
- 镜像版本标签、完整提交标签和 `latest` 均指向 `sha256:98e6e0f6782119a487e4086cb6dda6496be84ccfa97cc42f243b911430abf1c8`；两架构 OCI revision 与来源提交一致。已上传 [verification.json](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.28.3/verification.json) 和校验文件，共 14 份附件。
- 在线空闲许可在确认无连接和在途申请后停用并归还，归还后重连需重新申请；断联未归还、未撤销的许可仍保持原固定一小时期限。迟到许可、新旧会话、权限恢复、真实关闭及多节点共享继续受保护。未部署生产或修改生产数据；无到期保证的旧协议残留仍需真实关闭证据。

## v2.28.2 正式发布核验（2026-10-29）

- [Release v2.28.2](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.28.2) 已发布，固定来源 `698e7df5712e848e2a45eb835ad367c55f948c4d`，配套面板 `1.111.3`。下节开发阶段记录保留；本节为正式交付依据。
- [发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/40890125681) 的 Linux / Go `1.27.1` 完整竞态、底层兼容模块、Mihomo、安装器及 UFW/firewalld × nftables/iptables 四组原生防火墙检查全部通过。没有重复运行同一源码的完整回归；两个架构程序与镜像从同一固定提交构建。
- 12 份原始附件已匿名下载，大小与 GitHub 摘要一致，`SHA256SUMS` 的 11 项全部匹配；同架构的 `yz-agent` 与旧名称兼容附件字节一致。实际 ELF 架构、四份构建信息中的完整提交、`CGO_ENABLED=0`、`vcs.modified=false` 和固定核心来源均核对通过。程序版本由发布工作流实际运行核对：amd64 程序和两个架构镜像均为 `v2.28.2`，不是以 Go 自动生成的模块版本代替程序版本。
- Agent SHA-256：amd64 `1e089676dcf5af3fbc5e15294e13be20f9d3ac8314307cca705e307c17ba5159`；arm64 `6001350d64e0c953528a2a91f54072b0383ed46812305883c11dae23133e0158`。固定依赖仍为 YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.28.2`、完整提交标签和 `latest` 指向同一 manifest：`sha256:2277fe9500c675990e7c7008cb4d7c950b368fcdf56d0f8126051f2307f95f07`。`linux/amd64`、`linux/arm64` 的 OCI revision 均与固定来源一致，可匿名获取；详情见 [verification.json](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.28.2/verification.json) 与对应校验文件。
- 先更新面板，再更新 Node。上一版 `v2.28.1` / `0525180ef59c1856f7412a9f93e7d7c251dd0ac8` 及镜像摘要 `sha256:27b441355a7c807d626d57987554a6be3f3e5dff9e27f419d5e2f929cd34f7fd` 已核对可获取；回退会失去本次撤销恢复修复。本次未连接或更新生产服务器，生产故障是否完全由此造成仍未最终确认。

## v2.28.2 设备许可撤销恢复修复（2026-10-29，本地未发布）

- 基于干净的 `dev` / `016e604661c42c4445f6b74c7000d220b604e64a`，配套面板 `1.111.3`。两个核心、Go 依赖、管理端不变；保持原共享许可编号、设备名额、真实关闭及一小时断联期限。
- 撤销记录保留请求边界和已处理的撤销序号。重新授权必须在撤销后发起，并由面板返回的 `confirmed_sequence` 覆盖该请求；响应抵达顺序和墙上时钟都不能单独解除撤销。用户移除阻止未知许可的在途申请，旧会话响应不影响新会话，旧空列表继续不能删除新授权。
- Go `1.27.0` / Windows amd64 的 `internal/devicegate`、`internal/panel` 整包竞态检查通过；补齐旧会话保护后设备管理整包竞态再次通过。新增七项顶层恢复测试，包含六组撤销方式/恢复入口、三组缺失/过旧/矛盾核验，以及真实关闭、断联、用户移除、会话重建、多节点共享和响应乱序；HTTP、长连接及确认丢失转 HTTP 均验证核验序号传递。
- 完整功能标签的 Xray、sing-box、普通 WireGuard、服务及控制通道专项竞态检查全部通过。覆盖设备准入和真实关闭、到期计数释放、机器额度保护、配置失效后恢复、双核心 JSON/YAML 启动与重复重载的数据收发；没有扩大到整库回归。补强后的“已获重新授权但旧连接未释放”用例单独通过。
- Linux amd64 完整功能标签构建成功，版本入口为 `v2.28.2`，`CGO_ENABLED=0`、`-trimpath`、`vcs.modified=true`，VCS revision 为上述基线；这是未提交工作区构建，不是正式附件。实际固定来源为 YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`，SHA-256 为 `1cfee3629486238d8fa01369c8fdf8325b57af9bc61e9b933713386f392aa46e`。
- 本机 WSL 启动虚拟机超时（`Wsl/Service/CreateInstance/CreateVm/0x800705b4`），Linux 产物未完成实际版本执行或 Linux 运行验证；以上双核心实际运行结果来自 Windows。未重启或修改 WSL 服务。
- 先更新面板，再更新相关 Agent；旧面板缺少核验序号时不能提前恢复已撤销原编号。未运行全库回归或服务器测试，未提交、推送、发布。原诊断只确认本地缺陷，生产故障的最终因果仍未确认。结果与本地构建位于 `D:/tmp/yz-lease-recovery-20261029/`，修复语义见[设备许可](docs/device-counting.md)。

## v2.28.1 加密配置启动与文件豁免修复（2026-10-29，已发布）

- 基于 `dev` / `ed15db8bfdd1fbfef253ecbee87167830efe9d55` 及已有未发布改动，配套面板 `1.111.1`、管理端 `0.81.0`。包含此前隐私保护及跨节点许可功能，YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987` 固定依赖不变。
- 自定义配置的启动与重载校验统一通过解密读取；加密豁免按已登记主配置及同目录启动文件的完整路径判断，不再豁免任意目录的同名文件。
- Go `1.27.0` / Windows amd64 的 `internal/model`、`internal/privacy`、`internal/config` 整包检查通过。新增用例覆盖双核心 JSON/YAML 校验、解密后重复标签拒绝、未关联密文拒绝与恢复、主配置自定义名称、同名文件迁移及重复写入、隐私配置重载。
- 双核心实际运行用例 `TestEncryptedCustomConfigStartsAndReloadsBothCores` 的 Xray、sing-box × JSON、YAML 四组场景通过；每组验证加密的 `config.yml`、启动、两次重载和每次运行后的本地 TCP 数据收发。
- 正式来源：`0525180ef59c1856f7412a9f93e7d7c251dd0ac8`，Tag 为 `v2.28.1`。[发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/40735627751) 的完整竞态、兼容模块、Mihomo、安装器和四组原生防火墙检查通过，Linux amd64/arm64 的程序、兼容入口、管理工具均构建成功；构建信息与下载附件一致，`CGO_ENABLED=0`、`vcs.modified=false`，核心固定来源已核对。
- 镜像为 `ghcr.io/p0me1oo/yz-agent:v2.28.1`，完整提交标签及 `latest` 指向同一 manifest：`sha256:27b441355a7c807d626d57987554a6be3f3e5dff9e27f419d5e2f929cd34f7fd`。两个架构的 OCI revision 与上述来源一致，可匿名获取。
- 12 份原始附件已下载并核对 SHA-256、GitHub 摘要及大小，amd64 程序实际版本和来源已核对。Agent SHA-256：amd64 `81241a7a839f677ed3ec0639d6704fc654295058fd8e9651a7efdba79eb774da`，arm64 `0fcf80b63c1cf71360da85c78224d01f090fafec3a23453eaa7264b14ab63f9c`。完整记录见 [verification.json](https://github.com/P0me1oo/YZ-Agent/releases/download/v2.28.1/verification.json) 和对应校验附件。
- 先更新配套面板 `1.111.1`，再更新 Node。上一正式版本为 `v2.26.0` / `e1068a733bc5b03cc30e119f9db2202bc3689e93`；回退旧版须沿用受支持的维护流程，先转换加密数据。未连接或更新生产服务器。

## v2.28.0 跨节点许可与断联期限（2026-10-28，本地未发布）

- 基于 `dev` / `ed15db8bfdd1fbfef253ecbee87167830efe9d55` 及已有未提交修改，配套面板 `1.111.0`、管理端 `0.81.0`。保留已有隐私保护功能，不修改两个核心 fork 或固定依赖。
- 缓存有效许可供跨节点复用和空闲重连，只有面板重新核验才能续期；本地使用单调时钟并扣除响应耗时，最长一小时。新连接、重试和重启不增加期限，到期或已知撤销时独立发起连接关闭；慢关闭不拖住其他连接。各账号申请独立，迟到空快照不删除新许可，详见[设备许可](docs/device-counting.md)。
- 新增 14 项顶层许可缓存、通信编码和双核心到期用例。Windows amd64 的设备管理及面板通信整包 `-race` 检查通过，覆盖本地复用、未知来源拒绝、固定期限、网络阻塞、慢关闭、撤销优先、权限移除、重启、响应乱序和独立申请。双核心、普通 WireGuard、服务及控制通道的原设备准入、真实关闭、配置快照、重载恢复专项通过，最终关闭逻辑的 WireGuard 与服务专项再次通过。
- 最终 Linux amd64 的 Xray、sing-box 设备替换和到期关闭专项通过，实际验证 TCP、UDP 连接关闭及计数释放。完整功能标签 `with_quic,with_utls,with_wireguard,with_gvisor,with_acme,with_clash_api` 构建通过，`CGO_ENABLED=0`、`-trimpath`。程序版本 `v2.28.0`，VCS revision 为上述基线，`vcs.modified=true`；本地程序内构建时间与提交标识为 `unknown`，不是正式发布附件。
- 固定依赖仍为 YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`。最终 Linux amd64 二进制 SHA256：`f2bfaddd2a203862db163cb854edeb6bb60881488e09080d9b776e9dfbbfa564`。源码校验值、Linux 日志和核验记录位于 `D:/codex-tmp/yz-device-lease-20261028/`。
- 未运行 Node 完整回归，未连接服务器，未提交、推送或发布。先更新面板，再更新全部涉及设备计数的 Node；旧组合不能视为已具备固定断联期限。

## v2.27.0 面板密钥与本地加密（2026-10-28，本地未发布）

- 基于 `dev` / `ed15db8bfdd1fbfef253ecbee87167830efe9d55` 及前一轮本地隐私保护修改，配套面板 `1.110.0`、管理端 `0.81.0`。新增按机器认证的文件密钥接口 v1，不修改两个核心、既有流量接口或计费格式。
- 保留永久停用日志；由面板派生每台机器的 AES-256-GCM 密钥，进程内保存，重启自动重新领取。按实例保护敏感配置、受管理证书和待上报状态；保留启动凭据和必要运维摘要，支持密钥轮换、重复迁移、并发修改保护、独立恢复、目录迁移与旧版回退。边界和面板密钥备份要求见[使用说明](docs/log-privacy.md)。
- Go `1.27.0` 的 Windows 本地配置、管理工具及加密专项通过。Linux amd64：文件保护 5 项、配置 45 项、管理工具 83 项、访问记录 5 项、运行日志队列 4 项、机器流量 14 项、证书 7 项、服务恢复与报告 23 项、机器协调 8 项、主程序 6 项、双核心启动与重载 8 项顶层用例通过，共 208 项；覆盖新进程领取密钥、面板故障隔离与恢复、旧备份恢复、凭据轮换、篡改拒绝及流量和重试编号保持。
- 机器地址回报原用例首次在 WSL 仅有 IPv4 的 localhost 映射下失败；只在隔离挂载命名空间中补齐 IPv6 映射后，原用例通过。未改动系统 hosts 或相关源码，未跳过或弱化测试。
- 安装器隐私检查覆盖标准输入、旧版本、改名程序降级，以及无法解密时保留当前程序并尝试重启；20 项自定义目录、72 项名称迁移和失败恢复、默认内核及安装器语法检查通过。隐私检查已纳入 CI 和 Makefile 测试入口。
- Linux amd64 完整标签 `with_quic,with_utls,with_wireguard,with_gvisor,with_acme,with_clash_api` 构建通过，`CGO_ENABLED=0`、`-trimpath`；版本为 `v2.27.0`。固定依赖仍为 YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`，VCS revision 为上述基线，`vcs.modified=true`。本地默认构建时间和程序内提交标识为 `unknown`，不是正式发布附件。
- 未执行完整协议、竞态或真实服务器回归；未提交、推送、发布或连接服务器。备份、日志和本地构建保存在 `D:/codex-tmp/yz-private-storage-20261028-083039/`。
## v2.26.1 隐私保护加固（2026-10-28，本地未发布）

- 基于 `dev` / `ed15db8bfdd1fbfef253ecbee87167830efe9d55`，配套本地面板 `1.109.1`、管理端 `0.80.1`；两个核心固定依赖及通信格式不变。原永久停用日志设置更名为“隐私保护模式”，已有策略及不可恢复行为继续沿用。
- 配置、凭据及安装记录保存前收紧权限为 `0600`，覆盖已有文件、绑定增删及配置迁移；保留符号链接维护方式。安装和失败恢复同步应用，默认安装目录保留 `0700`。新版配置生成凭据经标准输入传递，历史版本按能力探测保留旧参数方式。
- Go `1.27.0` / Linux amd64 的管理工具整包 82 项顶层测试通过，包括五类保存路径、重复调用、符号链接、文件写入错误、凭据输入错误及兼容能力探测。安装器凭据传递及历史版本兼容检查、默认内核检查、20 项目录场景、72 项名称迁移与恢复场景通过；安装器语法检查通过，新增凭据检查已纳入现有持续集成。
- Linux amd64 的完整功能标签构建通过：`with_quic,with_utls,with_wireguard,with_gvisor,with_acme,with_clash_api`，`CGO_ENABLED=0`、`-trimpath`。实际版本查询为 `v2.26.1`，安装凭据输入能力探测成功；实际解析仍为 YZ-sing-box `v1.15.1` 和 YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`。VCS revision 为基线 `ed15db8bfdd1fbfef253ecbee87167830efe9d55`，`vcs.modified=true`；构建时间及程序内提交标识仍为本地默认的 `unknown`，没有正式发布附件。
- 未运行协议、核心完整回归或真实服务器测试，未提交、推送或发布。备份、测试日志和本地构建位于 `D:/codex-tmp/yz-privacy-20261028-072922/`。保护范围及历史版本限制见[使用说明](docs/log-privacy.md)。

## v2.26.0 正式发布核验（2026-10-27）

- [Release v2.26.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.26.0) 已发布，固定来源 `e1068a733bc5b03cc30e119f9db2202bc3689e93`，[发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/40397699708) 全部通过。配套面板 `1.107.1` / `809728d9263b759c385047e6af174483bc3bb4db` 与管理端 `0.78.0`，两个核心固定依赖不变。
- Linux / Go `1.27.1` 完整竞态、底层兼容模块、Mihomo/WireGuard 与安装器检查通过，日志中有 45 条包级成功结果、1,721 条测试及子测试通过记录；6 条跳过单独保留，原生防火墙相关路径由同时通过的 UFW/firewalld × nftables/iptables 四组隔离检查覆盖，没有删除、弱化用例或关闭竞态。
- 12 份正式附件均已匿名下载，SHA256SUMS 的 11 项全部匹配；旧名称附件与 Agent 对应程序字节一致。四份程序的实际 ELF、目标架构、嵌入完整来源、`CGO_ENABLED=0`、`-trimpath=true` 与 `vcs.modified=false` 已核对，amd64 Agent 和管理工具在本机 WSL 实际执行版本查询，显示正确版本与固定提交。
- Agent SHA-256：amd64 `b8c962e3116b8194756fe7de6ee89a7c8c8ca5a372eb7609d434a631ab9cfdfd`；arm64 `d80aec305201d9fd92fc6f28c71e7ba067a91b463d02d3685b295f54201eb77f`。实际模块仍为 YZ-sing-box `v1.15.1` 和 YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:e1068a733bc5b03cc30e119f9db2202bc3689e93`、`v2.26.0` 与 `latest` 均为 `sha256:7811f4e652e9aa504728d0be3fec2b7117f4eb59635cb4eb60f9e5994cb92468`。`linux/amd64`、`linux/arm64` 清单与 OCI 来源已匿名核对，发布工作流在更新别名前实际执行两个架构的版本查询。
- 上一版 `v2.25.0` / `sha256:d11e20ad860fdfc25cfc17e04fc312cb315937d4a53ead8cf4b489bd069bceea` 已核对可获取，但旧 Agent 不支持停用策略，开启后不应回退旧 Agent 来保持静默。先更新面板，再升级 Agent；没有连接或更新生产服务器。

以下保留开发与发布准备记录，正式来源和产物以上方核验为准。后补文档复用既有结果，不重复完整回归。

## v2.26.0 永久停用运行日志（2026-10-27，本地未发布）

- 基于 `dev` / `6cbf897b869ff106fbf574080cbe0c4b8012045e`，配套面板 `1.107.1`、管理端 `0.78.0`，按机器接收不可恢复的运行日志停用策略。启动和重载先保持静默，已停用策略不会被本地日志级别或迟到响应覆盖。
- Agent、节点、两个核心及运行日志上报统一关闭；同进程身份共享出口，任一身份停用即统一静默。两个核心固定依赖、认证、计费、访问记录和状态上报不变，独立面板入口沿用 `panel.url`。
- 日志、面板客户端、日志队列、配置与管理工具整包检查通过；双核心日志出口、动态停用、主进程身份匹配、用户更新和恢复专项通过。Linux amd64 完整功能标签构建及本机 WSL 版本查询通过，实际核心依赖仍为 YZ-sing-box `v1.15.1` 与 YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`，没有修改核心源码。
- 用户已要求正式发布；固定来源后的 Linux 完整竞态、Mihomo、四组原生防火墙和双架构构建由正式标签工作流执行，不重复运行已有局部检查。正式产物和镜像摘要在完成后补充，使用见[运行日志与连接地址](docs/log-privacy.md)。

## v2.25.0 正式发布核验（2026-10-25）

- [Release v2.25.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.25.0) 已发布，程序固定来源 `2fa409888f8b71247b44aefd47d2bd5435936292`。配套面板 `v1.106.2`、管理端 `0.77.0`，交付 TCP 前置池调度、实例级来源信任及 WireGuard 多前置对端；两个核心固定版本不变。
- [原标签流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/40203150423) 的完整竞态检查通过：42 条包级成功结果、1,687 条测试及子测试通过记录。5 条原生环境型跳过由同时通过的 UFW/firewalld × nftables/iptables 四组隔离检查覆盖。随后 Mihomo 步骤因运行器的 `sudo -E` 不再继承环境而失败，未发布该轮产物。
- 工作流提交 `bc06b0661ef726162a6658fbf40de2cba821d6bd` 显式传入 Mihomo 路径，增加按固定源码和成功步骤核对的复用入口；16 项复用条件检查通过，拒绝错误来源、未完成或未通过的结果。[恢复流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/40204997998) 仍检出原 `v2.25.0`，复用上述成功结果，Mihomo/WireGuard 补测 4 条测试及子测试通过，安装器检查及全部构建发布任务通过。没有覆盖标签、修改程序源码或弱化必要测试。
- 12 份附件均已匿名实际下载，SHA256SUMS 的 11 项全部匹配。两个架构的 ELF、实际核心模块、VCS 完整来源、`CGO_ENABLED=0`、`-trimpath=true` 和 `vcs.modified=false` 已核对；旧名称附件与 Agent 字节一致，安装器与固定源码一致。amd64 Agent 和管理工具在本机 WSL 实际执行版本查询，确认 `v2.25.0`。
- Agent SHA-256：amd64 `c0bc605c128ecc92be0dccd4507f25d6b7bf9fd52de4dfbd35d55b03a7404a87`；arm64 `1e64160f6a3d3fb6b1033ef93e2df8defe57a31e29bbdeaa364ed03ae883ec26`。
- 不可变镜像 `ghcr.io/p0me1oo/yz-agent:2fa409888f8b71247b44aefd47d2bd5435936292`、`v2.25.0` 和 `latest` 均为 `sha256:d11e20ad860fdfc25cfc17e04fc312cb315937d4a53ead8cf4b489bd069bceea`，包含 `linux/amd64`、`linux/arm64`；两个平台的 OCI revision 和版本已匿名核对，工作流执行版本检查后才更新别名。
- 服务器由用户先更新面板，再执行 Agent 常规升级。回滚参考 `v2.24.2` / `ef041178889f75714bffff2d3e6fbce946992628`，镜像 digest `sha256:8aec645724ca477cd80692b69da5e94c9c5b930e2f8fd00a6828a169955f7b90`，两个架构已核对可获取。核验记录位于 `D:/codex-tmp/yz-release-20261025-11061/node/verification.json`。未连接或更新生产服务器。

## v2.25.0 发布准备（2026-10-25）

- 一并发布下方前置池与 WG 多对端修改，配套面板 `1.106.1`、管理端 `0.77.0`。核心固定为 YZ-sing-box `v1.15.1` 和 YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`，不修改核心仓库。
- 复用此前配置解析、双核心中转和本机 Linux 验证记录；固定正式标签工作流补齐 Go `1.27.1` 全功能竞态、Mihomo/WireGuard、原生防火墙四组隔离检查及双架构构建，再发布附件、镜像和 `latest`。不额外触发分支回归。
- 服务器更新由用户执行，先更新面板，再运行 Agent 常规升级。前一正式版本为 `v2.24.2`，作为本次回滚参考；正式来源和产物摘要在发布完成后记录。

## v2.25.0 前置负载均衡（2026-10-25，本地未发布）

- 配套面板 `1.105.0`、管理端 `0.76.0`。Node 负责 TCP 轮询、优先级备用和实例级可信来源，不依赖 DNS 返回顺序。
- 核心依赖保持 YZ-sing-box `v1.15.1`、YZ-Xray-core `v0.0.0-20261018151951-fb2f909b7987`，两个核心仓库未修改；无本地路径替换。WG 落地增加 Node 层多对端配置。
- 模型、面板配置解析、防火墙、核心公共逻辑、轮询与并发、空用户入口及配置更新专项通过。Windows 本地的真实 Reality/Vision 客户端经过两台前置和固定落地，SS/VLESS/WG 中转与两种核心混用的 12 个组合通过，覆盖 TCP、内层 UDP、离线切换和不重复计费。
- Windows 补充来源回归在分配端口时被系统保留范围阻断，改在本机 WSL/Linux 运行同一组来源接收、重载和实例隔离用例，通过且未跳过测试。Linux 固定落地组合发现旧系统 WG 地址校验拒绝池地址，已在 Node 层允许面板分配的独立主机地址；补充地址边界单测及 4 个原生 WG 双核心组合通过，SS/VLESS 另 8 个组合已通过。
- Go `1.27.0` / `CGO_ENABLED=0` / 完整功能标签构建 Linux amd64、arm64 通过，已核对 ELF 架构、实际核心替换、`-trimpath` 和 VCS 来源。来源为 `39d35e6f0c31e50fbedd1a13a1afc227834f0780` 加本地修改，`vcs.modified=true`，不是正式发布产物；amd64 在本机 WSL 成功执行版本查询。
- 本地 Agent SHA-256：amd64 `5e0c6b3a758ba7599ee5ecb5deeccd16c6410454e7c15edcaf7bffb4c7f65f32`，arm64 `57cb2404880f6b6268180cf8a79e3d7644919228747a8855bf8ebe2b0b672807`。核验记录保存在 `D:/codex-tmp/yz-balancer-20261025-09c0a942/node-builds.json`；Linux 来源与中转专项共 9 组、65 条测试及子测试通过记录，另有池地址边界单测通过。Windows 未配置 C 编译器，未完成竞态检查；未执行原生系统防火墙的特权操作。
- 新功能仅在本地开发，未创建 Tag 或 Release、未发布镜像、未连接服务器。配置与边界见[说明](docs/load-balancer.md)。

## v2.24.2 正式发布核验（2026-10-22）

- [Release v2.24.2](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.24.2) 已发布，固定来源 `ef041178889f75714bffff2d3e6fbce946992628`，[正式流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39677523640) 全部成功。发布两边此前已有修改：设备准入取消和首次状态/授权合并、运行日志与重启恢复、Xray 故障事件，以及独立 REALITY shortId 中转实验命令。该实验仍需显式启动，未接入正式面板节点配置和计费。
- 固定核心为 YZ-sing-box `v1.15.1` / `560816cb3343a9081eff758d988c7fbef767f92b`，官方基线保持 `v1.14.0` / `0b8995879f29a9b98ee027bc17b75e101445b238`；Xray 固定 YZ `v26.10.0` / `fb2f909b7987c651741e34798881657733161e30`，模块版本 `v0.0.0-20261018151951-fb2f909b7987` 不变。外部 Vision 客户端兼容副本随 Node 固定，核心内置服务端副本随核心固定，无本地核心路径替换。
- Go `1.27.1` / Linux 完整竞态回归、底层兼容模块、Mihomo/WireGuard 实际连接与安装器检查通过，共 43 条包级成功结果、1,669 条测试及子测试通过记录，无失败。完整流程中的 6 条环境型跳过单独保留，5 条原生防火墙测试另由 UFW/firewalld × nftables/iptables 四组隔离检查覆盖；没有关闭竞态或指针校验、删除或弱化用例。双核心正常连接、TCP/UDP、Vision、撤销恢复和错误路径随现有回归通过。
- Linux amd64、arm64 的 Agent、旧名称兼容程序、管理工具及 4 份构建信息均发布，12 份附件已匿名实际下载，SHA256SUMS 的 11 项全部匹配。两个架构的 ELF、Go 模块、VCS 完整来源、`CGO_ENABLED=0`、`-trimpath=true` 和 `vcs.modified=false` 已核对；amd64 Agent 和管理工具在本机 WSL 实际执行版本查询，确认 `v2.24.2` 与固定核心来源。
- Agent 程序 SHA-256：amd64 为 `8fcd739e0357b223bfe21fae722bb784e4d0a21872dcebdf9e099d8aaac5ea8f`，arm64 为 `6faa8285373775e51df7f97ed0c1683eefb39e5472df5642b1cd8b78f1f512f6`。旧名称 `xboard-node` 附件与各自 Agent 程序字节一致，安装器与固定提交一致。
- 不可变镜像 `ghcr.io/p0me1oo/yz-agent:ef041178889f75714bffff2d3e6fbce946992628`、版本别名 `v2.24.2` 和 `latest` 均为 `sha256:8aec645724ca477cd80692b69da5e94c9c5b930e2f8fd00a6828a169955f7b90`。`linux/amd64`、`linux/arm64` 清单、配置、OCI revision 和版本均匿名核对，发布流程实际执行两个架构镜像的版本查询后才更新别名。
- 配套面板 `1.104.5`、管理端 `0.75.1`，先由用户更新面板，再执行 Agent 常规升级；sing-box 已编入 Agent，无需单独安装。回滚参考 Agent `v2.22.1` / `130d020e9d6076ebfade89d872510a115a75339f`，镜像 digest `sha256:d879f5f618d3e9392b029d25855fafb2305a782cb17b1c18e149c19bf1c9a2bc`，上一版本附件和镜像已核对可获取。两个失败标签 `v2.24.0`、`v2.24.1` 保持原名，没有对应正式安装包。
- 核验与测试摘要保存在 `D:/codex-tmp/yz-release-panel-node-20261022-c05033a48076487a857e91002c76ec7b/node/verification.json`、`tests-summary.json`。发布后仅更新文档，不移动正式标签或重复已通过的产品检查；现有分支工作流尚未自动去重，不等待文档推送触发的重复 CI。未连接或更新生产服务器。

以下保留开发和发布准备时的状态，最终结果以上方正式记录为准。

## v2.24.2 双份 Vision 修复与核心配套（2026-10-22，发布准备）

- `v2.24.1` / `746e4ddad28d6ad60161b4619e413a5b46ea9981` 的[流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39670191859)再次通过四组原生防火墙检查，但实际双核心 Vision 用例揭示 sing-box 的 `third_party/sing-vmess/vless` 内置服务端副本同样触发指针校验。Windows 实际连接专项也复现该处，先前外部模块的构造及垃圾回收用例保持通过；没有把外部模块通过视为完整修复。
- 经用户明确授权，核心 `YZ-sing-box v1.15.1` 同步修复内置副本，Node 保留外部客户端模块的最小兼容补丁；这两个副本分别承担客户端和服务端路径。Xray 固定版本不变，两个失败 Node 标签不覆盖，没有发布失败来源的程序或镜像。
- Windows 本地修复核心的双核心 TCP/UDP、普通 VLESS/Vision、授权撤销与恢复专项通过，10.036 秒。正式 Node 依赖恢复为 `github.com/P0me1oo/YZ-sing-box v1.15.1`，固定核心来源 `560816cb3343a9081eff758d988c7fbef767f92b`；构建标识同步，不保留开发路径。

## v2.24.1 Vision 指针修复与发布准备（2026-10-22）

- `v2.24.0` / `9f282b97ee235217fa2e98743beff73ed0dacc9b` 的[正式流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39668074874)四组原生防火墙检查成功，完整竞态回归在 `TestRealityShortIDRelayRuntime/xray/xtls-rprx-vision` 触发 `sing-vmess/vless/vision.go:87` 指针校验崩溃；构建与发布任务未执行，没有 Release、安装包或正式镜像。保留失败标签记录，不覆盖原标签。
- 修复位于 Node 的 `compat/sing-vmess` 固定副本，基线为 `v0.2.8-0.20250909125414-3aed155119a1` / `3aed155119a174c9290a4099841049f0cb275e02`。只修改两个 TLS 注册与 Vision 初始化源码文件，直接保留对象指针并用 `unsafe.Add` 访问内部缓冲区；新增标准 TLS、uTLS Conn/UConn 和垃圾回收专项，CI 保留原竞态、指针校验及完整功能回归。来源和删除条件见[补丁说明](compat/sing-vmess/README.yz.md)。
- 两个核心 fork 的固定版本不变；仅增加上述底层模块的 Node 本地兼容替换，Docker 模块缓存阶段已包含该副本的模块文件。产品修订版本递增到 `v2.24.1`，一并包含前次发布全部内容，配套面板 `1.104.5` 和管理端 `0.75.1`。本次依赖解析有变化，最终完整回归与双架构构建重新按新固定来源执行。
- Windows / Go `1.27.0` 新增最小用例先复现原始 `checkptr` 崩溃，修复后的标准 TLS、uTLS Conn/UConn 与垃圾回收专项在竞态检查开启时通过。原始副本 33 份文件中仅上述 2 份源码有差异，其余 31 份及许可证保持字节一致；没有通过关闭校验、删除或跳过用例处理失败。

## v2.24.0 正式发布准备（2026-10-22）

- 本次按用户要求发布当前 `dev` 全部已开发内容，包括 `v2.23.0` 日志采集、Xray 故障事件、设备准入取消修复及首次状态与授权合并；保留已合入的独立 REALITY shortId 中转实验命令，不将其视为正式节点中转集成。配套面板 `1.104.5`、管理端 `0.75.1`，两个核心与固定模块依赖不变。
- 复用下方仍适用的本地专项、竞态、双架构构建与协议恢复结果。正式标签流程负责最终 Linux 完整竞态回归、Mihomo 互通、原生防火墙和双架构发布；本地已有成功结果不重复运行。现有工作流未实现自动去重，本次先仅推送正式标签，避免分支与标签对同一来源重复回归；发布后补充文档的分支流程不再重复等待。
- 正式来源、产物校验值、镜像摘要和最终流程结果在发布完成后补充；发布完成前不提供服务器更新命令。没有授权或执行生产服务器操作。

## v2.24.0 首次状态与授权合并补充（2026-10-22，本地未发布）

- 在下方取消修复基础上继续修改，配套面板开发版 `1.104.4` / `080f93474a532f64631c188f65292cc7f07f010b` 加未提交协议修改。Node 固定基线仍为 `dev` / `e42f2daad99b7cd640ef0a5808fd85ea7eea492f`，保留所有原有未提交内容；两个核心、`go.mod` 和 `go.sum` 未修改。
- 支持握手声明的单次完整状态与授权请求，各来源不等待周期同步锁；32 个账号并行、32 个同来源有效等待者与单个取消隔离通过。校验状态确认，迟到或无确认结果不放行；撤销后等待真实关闭，重试重新采样，跨账号关闭标记保留到周期同步。会话丢失关闭旧授权并清除续期基线，面板回滚后必须实际重新同步再走旧接口。
- Windows amd64 / Go `1.27.0` 设备协调与面板客户端整包、CGO 竞态检查及 `go vet` 通过，回滚并发覆盖的新增边界用例另作竞态检查通过。完整功能标签下 Xray、sing-box、普通 WireGuard、服务及控制面设备/授权/快照/重载专项通过；配置和用户应用失败后的 HTTP 恢复专项通过。未运行无关全库检查或实际 Clash、生产服务器链路。
- Linux amd64 与 arm64 本地构建通过，`CGO_ENABLED=0`、`-trimpath=true`、`vcs.revision=e42f2daad99b7cd640ef0a5808fd85ea7eea492f`、`vcs.modified=true`。实际模块解析仍为 `YZ-sing-box v1.15.0` 与 `YZ-Xray-core v0.0.0-20261018151951-fb2f909b7987`，无本地核心路径；产物在 `D:/codex-tmp/yz-device-admission-sync-20261022/`。amd64 SHA-256 为 `4ea178d83a2c252cb6e4bea418882f6b5b8f2dd994be4b6c9066ffeed5e31fdf`；arm64 为 `0cb15c6113d3fe347e4a57fed35f90e425bc2419248a2579526a3517ed3015ce`。
- amd64 在本机 WSL 实际执行版本查询，输出 `v2.24.0` 与原固定核心模块；手工构建没有注入显示提交或时间，输出 `commit unknown` / `built unknown`，嵌入 VCS revision 已单独核对。arm64 只完成交叉构建与 ELF/模块检查，未原生运行。没有正式 Tag、Release、附件或镜像。

## v2.24.0 设备准入取消修复（2026-10-21，本地未发布）

- 来源为 `dev` / `e42f2daad99b7cd640ef0a5808fd85ea7eea492f` 加本地修改，保留已有日志与 Xray 故障上报开发改动；沿用现有面板接口与两个固定核心依赖，没有正式 Tag 或发布附件。
- 同步和握手排队支持取消；同一来源共享申请不再依赖首个连接的取消状态。连接等待最多 8 秒，全部等待者退出后取消共享任务，迟到授权不恢复旧连接。有效等待者在唤醒前保留独立引用，取消与停止归还未领取授权。详细行为见[设备计数](docs/device-counting.md)。
- Windows amd64、Go `1.27.0` 下设备协调整包、并发竞态检查及 `go vet` 通过；覆盖首个/跟随连接取消、32 个有效并发连接、同步阻塞超时、已有授权复用、全部取消后迟到响应和恢复、设备业务拒绝、重复停止与新实例恢复。面板客户端整包通过，原设备撤销、会话丢失、关闭确认和续期测试保留并通过。
- 完整功能标签下的 Xray、sing-box、普通 WireGuard 与节点服务相关专项通过，范围为设备替换/关闭确认、准入拒绝和失败回收、快照续期；没有运行无关数据库或全库回归。Linux amd64／arm64 构建通过，`CGO_ENABLED=0`、`-trimpath=true`、`vcs.revision=e42f2daad99b7cd640ef0a5808fd85ea7eea492f`、`vcs.modified=true`，产物实际解析到原固定核心依赖。
- 本地验证产物在 `D:/codex-tmp/yz-device-cancellation-fix-20261021/`；amd64 SHA-256 为 `45ac7f4d77d9178fbae481015fb0d1e816f31b95acbaed93f370c3a21a6716e1`，arm64 为 `868166df223d37b22060c95f024a706e443d9a86af1a18ac7218115ad38a1e96`。这些包含当前工作区未提交开发内容，不能只检出上述提交复现，不是正式更新附件。
- amd64 产物在本机 WSL 实际运行版本命令，输出 `v2.24.0` 与上述来源提交；arm64 只核对构建和 ELF 架构，没有原生运行。手工验证构建没有写入构建时间，显示 `built unknown`，不作为正式发布标识。
- 面板或访问链路慢响应仍可能使首次连接失败；本次未修改面板或服务器，不能把 Node 取消修复视为线上超时已全部解决。正式源码需提交、发布后才能进入服务器更新。

## v2.24.0 Xray 核心故障事件（2026-10-21，本地未发布）

- 配套面板 `1.104.0`、管理端 `0.75.0`，基于 `dev` / `337cae26fb4bd41f5331e0a44e39947c5dbdb588` 加本地修改，包含已有日志采集改动。没有正式标签或发布附件，两个核心及固定依赖不变。
- Xray 生命周期失败及已应用实例意外停止上报明确事件；同一未恢复故障只登记一次，成功应用后重新允许。核心状态核对实际实例；删除最后一个用户导致的正常停止不告警，sing-box 不生成 Xray 事件。事件复用固定日志批次落盘与重试，旧面板未声明事件能力时省略标记且不改写本地批次。整个进程被强制终止不能保证上报，范围见[Telegram Bot](../YZboard/docs/telegram-bot.md)。
- `internal/agentlog`、`internal/panel`、`internal/service`、`internal/kernel/xray` 包测试通过，覆盖故障、重复调用、配置修正、正常停止、实际实例状态、旧面板降级与批次恢复。增加最后用户停止排除后，相关 `TestXrayCrash` 和普通节点／落地节点停止专项通过。
- `internal/controlplane`、`internal/machine`、`cmd/yz-agent` 包测试通过。扩大检查执行 `go test -mod=readonly ./internal/controlplane ./internal/machine ./cmd/yz-agent ./internal/kernel/singbox -count=1 -timeout=120s` 时，sing-box Windows 整包在连接清理路径超时；本次未修改 sing-box，未将该结果描述为通过，也未扩大排查。
- Linux amd64／arm64 正式功能标签构建通过，Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、`vcs.revision=337cae26fb4bd41f5331e0a44e39947c5dbdb588`、`vcs.modified=true`；amd64 在本机 WSL 实际输出 `v2.24.0`。解析到 `YZ-sing-box@v1.15.0` 和 `YZ-Xray-core@v0.0.0-20261018151951-fb2f909b7987`，没有本地核心替换。
- 本地验证产物位于 `D:/codex-tmp/yz-xray-crash-20261021/`，amd64 SHA-256 为 `6f574e49c8f7100af169cddc84ff12a8ea94223d0b1ce7adf73c2cb1b3a6ef8b`，arm64 为 `bf5be0582c3c6eeae52857430bf54dba65cd465fcce386d1ba123e274574fe53`。这些不是正式安装包；没有真实服务器或 Telegram 联调。
- sing-box 共享日志专项 `go test -mod=readonly ./internal/kernel/singbox -run 'TestRuntimeLog' -count=1 -timeout=60s` 通过，不代替上述整包超时结果。失败测试遗留目录核对没有文件，递归删除仍被自动审批以 `blocked by policy` 拒绝，空目录保留在本次临时目录中。

## v2.24.0 REALITY shortId 中转实验（未发布）

- 初始实验分支 `feat/reality-shortid-relay`，基线 `c7d1fed7582578fad82851449c9a77e4d42daaf1`；独立工作树 `D:/codex-workspaces/yz-agent-reality-relay`。原型以 `v2.23.0` 完成以下历史验证；修复后纳入 `v2.24.0` 开发主线，沿用主线已有日志及故障上报改动，不修改面板、管理前端或两个核心及其固定依赖。
- 新入口通过 Agent 的 `experiment reality-relay` 子命令显式启动，校验 ClientHello 的 REALITY 认证字段，按 shortId 选落地，原样转送握手与后续 TCP。用户授权和计费仍须由落地处理；现阶段没有正式面板配置下发、用户计费归属或原始来源地址透传。配置及测试范围见 [实验说明](docs/reality-shortid-relay.md)。
- 本轮审查修复接收连接资源不足退出、失败重载不恢复、私钥命名管道阻塞和旧防火墙看护误删下一轮规则。Go `1.27.0` 下 Windows 重载、认证和转发专项通过；本机 WSL 的 11 项中转测试通过，资源故障在独立子进程内验证存量连接及新连接恢复。Windows 与 WSL 的 8 项 Python 测试通过，防火墙调用使用模拟命令，没有操作系统规则。以下性能与竞态结果属于原型历史记录，不代表本轮重新执行。
- Go `1.27.0` 下，Windows 的解析、认证、配置、转发和命令行专项及竞态检查通过；模糊测试累计执行 58,962 次，没有发现崩溃。静态检查通过。Linux WSL 同一模块专项通过，覆盖混合与传统握手、时间窗口、双向完整数据、半关闭、重载失败/重复/恢复、连接撤销、密钥轮换和容量恢复。
- Linux `strace` 对照中，auto 组实际发生 11 次 splice 调用，包含一次正常 EAGAIN 等待重试，双向数据校验及测试退出成功；buffered 组没有 splice 调用。详细调用记录确认载荷从 TCP 套接字经内核管道转到另一套接字；记录只包含 splice 参数，不包含握手载荷或私钥。
- 本机 32 MiB 原始 TCP 回显对照仅执行一轮：auto 为 145.90 MB/s、buffered 为 135.34 MB/s。客户端、前置和回显端在同一进程，样本不足且未测试真实跨机 Reality 吞吐；这些数值只说明本地对照工具可用，不能转换为生产提速比例或与旧链式方案的性能结论。
- Windows 与 Linux WSL 的双核心真实客户端专项均通过：Xray/sing-box 落地、普通 VLESS/Vision、同端口及同 SNI 下的双 shortId 线路、TCP/UDP、用户撤销/保留线路/恢复；Xray 客户端另验证传统和混合 REALITY 握手。删除 Xray 最后一名用户后，按现有生命周期通过 Reload 恢复监听；没有修改或放宽原授权逻辑。
- Linux `amd64`、`arm64` 完整功能构建通过，均为 Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`，两个核心实际模块替换与既有固定依赖一致。ELF 与目标架构已核对；amd64 的版本在 Linux 实际运行确认，arm64 只完成构建及产物检查，未执行原生运行测试。
- 历史原型程序保留基线 VCS revision `c7d1fed7582578fad82851449c9a77e4d42daaf1`，`vcs.modified=true`；当时新增功能尚未提交，不能只 checkout 基线提交来复现。原型源码校验清单、构建元数据与无敏感信息的核验记录位于 `D:/codex-tmp/yz-reality-relay-20261020/`。amd64 SHA-256 为 `05467edeac7b0f7d67a596209ba5f39e457681c4defff44b557a38cdce45be48`；arm64 为 `960c6805a93d02beace5f98c2938e0f2a506c2f08394b668a4f16f3d997e2ef0`。
- 本次不创建正式 Tag、Release 或镜像。经用户授权，真实三机性能对照已完成，见 [实测报告](docs/reality-relay-performance-20261021.md)：最终五组各交错三次，新 splice 没有稳定速度领先，前置 CPU 少于 buffered 和旧链式方案，Realm 的前置 CPU、内存及短连接耗时更低。三台服务器的测试进程、临时配置、身份和隔离目录已删除，两条另行授权的限定来源临时防火墙规则已撤销。仅本地保留程序、源码清单及脱敏测量记录；不因本次性能结果正式集成。
- [Elise SS2022 落地补测](docs/elise-ss2022-performance-20261021.md) 已完成：保持同一 Go 前置和客户端，将 HTTPS 目标拆为独立进程，两种落地各交错三次。相同 2GiB 大载荷下，Elise 落地 CPU 中位数 9.52 秒，sing-box 6.17 秒；峰值常驻内存 8.3/40.4MiB。36 项、1596 个请求全部成功，三机测试资源及临时规则已清理；不将此结果解释为 Rust 前置或完整 Rust 链路收益。

## v2.23.0 日志管理（2026-10-21，本地未发布）

- 配套面板 `1.103.0`、管理端 `0.74.0`。新面板提供日志采集握手与认证接收接口，旧面板不启用新上报，独立运行不采集。
- 基于 `337cae26fb4bd41f5331e0a44e39947c5dbdb588` 开发，含未提交修改，无正式标签或安装包。sing-box 与 Xray 固定依赖保持原值，无核心源码修改。
- 运行日志缓存、限制批次恢复、带宽采样与多身份 Xray 限制见[日志管理](docs/log-management.md)。正式使用先更新面板，再更新 Agent。
- 日志队列、限速器、面板客户端、控制通道、节点服务、机器调度和启动入口相关包测试通过；两个核心的日志、带宽和连接统计相关专项通过。没有真实服务器联调。

## v2.22.1 来源过滤依赖准备正式发布（2026-10-20）

- 基线 `dev` / `c7d1fed7582578fad82851449c9a77e4d42daaf1`，沿用面板 `1.101.0`、管理端 `0.72.0` 和现有接口；两个核心及固定模块依赖不变。
- 新建自动来源后端优先 nftables，包括 UFW 环境；Linux root 主机仅为托管来源限制按需补装工具。显式后端和已有归属保持原后端，普通端口放行不安装工具。安装失败不绕过来源过滤，细节见[来源限制](docs/source-policy.md)。
- Linux amd64 的 `internal/firewall`、`internal/service`、`internal/agentcli`、`cmd/yz-agent` 定向测试通过，防火墙 `go vet` 通过。软件包管理器调用使用模拟命令验证，覆盖四种包管理器、按需安装、重复调用、12 个并发请求、安装失败退避及恢复、权限拒绝、取消和安装后命令检查；没有在服务器运行包管理器。
- 在私有挂载、PID 和网络空间内，以本次编译的测试程序及临时覆盖层验证 UFW 自动选择 nftables；双栈 TCP/UDP 黑白名单、重复调用、外部规则保留、重载及规则损坏恢复、异常退出清理通过。测试前核对程序内容，不覆盖原测试环境中的程序或配置。
- Linux amd64/arm64 完整功能标签构建通过，Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`；来源为上述基线加本地修改，`vcs.modified=true`，固定核心实际解析不变。amd64 程序实际运行版本为 `v2.22.1`。本地验证产物的 amd64 SHA-256 为 `2c08d0120856bf52e491ab373904972b81d64fb9afe3eac50851e745d43dccfc`，arm64 为 `574da30566b8030a5dd6d78b188098207c126789609f95d68c23127440253d13`；这些是开发验证产物，不是正式发布附件。
- 正式来源 `130d020e9d6076ebfade89d872510a115a75339f`，Tag、[Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.22.1) 与最新正式版均为 `v2.22.1`，发布于 `2026-10-20T14:28:20Z`。[标签发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39436345445) 的 9 个任务全部通过，包含完整竞态回归、兼容模块、Mihomo 互通、安装器、四组原生防火墙、双架构构建和镜像实际运行版本。重复的分支流程已取消，没有再次运行同一来源的完整回归。
- 12 个正式附件已实际下载，11 项 SHA256SUMS 与 GitHub 摘要及大小一致；安装器与固定来源逐字节相同，旧名称程序与同架构 yz-agent 相同。实际 ELF 架构、Go `1.27.1`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision、`vcs.modified=false` 及两个固定核心已核验；amd64 Agent 和管理工具实际运行版本正确。正式 amd64 程序 SHA-256 为 `4f0c28c7317ebe564cee6b3af6a7acd4d3d787f5b2b8c50706dffb7d81a7c577`，arm64 为 `5271a530acc785780197707c3f6cc51865322d896ce1a0b83ff7392668fa9aad`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.22.1`、完整来源提交标签和 `latest` 均指向 `sha256:d879f5f618d3e9392b029d25855fafb2305a782cb17b1c18e149c19bf1c9a2bc`。匿名访问、`linux/amd64` 和 `linux/arm64` 的 OCI revision、版本及架构正确；CI 已实际运行两个平台镜像确认版本。
- 上一正式版为 `v2.22.0`，来源 `a9a2470d08e8694ca5a0b9a1d4f59a064c15169a`，镜像 digest `sha256:c47f267556d1af68cb485d4f2f144cdba5f70209bc3007196f894409e5581dba`。本次沿用现有配套面板，核心无需另行更新；从更早版本升级仍按 `v2.22.0` 的面板、防火墙开关与状态清理要求执行。工具安装不替代网络管理权限，软件包命令验证使用模拟测试。
- 发布附件、核验脚本与无凭据报告位于 `D:/codex-tmp/yz-agent-release-2.22.1-20261020/`；没有连接或操作服务器。

## v2.22.0 节点防火墙接管与退出正式发布（2026-10-20）

- 开发基线 `dev` / `6762eb8e1f3320ac691351b3021315360e13ff06`，配套面板 `1.101.0`、管理端 `0.72.0`；合并此前未发布修改，不修改两个核心或固定依赖。
- 正式来源 `a9a2470d08e8694ca5a0b9a1d4f59a064c15169a`，Tag、[Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.22.0) 与最新正式版均为 `v2.22.0`。[发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39371261877) 的 9 个任务全部通过，包含完整竞态回归、兼容模块、Mihomo 互通、安装器、四组原生防火墙、双架构构建及镜像实际运行版本。
- 12 个附件已实际下载，11 项 SHA256SUMS 与 GitHub 摘要和大小一致；安装器与固定来源逐字节相同，旧名称程序与同架构 yz-agent 相同。实际 ELF 架构、Go `1.27.1`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision、`vcs.modified=false` 和两个固定核心均已核验；amd64 的 Agent 与管理工具实际运行版本正确。amd64 程序 SHA-256 为 `1c27ad045f996b14a32592d254d33a7099e1039f22e08a39d07c64f73441efc6`，arm64 为 `a34fb5e523bcab55877d7f5652142f8c0abbf2be945e7245b8b8620cd71765de`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.22.0`、完整来源提交标签和 `latest` 均指向 `sha256:c47f267556d1af68cb485d4f2f144cdba5f70209bc3007196f894409e5581dba`。匿名访问、`linux/amd64` 和 `linux/arm64` 的 OCI revision、版本及架构正确；CI 已分别实际运行两个平台镜像确认版本。
- 上一正式版为 `v2.20.0`，镜像 digest `sha256:ad04152f83139093af76403c6d2f8b3c8e04344a815890a30ae8e645faba23c1`。升级先更新面板并检查来源名单，为特殊手工节点关闭自动管理，再更新 Agent；回退旧 Agent 前先正常停止新版并确认版本 4 托管状态清理完成。
- 新字段 `auto_firewall` 默认开启，明确关闭只撤回本节点的系统防火墙规则，核心来源名单保留。先核验来源过滤、确认核心监听，再接管端口；切换时停止旧监听，无法撤回时保持停止并重试，共用规则按引用保留。
- UFW 使用优先托管放行，firewalld 使用明确归属的优先级；原手工规则不删除或改写，关闭后恢复其作用。版本 4 记录接管优先级，旧状态继续识别，完全退出后恢复旧格式。旧面板缺少开关按开启处理，升级和回退按防火墙说明执行。
- Go `1.27.0` 本机 Windows 防火墙、模型及完整功能标签下的服务防火墙专项通过。Linux 防火墙整包 52 项通过，3 个原生入口由隔离验收单独执行；完整服务包通过，覆盖重复调用、来源保护先于监听、关闭恢复、共享引用、撤回失败重试、流量和重载不变量。
- 本机 WSL 的 UFW / firewalld × nftables / iptables 四组原生生命周期和来源策略均通过，实际验证 TCP/UDP 双栈、手工白名单与拒绝并存、面板新增白名单来源、关闭后恢复原规则、重开接管、重载和异常退出恢复。UFW 隔离环境中的 Xray 与 sing-box 实际 SOCKS5 监听均通过来源握手前过滤及开关恢复检查。
- 验证程序、正式下载附件和无凭据摘要位于 `D:/codex-tmp/yz-auto-firewall-20261020/`，私有网络和临时文件系统已释放，没有连接或操作服务器。正式验证与产物结果见上。

## v2.21.2 UFW 冲突漏检与节点注释（本地中间方案，已由 v2.22.0 替代）

- 基线 `dev` / `6762eb8e1f3320ac691351b3021315360e13ff06`，保留 `v2.21.1` 的来源过滤和 PROXY 开关行为；本次仅修改自动防火墙、相关回归及说明。已核对本地和远程固定标签，`v2.21.2` 未占用；没有创建标签。
- 手工限制按监听地址、地址族、协议和端口交集检查，补齐未注明协议及范围写法；固定监听的受限部分跳过自动放行，节点按手工策略继续运行。回收本实例会覆盖限制的旧放行，恢复中保留相邻非受限范围，不修改管理员白名单；来源过滤安装和核验失败仍停止受保护节点，端口跳跃冲突不绕过。
- UFW 注释增加排序去重的面板节点 ID；原实例及规则摘要保持，兼容旧注释、共享引用变化、重启及停用状态清理。没有有效节点 ID 时保留原格式，手工及其他实例规则不认领。
- 最终 Windows 防火墙整包回归和完整功能标签下的服务防火墙专项通过；Linux 普通回归 48 项通过，需要隔离环境的 3 个入口由原生验收分别触发。覆盖手工接管、旧合并范围拆分、相邻节点保留、重复同步和重启清理；格式及差异检查通过，未运行无关完整回归。
- 本机 WSL 隔离网络中的 UFW + nftables、UFW + iptables 均通过自动放行生命周期和来源过滤验收。真实 TCP/UDP 双栈验证手工白名单继续服务、其他来源被拒绝，手工允许的来源仍可被面板来源策略进一步拒绝；节点注释迁移、共享变化、重载和异常退出清理均通过。
- Linux amd64 完整功能标签构建及实际版本运行通过，版本 `v2.21.2`。Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision 为上述基线、`vcs.modified=true`；最终程序 SHA-256 为 `d190d9cf4cec0649fdc353393e66a617fb42dfa2d32f90d7ab18a87a2190dbd2`。两个固定核心实际解析不变，仅用于开发验证，未注入发布构建时间与来源展示字段。
- 验证程序和无敏感日志位于 `D:/codex-tmp/yz-ufw-20261020/`，原生实例在私有网络及临时文件系统中运行，退出后实例数据随之释放。无面板接口、数据库或核心依赖变更，未提交、推送、发布或操作服务器。

## v2.21.1 PROXY 接收开关统一（本地未发布）

- 基线 `dev` / `9337a9af93bf21179785bc912119aee2cbe69370`，配套面板 `1.100.1`、管理端 `0.71.1`；保留工作区系统防火墙来源过滤修改，不修改两个核心或固定依赖。
- 新旧配置统一为布尔开关：明确关闭优先于旧选项，未填写且没有旧接收选项默认关闭；旧接收选项为开启时恢复同样的全来源接收。前置名单增删只影响统计排除，不改变监听器信任范围。见 [接收说明](docs/proxy-protocol.md)。
- 使用正式固定依赖和完整功能标签运行 `go test -mod=readonly -count=1 -timeout 6m -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' -run 'Test.*(ProxyProtocol|DeviceIPExclude|DeviceFilter)' ./internal/model ./internal/kernel/... ./internal/service`，所有受影响测试包已输出通过。实连包含两核心 SS、SS2022 AES-128/AES-256、VLESS、Trojan 的 v1/v2 与普通连接，覆盖真实来源、协议头不计业务流量、重复重载、停止恢复、实例隔离、前置名单独立、旧布尔选项及面板内置中转。所有测试进程结束后 Go 工具长时间继续遍历本地缓存，核对无子进程后终止工具进程；外层命令因此退出码为 1，不能表述为整条命令正常退出。
- Linux amd64 完整功能标签构建通过，在本机 WSL 实际运行版本为 `v2.21.1`。Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision 为 `9337a9af93bf21179785bc912119aee2cbe69370`、`vcs.modified=true`；程序 SHA-256 为 `d7452f7dcf7177216b866e1cb1728ae386dac3d878c5cfb32dcab9d63816db45`，仅用于开发验证，未注入发布时的构建时间及来源展示字段。固定核心实际解析与原依赖一致，无依赖变更。
- 验证文件在 `D:/codex-tmp/yz-proxy-switch-20261019/`，尚未发布或操作服务器。

## v2.21.0 系统防火墙来源过滤（开发中，未发布）

- 开发基线 `dev` / `9337a9af93bf21179785bc912119aee2cbe69370`；沿用面板 `1.99.0`、管理端 `0.70.0` 的名单和接口，无数据库、协议字段或核心依赖变更。
- 固定监听端口在启动前安装并回读核验来源过滤。UFW 环境复用系统 iptables/ip6tables 与 ipset，另支持独立 nftables；自动选择、显式后端、归属恢复与精确清理见 [来源限制](docs/source-policy.md)。来源过滤不可用时停止对应节点，落地不再豁免；运行检测失败后停止，环境恢复后重新核验再启动。
- 模式、名单和受保护运行配置变更先停止旧监听，再重新安装规则并启动；已有连接会中断。核心检查继续保留，PROXY、动态 SOCKS UDP、容器及 REALITY 行为边界见同一说明。
- Linux 原生测试中，UFW + nftables、UFW + iptables、firewalld + nftables、firewalld + iptables 四种组合均通过，覆盖双栈 TCP/UDP、名单更新、重复应用、手工规则保留、服务重载、规则损坏恢复与异常退出清理。双核心 SOCKS5 实测中，名单外来源在 TCP/SOCKS5 握手前无响应，名单内来源可完成认证协商；白名单、黑名单和重复重载均通过。
- 来源防火墙、配置、服务和 Xray 相关 Go 测试通过。Linux amd64/arm64 完整功能标签构建通过，Go 1.27.0、CGO_ENABLED=0、-trimpath=true，固定核心模块解析正确；构建来源为 `9337a9af93bf21179785bc912119aee2cbe69370` 加未提交修改，`vcs.modified=true`，仅用于开发验证。amd64 SHA256 `B039C4FE502B3ACD936895189E27E229EA66D23C253B11CDF1B07FA012F00457`；arm64 SHA256 `69543E7D2BA567FBB93F74B6EE17376FA6DBF055C028A742EB358CE67B128CFF`。
- Xray 已将已有的 SOCKS、HTTP 入站加入协议能力列表，使运行校验允许启动这些已实现的入站。以上均为本地验证；尚未发布或操作服务器。

## v2.20.0 来源 IP 黑白名单正式发布核验（2026-10-19）

- 开发基线 dev / dc32a5ea66d3a42d2e325a9cec48d9fcea74c961；配套面板 1.99.0、管理端 0.70.0。复用两种核心和普通 WG 的来源集合，仅改变 Node 的名单校验、集合生成及地区库使用条件。
- 兼容旧大陆屏蔽策略；白名单生成允许地址的 IPv4/IPv6 补集，黑名单合并具体屏蔽地址和大陆集合，地区例外不覆盖显式黑名单。名单内放行仍执行原认证、权限和路由，不自动变为直连。
- 手动名单不读取或刷新大陆库；保留地区库首次失败保护、刷新失败保留和恢复逻辑。固定核心依赖及通信、状态报告格式沿用；新策略字段详见 docs/source-policy.md。
- 本地 Go 1.27.0 的来源策略、配置转换、运行服务、两种核心来源规则与实连专项通过；覆盖 TCP、UDP、重复重载、恢复、PROXY 来源和普通 WG 黑白名单。Linux amd64 目标构建通过，固定核心模块正确；本地构建标记 vcs.modified=true，仅用于开发验证。正式发布的完整回归、双架构构建及产物核验均通过，正式来源与摘要见下列记录。未操作服务器。

- 正式来源 92776219d6a40f5e42c3256368e7a318a781f767，固定 Tag 与 [Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.20.0) 均为 v2.20.0，GitHub 最新正式版已指向本版本。[发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39215379906) 的 9 个任务全部通过，覆盖完整竞态回归、兼容模块、Mihomo 互通、安装器、四组原生防火墙、双架构构建、镜像实际运行版本和 Release。
- 12 个附件全部实际下载，11 项 SHA256SUMS 与 GitHub 摘要、大小一致；安装器与固定源码逐字节一致，历史程序附件与同架构 yz-agent 相同。实际 ELF 架构、Go 1.27.1、CGO_ENABLED=0、-trimpath=true、来源 revision、vcs.modified=false 及固定核心模块均已核对。amd64 程序 SHA-256 为 f93a4f9112a0e743afca3427cf20611e76a8875e8920b5389f4e7c1390873621，arm64 为 d78f79d442dc18bbc4488531ed185ddc845489d1ca15570e944cca8e928b59a5。
- 镜像 ghcr.io/p0me1oo/yz-agent:v2.20.0、完整提交标签和 latest 均为 sha256:ad04152f83139093af76403c6d2f8b3c8e04344a815890a30ae8e645faba23c1；两个架构的清单、配置、来源和版本已匿名获取核对，CI 已实际运行两种架构镜像。下载的 amd64 Agent 与迁移 CLI 也在本机 WSL 实际运行版本命令，输出 v2.20.0 与固定来源。
- 两个核心保持不变：sing-box 固定 YZ fork v1.15.0 / 9dbebd69f3a7634b97d44a0948d86b3965cd6cb6，上游提交 0b8995879f29a9b98ee027bc17b75e101445b238；Xray 固定 YZ fork v26.10.0 / fb2f909b7987c651741e34798881657733161e30，上游 v26.10.17 / 92ccc939aaf4f8965f369cf0b142e005aeaa11d5。
- 安装器已匿名下载，SHA-256 为 d54efc94d08a7a8d62636f425aedb096a9fb2c292f7833e5686591d91eef273f。上一版 v2.19.3 镜像 sha256:10befcdbca3ff19f9a9dd1acca4e70d381721051867be41f314bb93c32872050 及两个架构仍可匿名获取。回退旧面板或旧 Agent 前先关闭来源限制。未操作服务器；完整核验记录位于 D:/codex-tmp/yz-source-policy-20261019/，发布后文档提交不移动正式标签。

## v2.19.3 防火墙命令超时与安装恢复修复（2026-10-19）

- 基线 `dev` / `ac6865f0d29b4a16b4a67df72405195120e908b8`。仅修改防火墙外部命令收尾和安装器健康检查；面板继续沿用 `1.93.0`、管理端 `0.65.0`，两个内嵌核心及固定依赖不变。
- Linux 下防火墙命令使用独立进程组，超时或输出收尾失败时清理本命令及其子进程；命令仍为 5 秒上限，输出收尾另限 1 秒。安装、升级和失败恢复共享 180 秒就绪等待，单次请求最多 2 秒、绕过代理，保留全部节点就绪判定与失败恢复。
- 新增回归覆盖输入输出、重复命令、失败内容脱敏、父上下文超时、取消时子进程继承输出、主进程提前退出、Linux 子进程清理，以及延迟启动、持续未就绪、请求超时、服务退出和关闭健康检查。正式验证和产物来源见下列记录；服务器更新由用户执行。
- 本地 Windows / Go `1.27.0` 的防火墙整包和升级命令整包通过；Linux amd64 测试程序在本地 WSL 环境运行通过，取消后的命令约 19 毫秒返回，确认子进程已停止，主进程提前退出的输出收尾约 1 秒返回。原生防火墙验收在此环境按既有隔离条件跳过，正式发布仍执行 CI 的四组独立后端检查。
- 本地 Linux 的安装器语法、健康检查、服务管理、默认核心、20 个安装目录场景、68 个名称迁移场景、两组未迁移目录恢复、两组防火墙清理恢复、升级版本和镜像回退检查通过。以上验证均在本地完成，验证文件位于 `D:/codex-tmp/yz-agent-v2.19.3-validation-20261019/`。
- 正式来源为 `054a65ff1d23ffd42fe904a6d3edd034b1086dad`，固定 Tag 与 [Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.19.3) 均为 `v2.19.3`，GitHub 最新正式版已指向本版本。[发布流程](https://github.com/P0me1oo/YZ-Agent/actions/runs/39148398242) 的九个任务全部通过，覆盖完整竞态回归、兼容模块、Mihomo 客户端互通、四组原生防火墙、安装器、双架构构建、镜像实际运行版本及 Release。
- 12 个附件全部实际下载，11 项 SHA256SUMS 与 GitHub 摘要、大小一致。安装器与固定提交一致，历史 xboard-node 附件与同架构 yz-agent 相同；实际 ELF 架构、Go `1.27.1`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision、`vcs.modified=false` 和两个固定核心模块均正确。amd64 程序 SHA-256 为 `95a2790137daab9a1e10ba2abc270f0fe2737f241b47d194db49ce3c8d222f8d`，arm64 为 `fc1ee1b82eaf282dc9d7331acf426c2e67cd07b838daab9da6d45111fec08a00`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.19.3`、完整提交标签和 `latest` 均为 `sha256:10befcdbca3ff19f9a9dd1acca4e70d381721051867be41f314bb93c32872050`；amd64 清单为 `sha256:6e289b809061ae464574dd7cb7a2e5449bd4b30ef6761caa5e057e26fcd44bb1`，arm64 为 `sha256:14d6ba526be4721f97858951d08b1cbeec9c32955e75b9dd2b7fd8beca938dbf`。匿名获取清单与配置后核对了两种架构、OCI 版本和完整来源；CI 已实际运行两种架构镜像。
- 下载后的 amd64 Agent 和迁移 CLI 均在本地 Linux 实际运行版本命令，输出 `v2.19.3` 与固定来源。`gh-proxy.org` 提供的本版本安装脚本已实际下载，SHA-256 与 Release 一致，为 `d54efc94d08a7a8d62636f425aedb096a9fb2c292f7833e5686591d91eef273f`。旧程序的升级命令仍内嵌旧安装器，本次失败恢复应先使用新版安装器的 `upgrade` 入口，保留原配置；之后继续使用日常升级命令。
- 上一正式版本 `v2.19.2` 镜像 `sha256:438c127d7dc617830cc9daa8ddcf34f79ef87adaa7ec662978d1fb29395c983d` 及其两个架构清单仍可匿名获取，可作回滚参考；安装失败仍按原流程恢复更新前的程序与配置。未更新或重启生产服务器，服务器实际升级后仍需核对版本、服务和节点运行状态。

## v2.19.2 Xray v26.10.17 正式发布核验（2026-10-19）

- Node 起点 `6cde54c3fef2a8749ad2b1067ca36bc250074036`；将 Xray 替换固定为 YZ-Xray-core `v26.10.0` / `fb2f909b7987c651741e34798881657733161e30`，Go 模块版本 `v0.0.0-20261018151951-fb2f909b7987`。该提交合并固定上游 `v26.10.17` / `92ccc939aaf4f8965f369cf0b142e005aeaa11d5`，已推送并可通过 Go 模块解析；不使用本地路径或移动分支。
- 面板沿用 `1.93.0`、管理端 `0.65.0`，通信、配置下发及状态报告格式不变。sing-box 继续固定 `v1.15.0`；实际验证覆盖 Xray 适配、双核心中转、流量累计、用户热更新、重载与恢复、服务报告和面板通信。
- 保留 YZ 核心兼容补丁，原因与删除条件见核心 `YZ_FORK.md`。原桥接模块已随上游删除，SS2022 时间和释放回归迁至原生包；版本输出同步标识新核心来源。下方本地联调记录属于开发阶段，正式验证和产物来源在发布完成后补记。
- 核心正式 [测试流程](https://github.com/P0me1oo/YZ-Xray-core/actions/runs/39140011457) 全部通过，包括 Linux、Windows、macOS 完整回归、格式、生成文件、SS2022/HY2 和 WG 竞态、REALITY 多客户端互通。本地使用固定依赖的版本专项已确认实际 Xray 为 `v26.10.17`、YZ fork 为 `v26.10.0`；Node 全仓发布回归和产物核验由本次正式 CI 完成。
- Node `v2.19.0` / `72e43501bd868553b64cc97ee53340eb7fa04185` 的 [CI](https://github.com/P0me1oo/YZ-Agent/actions/runs/39141240918) 全仓竞态回归与四组防火墙通过，但 Mihomo 客户端专项因测试夹具使用旧私钥类型而编译失败，未生成 Release 或镜像。`v2.19.1` 使用新密钥对象的字节导出接口修正测试，保留原断言；失败标签不移动。
- Node `v2.19.1` / `b22a125da76f741d80c912b0d61d34139af711af` 的 [CI](https://github.com/P0me1oo/YZ-Agent/actions/runs/39142896723) 全仓竞态回归和四组防火墙通过，独立 Mihomo 客户端首请求在转发初始化前遇到 EOF，未生成 Release 或镜像。`v2.19.2` 使用完整 TCP 代理收发确认客户端就绪，再执行原 TCP/UDP 出口检查；本地 Linux 实连通过。普通 Mihomo WG 客户端在 Xray 和 sing-box 两种核心下也通过。
- Node 固定发布来源为 `c34bae7e11597e3e642a6081d4884ce3c9dd2ecb`，正式 [Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.19.2) 与 Tag 均为 `v2.19.2`，GitHub 最新正式版已指向本版本。[CI](https://github.com/P0me1oo/YZ-Agent/actions/runs/39144230552) 的完整竞态回归、四组原生防火墙、Mihomo REALITY/WG 与双核心普通 WG 客户端、安装器、两架构构建、镜像运行版本和 Release 发布全部通过。
- 12 个 Release 附件全部实际下载核验，11 项 SHA256SUMS 与 GitHub 摘要、大小一致。安装器与固定源码一致，历史 xboard-node 附件与同架构 yz-agent 相同；实际 ELF 架构、Go `1.27.1`、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision、`vcs.modified=false`、随附构建信息及新 Xray 固定模块解析均正确。amd64 程序 SHA-256 为 `87481bf7d86ec66ee85439888340c6a1b91af81fbfa9b19c95903e3bf04706d3`，arm64 为 `7914f640630ef7f6b385fd3121a932e74d4ed4c9585eab53906e93735abb431b`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.19.2`、完整提交标签与 `latest` 均为 `sha256:438c127d7dc617830cc9daa8ddcf34f79ef87adaa7ec662978d1fb29395c983d`。amd64 清单为 `sha256:8c6f4b6e331cf660b3a27e5f3e53eecf0ea578424f54af3265b914c040898c8b`，arm64 为 `sha256:d8a87d4cb3fb0a455ddf65add193e6d8acb736a1717e57712b62c323e58682be`；两个架构全部镜像层已匿名下载校验，OCI 版本、完整来源与实际内嵌核心模块一致。
- 正式 CI 实际运行两个架构镜像，输出 Node `v2.19.2`、Xray 上游 `v26.10.17`、YZ fork `v26.10.0` 与固定来源；下载后的 amd64 Release 和镜像内程序也在本地 Linux 运行版本命令核对。服务器只需升级 Node，内嵌核心随之更新；回滚参考 `v2.18.0` / `sha256:b62fabbcb7047b1219334aaf9be1ae881a28177a483a592252131834cd4f7363`，两个架构清单仍可获取。
- 核心 `v26.10.0` 已完成独立 Release、64 个附件和镜像核验，详见核心 `YZ_FORK.md`。配套面板继续使用 `1.93.0`，不要求为本次核心升级另发面板版本。未连接或更新生产服务器；Node 核验文件位于 `D:/codex-tmp/yz-agent-v2.19.2-release-20261019/`，发布后文档提交不移动正式标签。

## v2.18.0 正式发布核验（2026-10-18）

- 发布范围为升级镜像自动选择和 SS2022 账户转换兼容调整，沿用面板 `1.93.0`、管理端 `0.65.0`。正式核心仍为 YZ-sing-box `v1.15.0` 和 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed`；下方 Xray 新核心联调不进入本次发布依赖。
- 核心来源核对：sing-box fork `9dbebd69f3a7634b97d44a0948d86b3965cd6cb6`，官方基线 `v1.14.0` / `0b8995879f29a9b98ee027bc17b75e101445b238`；Xray fork `77d29e684aed88a4dba02e9e51cd63b83d5a3d4b`，官方基线 `v26.9.9` / `52a412d9e2f5c2a5142b1b4e2ab3771dacb8b120`。
- 发布前复验：Windows / Go `1.27.0` 的升级命令整包测试通过；本地 Linux 安装器语法、镜像回退、版本检查、服务管理、默认核心、20 个安装目录场景、68 个名称迁移场景和两组恢复检查通过。
- 当前固定 Xray 核心的桥接包和原生 SS2022 包测试通过。Windows Xray 整包测试遇到 Hysteria2 UDP 端口绑定权限拒绝，不能记为通过；本次 SS2022 账户转换、静态与热更新密钥一致性、真实握手后的连接释放专项通过，Linux 协议回归仍由发布 CI 核对。
- 固定来源 `b4a8b396a8431799376a8bf50be95e737ef1505e`，正式标签与 [Release](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.18.0) 为 `v2.18.0`，GitHub 最新正式 Release 已指向本版本。正式 [CI](https://github.com/P0me1oo/YZ-Agent/actions/runs/39135988193) 全部通过：Linux 全仓与兼容模块竞态回归、四组原生防火墙、Mihomo WG 客户端、安装器检查、两架构构建与镜像运行版本检查。当前固定核心的桥接包检查继续保留，并增加原生 SS2022 包检查。
- 12 个附件已下载核验，11 项 SHA256SUMS、GitHub 摘要和大小全部一致；安装器与固定源码一致，历史 xboard-node 附件与同架构 yz-agent 相同。实际 ELF 架构、Go `1.27.1`、固定核心依赖、`CGO_ENABLED=0`、`-trimpath=true`、来源 revision、`vcs.modified=false` 与随附构建信息均正确。
- yz-agent amd64 SHA-256 为 `9c6f8e5875b799c2acca9997c2676ea0d24def0e054b9e9cc2bb17dbf5f9c7ae`，arm64 为 `b82781f4149123086024b869fd487a238bdc3b3edd137a9ea650fa67dde2d4ea`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.18.0`、完整提交标签与 `latest` 均为 `sha256:b62fabbcb7047b1219334aaf9be1ae881a28177a483a592252131834cd4f7363`。amd64 清单为 `sha256:305502e42cd2481454b1adac5818f311d0e61860e7340e4c1c574bae37a4de1d`，arm64 为 `sha256:0cfed2c2ef4c68e36b24beb9feed7e4a26dd665e61af588af7f7cbbe9c5da651`；两个架构全部镜像层均已匿名下载校验，OCI 版本、来源与镜像内程序实际构建信息一致。
- 下载后的 amd64 Release 程序及镜像内程序均已在本地 Linux 实际运行版本命令，输出 `v2.18.0` 与固定来源；两架构镜像运行版本由正式 CI 验证。
- 本次仅更新 Agent，配套面板版本沿用 `1.93.0`；回滚参考 `v2.17.0` / `929fb1627c160446c3139eb0022e705f561a89b5`，镜像摘要 `sha256:dac078de90a7c6bb33c48e044256ec267dc5d2ed5ec346386393debd937b9263`，两架构清单仍可匿名获取。未连接或更新生产服务器；核验文件位于 `D:/codex-tmp/yz-agent-v2.18.0-release-20261018/`。发布后文档提交不移动正式标签。

## Xray v26.10.17 同步联调（本地，正式依赖待固定）

- Node 起点为 `dev` / `929fb1627c160446c3139eb0022e705f561a89b5`，保留已有 `v2.18.0` 安装器与下载镜像修改。核心起点为 `c1af3aca4da4b0f4b8896ce7aa5da65352dd0909`；目标为 YZ-Xray-core 开发版本 `v26.10.0`，固定上游预发布 `v26.10.17` / `92ccc939aaf4f8965f369cf0b142e005aeaa11d5`。
- SS2022 用户通过核心的账户转换接口创建，兼容旧版 Base64 字符串和新版解码字节，静态配置与热更新继续使用同一密钥。连接释放回归走实际 SS2022 握手与入站转发，仍断言断开后连接数和来源归零；新核心联调在原生 SS2022 包检查补丁，当前正式固定核心仍保留桥接包检查。
- 临时模块文件仅用于联调，核心替换路径为 `../YZ-Xray-core`。正式 `go.mod` / `go.sum` 仍固定 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed` 和 YZ-sing-box `v1.15.0`；本地源码不自动进入正式 Node。
- 面板继续使用 `1.93.0` 的现有通信、配置和状态报告格式，无面板或 sing-box 源码变更。正式切换前需提交、推送核心，固定可获取的完整提交，再更新 Node 依赖及发布记录。
- Windows/amd64、Go `1.27.0`，启用完整功能标签 `with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api`：Xray 适配层、服务、面板通信、配置模型和机器管理五个包全部通过，覆盖实际 SS2022 握手后的连接与来源归零、配置、报告和恢复路径。
- 双核心包整包运行先后达到本地 10 分钟和项目原有 20 分钟总时限；20 分钟一轮有 130 个顶层测试通过，没有断言失败。随后用同一份源码单独运行末尾的 WG 中转、多落地流量及 Xray 连接保活三项，全部通过；按测试清单核对，两组结果合计覆盖全部 133 个顶层测试。包含 TCP/UDP、用户变更、重复重载、禁用与恢复、八种 WG 核心/入口组合、落地重启，以及健康连接闲置 65 秒。该结果属于分组验证，不将整包超时记为通过。
- 使用未改动的正式依赖，SS2022 用户密钥与静态配置一致性、账户转换及真实入站释放专项也通过，验证适配代码兼容当前固定核心。
- 核心本身的 96 个测试包、三轮 SS2022/WG/HY2/PROXY 竞态及 REALITY 多客户端互通通过。核心全量检查有两项外部 DNS/ECH 失败，未修改的官方 `v26.10.17` 同样复现，详见核心 `YZ_FORK.md`。本次未运行 Linux 全仓竞态、GitHub CI 或真实服务器测试。
- 完整功能标签下，Linux amd64、arm64 交叉构建通过。ELF 架构、Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、`multipathtcp=0`、来源 `929fb1627c160446c3139eb0022e705f561a89b5` 和 `vcs.modified=true` 均已核对；实际使用本地 YZ-Xray-core 与固定 YZ-sing-box `v1.15.0`。这些是未提交工作区的本地验证产物，不是正式发布包，也未进行 Linux 协议运行测试。
- 产物与校验记录保存在 `D:/codex-tmp/xray-v26.10.17-20261018/`；amd64 SHA-256 为 `5b8d04c6fd25de1a63d133ef9617497eeaf167e9658b00f978e220910d966756`，arm64 为 `3251f2c004a500e201b88a8f0e467e700ffc73455913b98207be1f136d7c93e6`。临时模块文件已移入该审计目录，普通构建继续使用原正式固定依赖；自动审批阻止了删除操作，格式检查副本与测试程序一并保留，日志中的测试标识已做脱敏。

## v2.18.0 升级镜像自动选择（本地未发布）

- 基线 `dev` / `929fb1627c160446c3139eb0022e705f561a89b5`，沿用面板 `1.93.0`、管理端 `0.65.0` 及现有固定核心依赖；本次不修改面板协议、核心配置或流量逻辑。
- GitHub 直连超时后，正式版本查询、SHA256SUMS 和程序附件均可经 `gh-proxy.org`、`ghfast.top`、`github.chenc.dev` 获取。并行检查实际版本信息、清单或程序前 4 KiB 并按耗时选源，程序探测不依赖清单；镜像失败时尝试下一源。所有来源都无法获取有效清单时，自动跳过校验并提示后继续，保留历史附件名和版本检查；哈希不匹配、条目缺失或本地写入失败仍停止。信任边界见 [README 升级说明](README.md)。jsDelivr 的标准 `/gh/` 路径仅用于仓库文件，不加入 Release 安装包源。
- Windows / Go `1.27.0` 的 `internal/agentcli` 整包测试通过；本地 Linux 的安装器语法、升级版本、镜像回退、服务管理器、默认内核、20 个安装目录场景、68 个名称迁移场景及两组恢复检查通过。Git Bash 的目录测试无法正确核对该环境的符号链接，已在本地 Linux 复验通过，未修改或跳过相关断言。
- 覆盖清单全源缺失后继续升级、直接探测程序、重复下载、历史附件名、有效清单哈希不匹配、清单写入失败及原程序保留。完整功能标签的 Linux amd64 构建通过，并在本地 Linux 实际运行版本命令确认 `v2.18.0`；ELF 架构、`CGO_ENABLED=0`、来源 revision 及固定核心解析正确。`vcs.modified=true`，仅为本地验证产物；文件 `D:/codex-tmp/yz-release-mirrors-20261018/yz-agent-linux-amd64`，SHA-256 `27b8b809d96a5b174b17fa4a676996c9a991800deadceb5eb0ee245434f99c32`，不作为正式发布来源。
- 尚未提交、推送、发布或更新服务器。未运行全仓回归、竞态检测或真实服务器安装测试。

## v2.17.0 仅计费代理流量（开发验证记录）

- 配套管理端交付来源为 `v0.65.0` / `d7cd46632c718d2e36aa946c4697d4f7d859237d`，资源随面板 `1.93.0` 集成发布。

- 开发基线 `dev` / `2b1b2133a12c064c402fdc1b96d81f0fa9326104`，配套面板 `1.93.0`、管理端 `0.65.0`。两个核心及正式固定依赖不变；代理累计复用面板现有状态，无新增迁移。
- 代理模式不调用网卡读取器，使用面板去重持久化的服务器原始上传加下载；两种来源独立保留。重启先确认面板，同周期滞后响应取较大累计，旧周期不会带回旧额度；超过 30 秒未获确认或本地写盘失败时保留管理连接并暂停代理。见[使用说明](docs/server-traffic-protection.md)。
- 完整功能标签下，计量状态机、面板接口、机器停服及恢复、服务报告与待确认批次专项通过。覆盖缺失网卡、单／双向切换、重启、状态文件丢失、重复响应、跨月、断线恢复、写盘失败与重试。
- Xray 流量生命周期、双核心重启后累计、立即停止、落地停服不回退直出及旧 Xray 排空实例关闭专项通过；测试使用本机回环连接。
- 完整功能标签的 Linux amd64 构建通过，产物 `D:/codex-tmp/yz-proxy-traffic-20261018/yz-agent-linux-amd64`，SHA-256 为 `3628fdd29030a8ab504bffaef5f5566a18c079a7e50950a7e92223cdbd2e5727`。构建信息为 `CGO_ENABLED=0`、`-trimpath=true`、revision `2b1b2133a12c064c402fdc1b96d81f0fa9326104`、`vcs.modified=true`；实际解析仍为 YZ-sing-box `v1.15.0` 和 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed`。仅用于本地核对，未构建 arm64 或将此文件作为正式发布来源。
- 未运行全仓回归、竞态检测或真实服务器联调，未提交、推送或发布。先更新面板和全部 Agent，再选择新模式；报告间隔内可能超出额度。

## v2.16.1 正式发布核验

- [Release v2.16.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.16.1) 已发布并核对为最新正式版，固定来源 `62aeb1282e23993ae2f7422764cd3e8ced77b7a0`；配套面板 `v1.92.0` / `529ba92f51eed92f429d24520abcb9b9f98c80b6`、管理端 `v0.64.0`。包含节点 PROXY 接收开关和访问记录实际出口归属。
- [正式 CI](https://github.com/P0me1oo/YZ-Agent/actions/runs/39101237609) 全部通过，包括 Linux 全仓竞态测试、核心兼容、双核心与中转、Mihomo、安装器、四组原生防火墙、双架构安装包和镜像实际版本检查。
- 12 个附件全部下载核验，11 项 SHA256SUMS 校验和、GitHub 摘要和大小一致；安装器与固定源码一致，历史 xboard-node 与同架构 yz-agent 相同。程序 ELF 架构、来源、`CGO_ENABLED=0`、`-trimpath=true`、`vcs.modified=false` 及随附构建信息均正确，实际运行版本由正式 CI 输出核对。固定依赖仍为 YZ-sing-box `v1.15.0` 和 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed`，没有新增本地路径替换。
- yz-agent amd64 SHA-256 为 `b05235bc96caef2896474a462a56e7b4c32d6c6e0b25189b50900a39bc845ec3`，arm64 为 `bd60a35a2a778fe375a4eb4abd2dac76059c2d7ab19aa25b8ed7b9f3716bbdc5`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.16.1`、完整提交标签及 `latest` 均指向 `sha256:564ac8145e200ade9b654b1bfc4c82ec3c35af42fcfe6fc5812f02275c06b23d`。两个架构所有镜像层均经匿名获取并核验，OCI 来源、版本、镜像内程序构建信息与固定来源一致。
- 先更新面板，再更新 Agent，两端更新完成后再操作新接收开关。回滚参考 `v2.15.0` / `sha256:b6bf72c75fba5c380a77dffc63f91735612df824baceec87a219e14fb8374ffe`，Release 附件及两个架构镜像仍可获取；回退前评估新开关及访问记录版本兼容性。未操作生产服务器，核验文件位于 `D:/codex-tmp/yz-release-1.92.0-20261018/`，发布后文档提交不移动标签。

## v2.16.1 访问记录归属实际落地（开发验证记录）

本次与面板 `1.92.0`、管理端 `0.64.0` 统一发布，包含下方 `v2.16.0` 的接收开关。先更新面板，再更新 Agent，两端更新完成后再操作新接收开关。正式发布沿用完整 CI、双架构安装包和镜像检查；下方为开发阶段的验证记录。

- 基线 `dev` / `58a6eca90d0a189c6378cfcf315114dedf2b2ffd`，保留下方 `v2.16.0` 的节点接收开关修改。配套面板 `1.90.1`，管理端沿用现有 `0.62.0`；两个核心源码和正式固定依赖不变。
- Xray 在最终出站处理器收到请求时记录，sing-box 使用路由后的出站标签；中转只归属选中的落地，前置直出和普通 WireGuard 使用本节点编号。认证身份仍属于采集入口，落地不重复采集，缓存与重试保留原节点归属。访问记录握手升级为版本 2，旧面板不启用新版采集；旧缓存缺少归属时由新面板确认但不入库。见[访问记录](https://github.com/P0me1oo/YZ-Agent/blob/v2.48.0/docs/access-logs.md)。
- 队列边界、缓存与重试、面板访问记录握手、配置获取和状态上报专项通过；服务层失败恢复后保持批次及落地不变。Xray 的连接准入和失败回收、两种核心的普通 WireGuard TCP/UDP 实连检查通过。
- 完整功能标签下，实际落地专项最终通过 14 组：8 组双核心与 VLESS/HY2 入口、SS2022/VLESS 双落地及前置直出，2 组自定义路由改选直出，4 组 WG 中转；覆盖 TCP/UDP、重复重载、身份与目标保持、落地不重复采集。另有两种核心普通 VLESS/SS/Trojan 的 TCP/UDP 与重载专项通过。首轮新增夹具请求默认端口与断言不一致、原生路由被启动辅助函数清空，修正为显式 443 请求及结构化路由后重跑通过，没有修改产品路由或放宽断言。
- 使用完整功能标签的 Linux amd64 构建通过，产物为 `D:/codex-tmp/yz-access-landing-20261018/yz-agent-linux-amd64`，SHA-256 `a2bf3210b10d12bee7f49a4b886820ea1f0d8a3501d4319f3654ee7ed0da7443`。构建信息为 `CGO_ENABLED=0`、revision `58a6eca90d0a189c6378cfcf315114dedf2b2ffd`、`vcs.modified=true`；实际模块解析仍为 YZ-sing-box `v1.15.0` 与 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed`，未使用本地路径替换。该产物用于本地开发核对，不作为正式发布来源。
- 尚未提交、推送或发布，未操作服务器。
- 本次只运行受影响专项，未运行全量回归、竞态检测、Linux 本机运行或真实服务器联调；仅构建 Linux amd64，未新增核心补丁或调整依赖。

## v2.16.0 节点接收 PROXY 开关（本地未发布）

- 开发基线 `dev` / `58a6eca90d0a189c6378cfcf315114dedf2b2ffd`，配套面板 `1.90.0`、管理端 `0.62.0`。
- 通过现有核心实例上下文实现全来源接收、明确关闭和旧名单兼容；两种 YZ 核心无需修改。正式依赖仍为 YZ-sing-box `v1.15.0` 和 YZ-Xray-core `v0.0.0-20261011032238-77d29e684aed`，没有本地路径替换。
- 节点开关参与配置哈希，sing-box 的重载判断同时比较接收策略；统计排除名单继续热更新，明确设置开关后不再决定信任范围。旧传输字段不会在升级后自动扩大信任。见[接收说明](docs/proxy-protocol.md)。
- Windows / Go `1.27.0`：配置模型、面板解析和独立 YAML 所在包测试通过；服务层开关推送、重复配置、失败停止保护和修正后恢复专项，以及 Xray VLESS 入站相关检查通过。
- 使用正式固定依赖、完整功能标签的 `TestNodeProxyProtocol*` 与原 `TestProxyProtocolRuntime*` 专项通过。实连包含两核心普通 SS、SS2022 AES-128/AES-256、VLESS、Trojan 的 v1/v2、普通连接、真实来源及协议头不计业务流量；另覆盖名单变更、关闭优先级、重复重载、停止恢复、双实例隔离、旧名单兼容和来源拦截。
- 初次新增夹具误将回环地址作为请求目标，触发现有私网出站保护，且 Trojan 客户端 ALPN 不匹配；修正测试目标重定向和客户端协商后通过，没有放宽产品出站保护。服务层失败检查沿用既有“停止并等待配置修正”的语义，没有增加同一失败配置反复重启。
- 未运行无关全量回归、竞态检测或 Linux 构建；未提交、推送或发布，未操作服务器。
- 完整功能标签的本机程序构建通过，运行版本为 `v2.16.0`。实际构建信息核对为 `windows/amd64`、`CGO_ENABLED=0`、VCS revision `58a6eca90d0a189c6378cfcf315114dedf2b2ffd`、`vcs.modified=true`；核心实际解析仍为上述固定版本。本地产物 `D:/codex-tmp/yz-node-proxy-20261018/yz-agent.exe` 用于开发核对，不作为正式发布来源。
- Realm 与面板中转补验：对照 `realm-xwPF` 固定源码 `ef90071cca0073a4dd41f62708a6c9e82a27873c`，确认全局开启同时收发，普通客户端使用规则级“v2 → 仅发送”。新增 `TestNodeProxyProtocolWithPanelRelay`，8 组 Xray/sing-box 入口、Xray/sing-box 落地及 SS2022/VLESS 内部协议组合全部通过；各组覆盖模拟 Realm v1/v2 与普通连接，验证入口真实来源及线路归属、用户与线路流量一致、落地不重复上报。落地开启接收时仍兼容未带头的原有内部连接。测试仅使用本机回环和模拟发送器，没有执行 Realm 安装脚本或真实服务器联调。

## v2.15.0 sing-box TCP PROXY protocol（已发布）

- `v2.15.0` 于 2026-10-17 发布，Node 来源提交 `1c66ea58bfa238e70473d319583b7edd512257fc`；配套 YZ-sing-box `v1.15.0`，核心来源提交 `9dbebd69f3a7634b97d44a0948d86b3965cd6cb6`，官方 sing-box 基线 `v1.14.0` / `0b8995879f29a9b98ee027bc17b75e101445b238`。
- 新增可信 PROXY v1/v2 TCP 接收，复用面板“前置服务器 IP”名单；名单外来源保持普通直连，解析后的真实来源用于设备限制、来源拦截和访问记录。原生 UDP、QUIC 与独立监听组件不在支持范围，详细使用及边界见[真实来源说明](docs/proxy-protocol.md)。
- Windows Go `1.27.0` 下，新功能专项及 `-race` 检查、构建信息检查通过；CI 的完整测试、四种防火墙组合检查、Linux amd64/arm64 构建和镜像内版本检查通过。Release 包含 12 个安装脚本、二进制、校验和及构建信息附件。
- GHCR `ghcr.io/p0me1oo/yz-agent:v2.15.0` 与 `:latest` 均可匿名拉取，OCI manifest list digest 为 `sha256:b6bf72c75fba5c380a77dffc63f91735612df824baceec87a219e14fb8374ffe`；amd64 manifest 为 `sha256:483e2bc949f209cd6ffbb1e697ca3da92adddb7f16eff3453fa0539e32f9d244`，arm64 manifest 为 `sha256:4ca620569adb674ad8852c93ecc9973563d24107a689a704db1610593e5ccc40`。两架构 OCI revision 均核对为 Node 来源提交。
- 本地没有连接生产服务器。面板 `v1.88.2` 已支持“前置服务器 IP”名单保存、下发和变更推送，本次无需面板代码更新；生产环境若仍使用缺少该设置的旧面板，应先更新到支持该名单的版本。Node 常规更新和检查仍使用 `yz-agent upgrade`、`yz-agent version`、`yz-agent service status`。

## v2.15.0 sing-box TCP 真实来源 IP

- 开发基线 `dev` / `3eb3e58876692c5a452b5a40b9212d2f129f2df5`，开始时工作区干净。YZ-sing-box 固定为 `v1.15.0` / `9dbebd69f3a7634b97d44a0948d86b3965cd6cb6`，官方基线仍为 `v1.14.0`；未修改官方 sing-box 目录或 Xray 核心。
- sing-box 的通用 TCP 监听在认证、TLS 和统计前解析可信前置提供的 PROXY v1/v2。名单沿用面板已有“前置服务器 IP”，按核心实例隔离；空名单和名单外来源不解析，普通直连继续工作，更新名单不重建监听器。设备、来源拦截及访问记录使用解析后的来源，流量不包含协议头字节。原生 UDP、QUIC 及独立组件监听不增加该能力。使用及边界见[真实来源说明](docs/proxy-protocol.md)。
- 正式 `go.mod`、`go.sum` 固定到新的核心版本，版本报告同步记录实际 fork 提交。开发阶段曾用 `D:/codex-tmp/yz-singbox-proxy-20261018/node.local.mod` 做本地联调；该开发替换不进入正式构建。发布流程增加独立核心监听包竞态测试。
- 已复现旧实现的 SS2022 AES-128 / PROXY v2 实连失败（EOF）及核心未剥离协议头；修复后 Windows / Go `1.27.0` 的核心监听包普通测试通过。Node 的新功能专项通过，覆盖普通 SS、SS2022 AES-128/AES-256、VLESS、Trojan 的 v1/v2、真实 IP、协议头不计流量、名单重复更新与撤销、旧连接保持、停止恢复、换端口重载、实例隔离及来源拦截。
- 既有 TCP 用户生命周期专项通过，范围为普通 SS、两种 SS2022、VLESS、Trojan、SOCKS、HTTP、AnyTLS；UDP 专项覆盖普通 SS、两种 SS2022、VLESS、Trojan。未运行数据库回归，没有修改面板业务接口或管理前端，也未连接生产服务器。
- Windows / Go `1.27.0` / LLVM MinGW Clang `23.1.2` 下，核心监听包和 Node 完整功能标签的新功能专项均通过 `-race -count=1`；既有路由热更新与失败恢复专项通过。竞态检查首次因编译器目录不正确而未执行，修正后重跑通过，没有跳过或弱化测试。
- Linux amd64、arm64 完整功能标签的本地开发构建通过，实际解析为 `../YZ-sing-box@(devel)`；Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、对应架构、基线 VCS 来源和 `vcs.modified=true` 已核对。amd64 已在本机 WSL 实际运行 `version` 输出 `v2.15.0`，arm64 未做运行验证。产物和验证记录位于 `D:/codex-tmp/yz-singbox-proxy-20261018/`，不是正式 Release 或生产更新包。

## v2.14.0 Reality 检测详情（已发布）

- [Release v2.14.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.14.0) 已发布并核对为最新正式版，Tag 固定到 `b8b253dcf80b20023023ddc604a7a2ddcd9ffc7d`。配套面板 `1.88.2` / `c1c506b23c2de3f2c41f62d395490f9cf1c1cadd`、管理端 `0.60.2` / `6e7bae239ca46bbbfccd1eea2a42a108a27d48d3`；两个核心和固定依赖不变。
- [正式 CI 39003450000](https://github.com/P0me1oo/YZ-Agent/actions/runs/39003450000) 全部通过，包括 Linux 全仓竞态、核心兼容、双核心与中转、Mihomo、安装器、四组原生防火墙、双架构构建和镜像实际运行检查。
- 12 个附件均已下载，大小、GitHub 摘要及 `SHA256SUMS` 的 11 项校验和一致；安装器与固定源码一致，历史 `xboard-node` 附件与同架构 `yz-agent` 相同。实际程序的 ELF 架构、来源、核心固定依赖、`CGO_ENABLED=0`、`-trimpath=true` 和 `vcs.modified=false` 均正确，构建信息与随附文件一致。正式流程中的程序实际版本为 `v2.14.0`，来源与 Tag 相同。
- `yz-agent-linux-amd64` SHA-256 为 `93ceaf6d2a0a957ecf542da365d9ad91d468ed1f497cbd3ff1b03a9586bf779a`，arm64 为 `223a8001337f39931505b15cf205da3f443ac976638dda29627c2505e81a21c2`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.14.0`、完整提交标签及 `latest` 均为 `sha256:c216438abfcdd7687fd9222b838edee2ec548569a1595dcda72c0343a19e7b49`。amd64 清单 `sha256:b66e40da8a82bcaeff175e04e7f5ceb729045f93f3d6b4cff9631858899ef883`，arm64 清单 `sha256:4b052178bfdbcdfdfa8ade93d4ae55700e8be363ad563ac7b60e3a6fba8632a3`；两个架构全部镜像层和镜像内程序的实际构建信息、OCI 来源及版本已核验。
- 先更新面板，再更新相关 Node。回滚参考 `v2.13.1` / `42484d37296ea018322ed1b3ab97bfeb2546ef7b`，镜像 `sha256:ccdede7d5593bba72a0d8dcb5694338afd0a5da51b9e0de5bcbdccdec366c795`；版本、双架构及镜像层可获取性已核对。核验记录位于 `D:/codex-tmp/yz-reality-release-20261017/`，未连接或更新生产服务器，发布后文档提交不移动 Tag。

## v2.14.0 Reality 检测详情开发验证记录

- 开发基线为 `dev` / `42484d37296ea018322ed1b3ab97bfeb2546ef7b`，配套面板 `1.88.0`、管理端 `0.60.0`。仅增加检测任务的可选增强开关及 CDN、HTTP 结果；两个核心、固定依赖、节点配置和代理协议不变。
- CNAME 使用域名标签边界匹配，结合厂商特有 HTTP 头识别 CDN；页面请求复用已验证连接、保留目标端口，不跟随跳转、不读取正文。未启用增强开关时不发额外请求，也不改变旧报告字段。IP 位置由面板离线查询；详见[检测说明](docs/reality-target-scan.md)。
- Windows / Go `1.27.0` 下，`go test -mod=readonly -race -count=1 -timeout=90s ./internal/realityscan ./internal/panel` 通过。测试使用本机 TLS 服务和解析替身，覆盖 HTTP/2、HTTP/1.1、自定义端口、200/302/403/404/503、同一连接、不跟随私网跳转、超时、无效证书、CDN 误匹配、多厂商、DNS 失败、旧任务格式、控制请求及重复/取消任务；测试身份和证书只存在内存。
- 本地构建和检查记录位于 `D:/codex-tmp/yz-reality-details-20261017/`。尚未提交、推送或发布，未扫描公网候选或连接生产服务器。
- 双核心相关专项通过：Xray Reality 配置接受检查、sing-box VLESS/Trojan Reality 配置、VLESS/Trojan 本机连接生命周期，以及 Xray 重载后监听与状态检查。使用正式功能标签，未运行全仓回归。
- 工作期间仓库新增 `60dbf15657fa2c9b68f235e2d07b68312bf3d578`，仅补充 `v2.13.1` 发布记录；本次保留该提交及其文档。最终构建按该提交统一程序内来源标识与 VCS 来源，未提交功能代码通过 `vcs.modified=true` 标明。
- Linux amd64、arm64 的正式功能标签构建均通过，Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、ELF 架构、上述 VCS 来源和两个核心固定依赖均已核对。最终 amd64 SHA-256 为 `a8ee4b583415a2cea786936f0014a5568c5e9477a478960884642d086b496d42`，arm64 为 `ea71537567b40233b6fee72eae5c2dab652a977d91bf8c3eda6cf8cac1d81426`。amd64 已在本机 WSL 执行 `version`，确认 `v2.14.0` 及上述来源；未启动节点服务，arm64 未做运行验证。这是未发布的本地开发产物。

## v2.13.1 LXC 出口计量（已发布）

- [Release v2.13.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.13.1) 已发布并核对为最新正式版，Tag 固定到 `42484d37296ea018322ed1b3ab97bfeb2546ef7b`。只需更新 Node，无需更新面板；两个核心及固定依赖保持 `YZ-sing-box v1.14.0-yz.2`、`YZ-Xray-core v0.0.0-20261011032238-77d29e684aed`。
- [正式 CI 38995603280](https://github.com/P0me1oo/YZ-Agent/actions/runs/38995603280) 全部通过，包括 Linux 全仓竞态、独立核心兼容包、双核心与中转、Mihomo、安装器、四组原生防火墙、双架构程序及镜像内实际版本。新增的隔离 veth 双栈收发、网卡筛选和旧计量状态恢复测试均实际执行通过，未跳过。
- 12 个附件全部下载，大小、GitHub 摘要和 `SHA256SUMS` 的 11 项均一致；安装脚本与固定源码一致，历史 `xboard-node` 附件与同架构 `yz-agent` 相同。四个程序的 ELF 架构、Go `1.27.1`、`CGO_ENABLED=0`、`-trimpath=true`、完整来源及 `vcs.modified=false` 均已核对；实际构建信息与附件一致，没有新增本地核心路径。amd64、arm64 的 `yz-agent` 均无动态解释器依赖，正式 amd64 安装包已在本机 Alpine `3.22.2`（WSL 内核）执行 `version`，输出版本和来源正确。
- 正式 `yz-agent-linux-amd64` SHA-256 为 `c7c8a2ebb3e7021103c167dd4086d8439681c2bdf4aa5e156cc4687ef1fe176c`，arm64 为 `cf19cec57612b279de7546b9d3a7bae1e051c495c07ed0b3fb5c4aff5a4b8692`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.13.1`、完整提交标签及 `latest` 均为 `sha256:ccdede7d5593bba72a0d8dcb5694338afd0a5da51b9e0de5bcbdccdec366c795`。amd64 清单为 `sha256:923a93a68dcbfec34ce660fb38d219645a67139451e1f0c4232a762b6d90deca`，arm64 为 `sha256:63543051441829c092e0657b424c97698ae6290631f10ffef0467bcf6724e369`；两种架构全部镜像层均已匿名下载校验，OCI 版本、来源和镜像内程序的实际构建信息正确。镜像沿用 Alpine `3.20`，正式流程实际运行两个架构并核对版本。
- 回滚参考 `v2.13.0` / `d44e61216e8873b55dfb075cf778a98b35c8ff96`，镜像 `sha256:5775ec9d5a33472e09d1b8fc9935438227af115fc441214c22780aff4c7e4690`，已核对 Release 和双架构镜像仍可获取；回滚会恢复原有 LXC 计量限制。升级保留实例配置目录及计量文件，服务器更新由用户执行，本次未操作生产服务。
- 发布核验数据保存在 `D:/codex-tmp/yz-lxc-release-20261017/`。发布后仅补充记录，不移动 Tag 或改变固定构建来源。

## v2.13.1 LXC 出口计量开发验证记录

- 开发基线 `dev` / `c8ca4e8bae1ba16c1c73ae3f4cd414623acbcc17`，实际远程为 `P0me1oo/YZ-Agent`，开始时工作区干净。只修改 Node 的网卡筛选、相关测试与版本文档；面板接口、计量状态格式、两个核心及其固定依赖不变，无需配套修改面板。
- 允许对端位于其他网络空间、未加入桥接等主接口的以太网 veth，兼容 LXC 的 IPv4、IPv6 独立出口和手动指定。拒绝宿主机容器桥接端口、本地 veth 对、隧道、回环和未知虚拟设备；继续对 VLAN、bond 和单出口硬件桥接的底层网卡去重。使用及恢复规则见[服务器流量保护](docs/server-traffic-protection.md)。
- Linux / amd64 / Go `1.27.0` 的整个 `internal/machinetraffic` 测试包已在本机 Alpine `3.22.2`（WSL 内核）通过。隔离网络和挂载空间内实际创建两组跨网络空间 veth，验证 IPv4、IPv6 默认路由、双向 UDP 收发后的网卡累计字节、显式选择及去重；未使用生产网络或修改宿主机网卡。模拟网卡覆盖硬件、桥接、VLAN、bond、隧道和读取失败，状态机覆盖旧版失败状态恢复、首次基线、已有累计量、重复采样、进程重启、额度及错误保护。
- Windows / Go `1.27.0` / LLVM MinGW 执行 `go test -mod=readonly -race -count=1 -timeout=2m ./internal/machinetraffic` 通过。Windows 不提供实际网卡采样，实际 Linux 网卡读取由上一项验证。
- 相同 Windows 竞态环境、完整功能标签下，`./internal/panel ./internal/machine -run 'Test(MachineTrafficProtocol|TrafficProtection)'` 通过，覆盖现有计量上报及重试、接口不可用、全部受管代理保护与管理通道保留。
- Linux amd64、arm64 完整功能标签构建通过，ELF 架构、Go `1.27.0`、`CGO_ENABLED=0`、`-trimpath=true`、基线完整 `vcs.revision` 和 `vcs.modified=true` 均已核对；amd64 在本机 Linux 实际执行 `version` 输出为 `v2.13.1`。两个架构仍解析为上述已发布版本使用的固定核心依赖，没有新增本地核心路径。
- 开发产物及验证记录位于 `D:/codex-tmp/yz-lxc-meter-20261017/`。amd64 SHA-256 为 `82455e951b569c15671c5a9a4a300cd1878d16fd6a60af64e47d2bbaa35062b1`，arm64 为 `36e30a524f86d1ad742aa8a686e3681d86e17c3a8b94a334e860450d2b711ba5`。本节记录发布前的专项与开发构建，不能将这些产物当作正式 Release；正式发布另由固定 Tag 的完整 CI 构建和核验。未更新生产服务器。

## v2.13.0 访问记录（已发布）

- [Release v2.13.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.13.0) 已发布并核对为最新正式版，Tag 固定到 `d44e61216e8873b55dfb075cf778a98b35c8ff96`。配套面板 `1.86.0` / `bcfffd014f587a9305df17403609fb45d06d0c7a`、管理端 `0.58.0` / `6de07de567b43f948592b02b66efc98d6e726279`。两个核心源码、`go.mod` 和 `go.sum` 不变，仍为 `YZ-sing-box v1.14.0-yz.2`、`YZ-Xray-core v0.0.0-20261011032238-77d29e684aed`。
- [正式 CI 38934603488](https://github.com/P0me1oo/YZ-Agent/actions/runs/38934603488) 全部通过：Linux 全仓竞态、独立核心兼容包、双核心实连、中转及恢复、Mihomo、安装器、四组原生防火墙、双架构程序和镜像内实际版本检查。面板正式双数据库完整回归、管理端完整验证及本机 Node → Laravel → 管理页面的隔离联调均通过，重复批次只保存一次，非法目标被拒绝，桌面和手机正常查询。
- 12 个附件全部实际下载，大小、GitHub 摘要与 `SHA256SUMS` 的 11 项均一致；安装脚本与固定源码相同，历史 `xboard-node` 附件与同架构 `yz-agent` 相同。四个实际程序的 Linux ELF、Go `1.27.1`、目标架构、`CGO_ENABLED=0`、`-trimpath=true`、完整 `vcs.revision` 和 `vcs.modified=false` 均正确，构建信息与随附文件相同。正式流程实际执行 `yz-agent` 与 `xbctl`，版本 `v2.13.0` 和提交均正确，没有本地核心路径依赖。
- `yz-agent-linux-amd64` SHA-256 为 `cca33e5bce661609cb688cbcf032c5dec9ee16fb845dc6be59747851c81b083b`，arm64 为 `3f6c1c416ec9d33dbf25d708f324a859c8ff0bb390a9685d6cc82aaa03641987`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.13.0`、完整提交标签和 `latest` 均为 `sha256:5775ec9d5a33472e09d1b8fc9935438227af115fc441214c22780aff4c7e4690`。amd64 清单 `sha256:ce742b5d66b129d1e44c012c7e38df158fc53cf8cdd4f845d9d65ca1c09482a8`，arm64 清单 `sha256:d896be7495b8acd6e7fcde59faaec99bc2fb7cd43e42067bec8375320b1f3949`。两个架构全部五层已匿名下载核验，镜像内实际程序的来源、架构、固定核心依赖和干净构建状态一致；正式流程已实际运行两个架构镜像并核对版本。
- 先更新面板，再更新所有相关 Node。回滚参考 `v2.12.0` / `9892e68b18cc6aa8250d64abc782b25095431b16`，镜像 `sha256:d5f1ab5d0e55375e762377b48a5284cbc2c12a4336629d4605d639421f43e1c6`；该版本双架构与镜像层已核验可获取。未连接或更新生产服务器；开发阶段的 Windows 指针校验与超时不记为通过，以最终正式 Linux 流程为发布依据。临时身份、隔离数据库和测试服务已清理或重置，无凭据核验结果位于 `D:/codex-tmp/yz-full-audit-20261016/`，发布后文档提交不移动 Tag 或改变固定来源。

## v2.13.0 访问记录开发验证记录

- 基线 `dev` / `c3b6b53ea1972ce87271502921bfc9a8b805fd6c`，实际远程为 `P0me1oo/YZ-Agent`，开始时工作区干净。配套面板 `1.86.0`、管理端 `0.58.0`。sing-box 保持 `v1.14.0-yz.2`，Xray 保持 `v0.0.0-20261011032238-77d29e684aed`；两个核心源码和依赖文件均未修改。
- 通过核心适配层和普通 WireGuard 的用户准入层采集目标主机、端口、用户编号和连接时间。按面板能力启用，独立批次确认、限长队列及磁盘快照不参与流量结算。中转只记录入口，正常重载沿用队列。采集和丢失边界见[访问记录](https://github.com/P0me1oo/YZ-Agent/blob/v2.48.0/docs/access-logs.md)。
- Windows / Go `1.27.0` / LLVM MinGW、完整功能标签下，竞态专项通过：`go test -mod=readonly -race -count=1 -timeout 5m -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./internal/accesslog ./internal/panel ./internal/controlplane ./internal/service ./internal/kernel/xray ./internal/kernel/singbox ./internal/directwg -run 'Test(HostOnly|RetryCheckpoint|ConcurrentBound|CorruptStore|AccessLog|DirectWireGuardTCPUDPAndUsers)'` 中，队列、HTTP 确认、服务恢复与普通 WG 分别通过。覆盖非法地址、IP 回退、并发上限、确认丢失、固定快照、过期、损坏缓存、写入失败和重启重试；普通 WG 实际 TCP/UDP 的身份、目标及不重复采集通过。
- 双核心实连夹具首轮存在导入名称冲突及域名 DNS、UDP 地址类型、Xray Trojan ALPN 配置问题，均在测试代码修正。最终 `./internal/kernel/singbox -run '^TestAccessLog'` 在相同竞态与完整标签参数下全部通过（25.495 秒）：六组核心/协议组合的域名和 IP、TCP/UDP、重载；四组双核心中转及落地不重复；追踪器域名优先和 IPv6 回退。测试只使用本机回环、测试域名和临时身份，未弱化产品路由或准入规则。
- 既有通信与生命周期专项 `./internal/panel ./internal/controlplane ./internal/service -run 'Test.*(Handshake|Initial|Bootstrap|Realtime|Snapshot|Report|Discovery)'` 在上述竞态参数下全部通过（2.105 / 1.811 / 6.053 秒），覆盖原配置、用户、状态、握手和报告路径。
- Linux amd64、arm64 完整标签构建均通过，实际 ELF 架构已核对；解析为上述固定核心依赖，Go `1.27.0`、`CGO_ENABLED=0`、对应架构和 `GOOS=linux`。VCS 来源均为本节完整基线，`vcs.modified=true`；程序版本 `v2.13.0`。产物为未提交工作区的开发构建，不能视为正式 Release 附件。
- 开发产物保留在 `D:/codex-tmp/yz-access-log-20261016/`。amd64 SHA-256 `1bb47ef2cc9bf83873e8783eb4d81c951892c99ce5c44f9fe6142b29252a7caf`；arm64 SHA-256 `a200a7f353ba73776590e9c77c0c9b8fdd77f7401b05e62041cdd7e597f55149`。未在 Linux 宿主机运行，未连接真实服务器，未执行全仓完整回归、提交、推送或发布。

## v2.12.0 Reality 目标检测（已发布）

- 工作区基线 `dev` / `69492dc3e3834d44cefc5590e862070522ae139f`，实际远程 `P0me1oo/YZ-Agent`。保留并纳入已有未提交 `v2.11.1` 网卡默认路由识别修复。配套面板 `1.85.0`、管理端 `0.57.0`，核心依赖文件和两个核心 fork 不变。
- 服务器模式通过既有控制请求接收 Reality 检测任务，支持指定域名、IP、CIDR、证书发现后复测和可用性排序，预设去掉 Cloudflare。拒绝非公网与混合私网解析；重复任务复用结果，确认后停止上传，任务替换和退出时取消检测。检测与重启/升级互相独立，旧面板继续兼容。详见 [功能说明](docs/reality-target-scan.md)。
- 本地 Go `1.27.0` / Windows 的检测及面板通信专项已通过，覆盖真实本机 TLS 握手、证书域名发现与复测、信任和主机名失败、TLS/HTTP2 要求、DNS 地址固定、私网拦截、数量边界、重复投递、撤销、迟到结果及任务确认。既有机器和控制层检查已通过；实际 Linux 网卡和两个核心启动、状态回传由正式 Linux 全量流程验证。
- 本地测试只使用回环 TLS 服务和独立临时身份，没有扫描公网或操作生产服务器。记录及修改前 Node 文件备份位于 `D:/codex-tmp/yz-reality-scan-20261016/`。
- [Release v2.12.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.12.0) 已发布并核对为最新正式版，Tag 固定到 `9892e68b18cc6aa8250d64abc782b25095431b16`。[正式 CI 38879009859](https://github.com/P0me1oo/YZ-Agent/actions/runs/38879009859) 全部通过：Linux 完整功能标签和竞态检查、两个核心、面板通信、计量恢复、Reality 检测、安装器迁移、四组防火墙后端检查，以及双架构构建和镜像内实际版本检查。
- 12 个附件全部下载，11 项 `SHA256SUMS` 与 GitHub 附件摘要核对通过；安装脚本与固定提交一致，旧 `xboard-node` 附件与统一 `yz-agent` 程序逐字节一致。amd64、arm64 的 ELF、`GOOS=linux`、`CGO_ENABLED=0`、完整 `vcs.revision` 和 `vcs.modified=false` 均核对，实际构建信息与随附文件一致。核心仍为 `YZ-sing-box v1.14.0-yz.2`、`YZ-Xray-core v0.0.0-20261011032238-77d29e684aed`，没有本地路径依赖。
- `yz-agent-linux-amd64` SHA-256 为 `5fb932d5ffccf2459ede37d4be278d7baf0a23dfbbda5e70a929727553f01b6c`，arm64 为 `3a807a42be173af28b1e206643c9fb2b210e0a34a6078ebaac2ff28951e54b75`。正式工作流实际运行 `yz-agent` 与 `xbctl` 的版本输出均为 `v2.12.0`，来源提交一致。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.12.0`、完整提交标签 `9892e68b18cc6aa8250d64abc782b25095431b16` 和 `latest` 同为 `sha256:d5f1ab5d0e55375e762377b48a5284cbc2c12a4336629d4605d639421f43e1c6`。两个架构的 OCI 来源、版本、镜像层摘要及内部程序的实际构建信息均已核验，支持 `linux/amd64` 和 `linux/arm64`。
- 先更新面板 `1.85.0`，再执行 Node 常规升级；回滚参考 `v2.11.0` / `sha256:354ff05c0b87f1057d70eda82943db1fbeeeb3a454e7a0e6bfd5089ae9cd512f`，已核验双架构与镜像层可获取。未连接或更新生产服务器，发布后文档提交不移动 Tag 或改变固定构建来源。

## v2.11.1 默认出口识别修复（开发记录，已纳入 v2.12.0）

- 开发基线 `dev` / `69492dc3e3834d44cefc5590e862070522ae139f`，实际远程为 `P0me1oo/YZ-Agent`。程序入口与 Makefile 默认版本均为 `v2.11.1`；未提交、未创建 Tag 或发布。
- 修复计量模块将默认路由目标限定为空的问题。固定依赖 `github.com/vishvananda/netlink v1.3.1` 会补全默认目标，现在同时识别 IPv4 `0.0.0.0/0`、IPv6 `::/0` 和空目标，保留主路由表、单播类型、最低优先级及多路径出口选择。
- YT-香港已通过 netcatty 只读排查：运行 `v2.11.0`，主路由表默认出口为 `eth0`，来宾系统的 virtio 网卡和收发计数可读，本地状态仍报告网卡不可用且未建立基线；流量上限为 0。未更改远端程序、配置、服务或计量文件，未在服务器执行修复后程序。
- 本次仅修改 Node 采集逻辑与相关测试、版本和说明，未修改面板、管理端、通信格式、计量状态格式、两个核心及固定依赖；升级保留实例目录及已有计量状态。
- Windows / Go `1.27.0` 下，执行 `go test -mod=readonly -count=1 ./internal/machinetraffic -run '^TestDefaultRouteLinkIndices$'` 在修复前按预期复现 7 个失败场景；修复后 12 个路由场景及已有计量测试全部通过。完整功能标签下 `go test -mod=readonly -race -count=1 -timeout 3m ./internal/machinetraffic` 通过（58.424 秒），覆盖计量恢复、重启续计、周期切换、计数归零、状态丢失、写盘失败、并发策略更新和底层网卡去重。
- 同环境、完整功能标签及竞态检查下，保护时保留管理通道和计量上报兼容专项通过（分别 5.225 秒、6.344 秒），命令为 `go test -mod=readonly -race -count=1 -timeout 3m ./internal/machine ./internal/panel -run '^(TestTrafficProtectionCancelsAllProxiesButPreservesManagement|TestMachineTrafficProtocol)$'`。
- Linux amd64、arm64 完整功能标签构建均通过，实际 ELF 架构、Go `1.27.0`、`CGO_ENABLED=0`、上述完整基线提交与 `vcs.modified=true` 均已核对；两个核心仍解析到既有固定依赖。开发产物、构建信息及校验记录保留在 `D:/codex-tmp/yz-traffic-interface-20261016/`，amd64 SHA-256 为 `2ef3da9716c3c0d5a70cdb5df478634fa9eb7876a8ba5ad16ae5af07e071e13c`，arm64 为 `6f4ed6830560773bc13a728e62aafdc8c860264591ea367ef882053f82f7ad41`；这些不是正式发布附件。尚未在 Linux 宿主机运行修复后的采样程序。

## v2.11.0 服务器流量保护（已发布）

- 基线 `dev` / `1ce7006f8c2f43125cf2cef25ac6a8d7468dfc83`，实际远程 `P0me1oo/YZ-Agent`。配套面板 `1.82.0`、管理端 `0.54.0`。sing-box 固定 `v1.14.0-yz.2`，Xray 固定 `v0.0.0-20261011032238-77d29e684aed`，依赖文件及两个核心 fork 未改动。
- 服务器模式读取 Linux 外网网卡计数，自动解析默认出口并去除虚拟接口重复计数；支持指定网卡、单向 / 双向、面板时区月度重置和本地原子持久化。首次启用从 0 开始，不提供手动校准。状态丢失、不可用网卡与存储错误按[保护规则](docs/server-traffic-protection.md)处理。
- 超限取消该服务器全部受管代理的运行上下文，并通过 Xray、sing-box、普通 WireGuard 包装层的立即停止路径关闭监听与已有连接，保留管理通道。重载后仍在排空的 Xray 旧实例也被关闭；提额和新周期恢复均重新读取管理员启用的节点。
- Windows、Go `1.27.0`、完整功能标签下，计量与面板通信的竞态专项通过（分别 17.220 秒、1.335 秒），覆盖计数归零、系统 / 进程重启、周期边界、乱序策略、丢失状态、写盘失败、并发更新、接口去重及重试协议。非 Linux 系统不提供实际网卡计量。
- 双核心实连专项完整通过（8.821 秒）：VLESS、Shadowsocks、Trojan 六组立即停止与恢复，两个核心前置的 TCP/UDP 拒绝直出回退，以及 Xray 重载前后的连接同时关闭。初版共用客户端夹具缺少 Xray 路由格式、回环放行和 Trojan ALPN，已按各核心配置修正夹具后通过，没有修改产品准入规则或弱化拒绝断言。
- 服务器调度、服务取消后的禁止重启、落地用户同步与普通 WireGuard TCP/UDP、重载、端口失败恢复专项通过（0.592 / 0.971 / 5.983 秒）。验证保持两个核心既有固定依赖，没有更改核心源码目录。
- Linux amd64、arm64 均使用完整功能标签构建并核对：Go `1.27.0`、`CGO_ENABLED=0`、对应目标架构、完整基线提交、`vcs.modified=true`，实际两个核心解析到本节固定版本。amd64 SHA-256 为 `fded41ad084a59ba926d78c113ee13d5c0fe96449f0138162d118c28d2b92f2b`，arm64 为 `c98c5b7c13ad2df654cf4103a2b4b3c9e5be65a73be2df8c49726fb99b6903fb`。这些是未提交工作区的开发验证产物，不是正式发布附件。
- 开发测试使用本机回环和临时身份，没有连接真实服务器；Linux 实际网卡及跨机联调未执行。记录及产物保留在 `D:/codex-tmp/yz-server-traffic-20261015/`。

正式来源 `fb2f3f8aa2b96783129361a58c7ac27ed5bc2622` / `v2.11.0`。[正式流程 38752035741](https://github.com/P0me1oo/YZ-Agent/actions/runs/38752035741) 的 Linux 全量竞态、六个独立兼容包、Mihomo WireGuard、安装器和四组原生防火墙检查全部通过。sing-box 全包 589.480 秒、Xray 4.012 秒、普通 WireGuard 8.439 秒；本次新增计量与取消保护通过，双核心停服、旧实例关闭和中转拒绝直出验证通过。两个 Mihomo 用例分别为 7.281 秒和 3.180 秒。

[Release v2.11.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.11.0) 已发布并设为最新正式版。12 个附件均实际下载，大小和 SHA-256 与 GitHub 一致，`SHA256SUMS` 的 11 项一致；历史 `xboard-node` 同架构附件与 `yz-agent` 相同，安装器与固定源码相同。四个实际程序的 ELF 架构和构建信息与附件一致，均为 Go `1.27.1`、对应 Linux 架构、`CGO_ENABLED=0`、上述完整来源和 `vcs.modified=false`。正式流程实际运行 amd64 的两个程序及双架构镜像，版本和提交均正确。

`ghcr.io/p0me1oo/yz-agent:v2.11.0`、完整提交标签和 `latest` 均为 `sha256:354ff05c0b87f1057d70eda82943db1fbeeeb3a454e7a0e6bfd5089ae9cd512f`。amd64 清单 `sha256:4c3a64ff59a7c84fbdf02b4b98f32c384a6ba480c1d9b4067f5453f425fc6c48`，arm64 清单 `sha256:8a79813ad508541c3e806027d2a4390356226d4e05d9a673864a40a56eefda47`。两个架构全部五层已实际下载校验，镜像内实际程序的来源、架构、固定核心依赖和干净构建状态一致；正式流程实际运行两个镜像，版本与提交正确。

配套面板 `v1.82.0` 来源 `fed4db1d923ef0cb1a7592e5ba6000a17cf7d273`，管理端 `0.54.0`。回滚参考 `v2.10.1`，来源 `2427687c094b3f07c2e790e0ede04371d291eed2`、镜像 `sha256:0f80f326af73def2489c1d8762c8f5b1cd10265e614392d27e2811b7f66054da`，旧双架构清单、来源及所有层已再次核验可获取。先更新面板、再更新所有前置及落地 Node；服务器操作由用户执行。

| 正式附件 | SHA-256 |
| --- | --- |
| yz-agent-linux-amd64（含相同的历史别名附件） | `e3360dbca53d6b01ce2c8887476be59d403013845231adc06071aff31ba30764` |
| yz-agent-linux-arm64（含相同的历史别名附件） | `3b56ab94446ec98ca3e9963a2c3148bfd94e043f7a7bd4c4a13573d958ec4a9a` |
| xbctl-linux-amd64 | `ade7fbb9bc41662c183ef24ec7e152236c90095e54a6c539c0d30f8542a3eaea` |
| xbctl-linux-arm64 | `a9864d738d38c8379512172c11df5afc0d6377d6e3be9ac5f1f330fa08e05366` |
| install.sh | `01948ac91482e83bcd71ec450a513f2bd8778d907770164641b779cfd68222c1` |
| SHA256SUMS | `1efcee39b653fb0d527b4b2837fea3d641a6d59c8f91c02b3445e815817592eb` |

## v2.10.1 超限事件来源快照（已发布）

- 基线 `dev` / `28f17df687761238a81c5579dec08fa4f6b58f37`，实际远程 `P0me1oo/YZ-Agent`。配套面板 `1.62.0`；sing-box 保持 `v1.14.0-yz.2`，Xray 更新为 `v26.9.4` 对应固定提交 `77d29e684aed88a4dba02e9e51cd63b83d5a3d4b`（Go 版本 `v0.0.0-20261011032238-77d29e684aed`）。
- 设备数、并发连接数和新建连接速率事件新增可选来源快照，每用户每类每周期保留一次拒绝的时间、上限、占用值、被拒 IP 及已有来源。覆盖 Xray、sing-box 与普通 WireGuard；原次数和设备拒绝地址汇总继续发送。
- 面板协调的设备拒绝使用其回复中的跨节点快照；旧面板缺少来源时标明未知。原设备协议的 IPv6 来源只掌握网段时显示 `/64`。每份快照最多携带五个已有来源并记录总数，不扩展为连接历史采集。
- 纳入已有 SS2022 连接释放修复与工作区原回归用例：原固定核心在隔离的 Node 基线上复现连接、来源各残留一条，更新后的固定核心负责关闭桥接链路两端并执行 Node 释放回调。未重写用户已有修复，不使用本地核心路径构建正式产物。
- Windows、Go `1.27.0` 与 LLVM MinGW 下，来源快照、设备协调、面板通信、事件转发的竞态专项通过，sing-box 相关准入与生命周期专项通过（130.362 秒），普通 WireGuard 新增快照关闭释放专项通过。第一次较广竞态运行出现普通 WG 端口占用断言失败，隔离基线同项通过；最终定位和修复见下方记录，未忽略或弱化测试。
- 新核心下 Xray 与普通 WG 整包竞态复测通过（28.830 秒、31.825 秒）。候选 `v2.10.0` / `faaed3de1b242586ec1fbfd91bade6c17acce33b` 的分支流程 `38108565168` 全部通过，但正式标签流程 [38108717093](https://github.com/P0me1oo/YZ-Agent/actions/runs/38108717093) 在普通 WG 的 sing-box 端口占用断言失败；其余包括双核心八种 WG 中转组合、SS2022 释放和来源快照通过。该标签未生成 Release 或更新 `latest`，保留原标签，不覆盖。
- 根因是既有普通 WG 的后台启动事件与主动启动并行：绑定失败后，固定 WireGuard 依赖会把内部端口置零，后续启用可能退回随机端口并误报成功。`v2.10.1` 在 Node 的 UDP 入口始终绑定配置端口，避免失败后换端口；不修改两个核心或底层 WireGuard 依赖。新增确定性回归保留占用、失败重试、释放恢复和重复关闭断言，原真实隧道测试不变。
- 新增端口回归在修复前稳定失败，实际退回随机端口；修复后 Windows 完整普通 WG 包连续十轮竞态通过（122.727 秒），包括双核心真实 TCP/UDP、用户增删、重载失败恢复、端口冲突和新来源快照。原 SS2022 工作区测试内容完整保留。
- 正式来源 `2427687c094b3f07c2e790e0ede04371d291eed2` / `v2.10.1`，[发布流程 38109992143](https://github.com/P0me1oo/YZ-Agent/actions/runs/38109992143) 的 Linux 全量竞态、六个独立兼容包、Mihomo 实连、安装器和四组原生防火墙检查通过。sing-box 全包 599.467 秒，八组双核心 WG 中转 273.37 秒，Xray 全包 4.315 秒，普通 WG 全包 7.429 秒，Mihomo 普通 WG 两核心 2.16 秒。新增端口回归和原 SS2022 释放断言均通过；本次未进行生产服务器测试。
- [Release v2.10.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.10.1) 已发布，正式流程 `38109992143` 全部通过。12 个附件均实际下载并核对 GitHub 大小与 SHA256，`SHA256SUMS` 的 11 项一致；历史 `xboard-node` 与对应 `yz-agent` 完全相同，安装器与固定源码一致。
- 四个实际程序与构建信息附件逐项一致：Go `1.27.1`、Linux 对应架构、`CGO_ENABLED=0`、完整来源 `2427687c094b3f07c2e790e0ede04371d291eed2`、`vcs.modified=false`。主程序保留正式完整功能标签，两个核心实际解析到本节固定版本，无本地路径或移动分支。
- `ghcr.io/p0me1oo/yz-agent:v2.10.1`、完整提交标签和 `latest` 均为 `sha256:0f80f326af73def2489c1d8762c8f5b1cd10265e614392d27e2811b7f66054da`。amd64 清单 `sha256:0b70a51ae84c7575782b5a6a51487ba931ca30e8ec201d4b0fef176923a9cafb`，arm64 清单 `sha256:af39db054e40564c5f913e1f491f10c2f037f5aac309ed74519f06b4cd52f01a`。版本、OCI 完整来源、架构、配置摘要及每架构五层均已匿名核验；正式流程实际运行两个镜像，均输出 `v2.10.1` 和上述完整提交。
- 配套面板 [v1.62.0](https://github.com/P0me1oo/YZboard/releases/tag/v1.62.0)，固定来源 `d176bad4daa95168a36ac9164687186c44599a6e`。回滚参考 Node `v2.9.0`，来源 `3b63709439d1923ef1c48c6e767a55137c1c0cda`，镜像摘要 `sha256:d143e1ce8ecb8574aa9bf91b35aab49e567db8d452b06d28a6a3fd028a22b3f1`；双架构、来源和所有层已重新核验。
- 兼容协议见 [超限来源快照](docs/limit-notifications.md)。先更新面板，再更新全部相关 Node，核心随 Node 交付。未连接或更新生产服务器；验证报告保留在 `D:/codex-tmp/yz-limit-notice-20261011/release`。

| 正式附件 | SHA256 |
| --- | --- |
| yz-agent-linux-amd64（与 xboard-node 同架构附件一致） | `e1ffb9b9a2bdb8de48bb7e237be90cb923f370422ad343fc58ccba3b08872c68` |
| yz-agent-linux-arm64（与 xboard-node 同架构附件一致） | `b67846c7a4046cd214bce35d7c967ed4de4bd2861d5018b469ee9fa72dbd76db` |
| xbctl-linux-amd64 | `0c283f998d42fb9a837caaf37946b520ff86d04587dc479b8b958ea99d6b80f6` |
| xbctl-linux-arm64 | `a71c64bd90d1addfbbbaddd1073663fe1dc5ac4f24de67fce43922394635174c` |
| install.sh | `01948ac91482e83bcd71ec450a513f2bd8778d907770164641b779cfd68222c1` |
| SHA256SUMS | `50fd9643b21e06e05534294166c37eaeb1ed039cbd0d9b4ec1df6194e2c7ec87` |

## v2.9.0 设备同步与运行开销优化（已发布）

- 修改基线 `dev` / `f38ccd029c0972e4448b9242504ba1faa79ed9a5`，实际远程 `P0me1oo/YZ-Agent`。配套面板 `1.57.0`、管理端 `0.32.0`。仅修改 Node 与面板，Komari 主控作为固定源码设计参考，未修改两个核心 fork。
- 设备会话、申请和同步复用已有长连接；已确认的稳定来源轻量续期，变化及实际关闭仍完整同步。保留按请求、节点、操作及业务序号匹配，断线补偿、旧面板与回滚兼容。系统采样每进程共享一秒结果，心跳合并和控制优先，队列与等待确认均有限额。见 [运行开销优化](docs/runtime-optimization.md)。
- sing-box 仍为 `v1.14.0-yz.2`，Xray 仍为 `v0.0.0-20260930033643-7c5728ec7d0f`；`go.mod`、`go.sum` 与基线规范化比较一致，未留下本地替换。
- Windows / Go `1.27.0` / LLVM MinGW 下，最终设备通信、来源管理、共享采样竞态专项通过，覆盖确认丢失后的相同内容补发、格式错误响应隔离、按节点及操作匹配、旧能力与回滚、基线补发、真实关闭、会话重建、100 个并发调用共享一次采样、队列字节限制及取消恢复。使用与正式构建一致的完整功能标签。
- Windows 全量竞态命令 `go test -mod=readonly -json -race -count=1 -timeout 20m -tags "with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api" ./...` 中，25 个有测试的包完整通过，包括面板通信、机器调度、服务、Xray 和普通 WireGuard；sing-box 的配置、来源关闭、并发准入等测试也通过，但该包随后在 Hysteria2 混淆组合触发 `checkptr: converted pointer straddles multiple allocations`，因此整轮结果为失败。
- 失败位置为未修改的 `github.com/sagernet/sing@v0.9.0-beta.4/common/bufio/vectorised_windows.go:83`。将上述完整 Node 基线导出到独立目录后，以同样功能标签和竞态检查单独运行 `TestHysteria2ECHRelayRuntime/xray/xray/salamander=true`，复现相同错误。没有关闭指针检查、修改依赖或删改测试来消除该失败。本机没有已安装的 WSL 发行版，Linux 运行验证由下方正式流程完成。
- 补充执行 sing-box 包内两个核心的重载、恢复、路由回退、关闭旧监听和流量累计生命周期竞态检查，全部通过（15.627 秒），没有关闭指针检查或调整核心依赖。
- Linux amd64、arm64 均使用完整功能标签交叉构建成功，实际元数据为 Go `1.27.0`、`CGO_ENABLED=0`、对应 Linux 架构、上述固定核心依赖和开发基线提交，`vcs.modified=true`。这是未提交源码的本地验证产物，不用于正式发布；amd64 SHA256 为 `3bf9186a033edfc3a5d679d3aeb1e4af7d97af4e91cfdafed34af19041b66bc5`，arm64 为 `ca8df7a7c95444b9e9cb0ddf0b37a84c7539d6811d21ce69ef84e2b497b7964a`。
- 2026-10-08：[Release v2.9.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.9.0) 已发布并核对为最新正式版，固定来源 `3b63709439d1923ef1c48c6e767a55137c1c0cda`。[正式流水线 37794712295](https://github.com/P0me1oo/YZ-Agent/actions/runs/37794712295) 的 Linux 完整竞态、独立兼容包、固定 Mihomo 客户端联调、安装器、四组原生防火墙、双架构构建、镜像实际版本检查及 Release 全部通过。
- sing-box 完整包通过（578.267 秒），包括上述 Windows 失败用例在 Linux 的全部八种核心和混淆组合；Xray、来源管理、面板通信、采样和普通 WireGuard 回归通过。固定 Mihomo 的 WG 中转测试通过（6.24 秒），普通 WG 两种核心测试通过（2.15 秒）。本次没有进行跨机生产联调或测量生产 CPU 降幅。
- 12 个 Release 附件已实际下载，全部匹配 GitHub 大小和 SHA256，`SHA256SUMS` 的 11 项一致；同架构 `xboard-node` 兼容附件与 `yz-agent` 字节相同，安装器与固定提交一致。四个实际程序与构建信息附件一致，均为 Go `1.27.1`、Linux 对应架构、`CGO_ENABLED=0`、上述完整提交和 `vcs.modified=false`；两个核心固定依赖正确。
- `ghcr.io/p0me1oo/yz-agent:v2.9.0`、完整来源提交标签和 `latest` 均指向 `sha256:d143e1ce8ecb8574aa9bf91b35aab49e567db8d452b06d28a6a3fd028a22b3f1`。amd64 清单为 `sha256:9d5d76b2238f0ee5494a5d0fbc41d33d7c5be96122ed212ebb9816899d51b5fa`，arm64 为 `sha256:06a0fdd9fb7add9f0e2888aa86a2686c589232e46fa2fcc1bb52c5c0d43fac73`；两个架构的 OCI 来源、版本、配置摘要和各 5 个镜像层均已匿名核验可获取。正式流程实际运行两个架构镜像，均报告 `v2.9.0` 和上述完整提交。
- 配套面板 [v1.57.0](https://github.com/P0me1oo/YZboard/releases/tag/v1.57.0) 来源 `ae7ab77a4a5f2566d59554b315afc2ef172c89ee`；回滚参考为 Node `v2.8.0`，来源 `7f9e8b429935780e23574fbd638159214fbb20f4`，清单 `sha256:fa77f810dd4c90b548e761937549de33f7c57251745046d8a367c5d2bb7d84fb`，双架构和全部镜像层已再次核验可获取。服务器更新由用户执行，先更新面板再更新全部相关 Node。

| 正式附件 | SHA256 |
| --- | --- |
| yz-agent-linux-amd64（与 xboard-node 同架构附件一致） | `18ddddd02474a5de2455578e4a079f3d49b0158dee739ebb606ee58bf6fc8627` |
| yz-agent-linux-arm64（与 xboard-node 同架构附件一致） | `953f858a78c36d22768337bf0329d429a62cd26ac6835979023acc5e66051d8f` |
| xbctl-linux-amd64 | `4a267f9d87bf7500fa49d1f3daa7823fa9f5180cbce5bccdbb54e4503e8bd091` |
| xbctl-linux-arm64 | `118a51c95ab1fefad96b325b799b40e39688e4810ce592f31bc0924b0cf4d960` |
| install.sh | `01948ac91482e83bcd71ec450a513f2bd8778d907770164641b779cfd68222c1` |
| SHA256SUMS | `6db121ee76b83d941934abf882eabf681c1c3df42e2d61ed19ac9a4d3c6fff22` |

## v2.8.0 设备来源替换（已发布）

- 基线 `dev` / `53904f12192cba7ec9209f5eb94f08a406a43061`，实际远程 `P0me1oo/YZ-Agent`，本地目录保留 `YZboard-Node`。配套面板 `1.56.0`、管理端 `0.32.0`。
- 按账号协调跨节点来源，满额时替换最久没有新建连接的旧来源；实际连接全部关闭后归还名额，旧来源冷却 60 秒且允许空位提前恢复。两个核心及普通 WireGuard 的连接关闭、迟到请求和重载路径共用来源管理。
- sing-box 固定 `v1.14.0-yz.2`，Xray 固定 `v0.0.0-20260930033643-7c5728ec7d0f`。没有修改核心 fork、固定依赖、原 WG 中转协议或安装器；具体规则见 [设备计数](docs/device-counting.md)。
- Windows、Go 1.27.0、LLVM MinGW 和完整功能标签下，来源管理、面板通信、Xray、sing-box、普通 WireGuard 的换网竞态专项通过，覆盖真实 TCP/UDP 关闭、账号隔离、迟到授权、会话恢复和关闭确认。新增 Xray 关闭顺序测试在修正前两条路径均失败；修正后整个 Xray 包竞态回归通过（10.994 秒），并覆盖调度失败后关闭底层连接。
- 2026-10-08：[Release v2.8.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.8.0) 已发布并核对为最新正式版，固定来源 `7f9e8b429935780e23574fbd638159214fbb20f4`。[正式流水线 37751274187](https://github.com/P0me1oo/YZ-Agent/actions/runs/37751274187) 的 Linux 完整竞态检查、独立兼容包、固定 Mihomo 联调、安装器、四组原生防火墙、双架构构建、镜像实际版本检查和 Release 全部通过。
- 新增 Xray 真实关闭顺序、调度失败清理、sing-box TCP/UDP 关闭、普通 WG 来源切换与账号隔离检查均通过。原 WG 八种核心/前置组合通过（271.11 秒），多落地及流量归属通过（1.33 秒）；sing-box 全包 583.216 秒，普通 WG 全包 6.907 秒、独立 Mihomo 两核心测试 3.178 秒。本次未进行跨机或真实手机切网测试。
- Release 的 12 个附件已实际下载，全部匹配 GitHub 大小与 SHA256，`SHA256SUMS` 的 11 项一致；同架构历史 `xboard-node` 附件与 `yz-agent` 字节一致。四个实际程序的构建信息与附件记录一致，均为 Go 1.27.1、Linux 对应架构、`CGO_ENABLED=0`、上述完整提交和 `vcs.modified=false`；两个核心的固定依赖正确。
- `ghcr.io/p0me1oo/yz-agent:v2.8.0`、完整来源提交标签和 `latest` 均指向 `sha256:fa77f810dd4c90b548e761937549de33f7c57251745046d8a367c5d2bb7d84fb`。amd64 清单为 `sha256:2edd6ded34e253383a8d494ba2aaff90fe5efb9c4bb3954ebd085a35feba0fa1`，arm64 为 `sha256:efb67d002e8b4a46ad036d12260866dfc70d65e8854a800992aeb00c2e853a67`；两个架构的 OCI 来源、版本、配置摘要及各 5 个镜像层已匿名核验可获取。
- 回滚基线 `v2.7.1`，固定来源 `68dd499736780dec9c23198050775b3d58ea7cc8`，镜像清单 `sha256:1283e7a566caf0c2793191270be87dd738a6c8c953b001a6e134381cb7d3c60e`，两个架构及镜像层已再次核验可获取。先更新面板 `1.56.0`，再更新全部相关 Node；服务器更新由用户执行。

| 正式附件 | SHA256 |
| --- | --- |
| yz-agent-linux-amd64（与 xboard-node 同架构附件一致） | `bce2f5fcb7357bd07314091dcc73842b410b7d124dc4a9324e8e2b351b99b391` |
| yz-agent-linux-arm64（与 xboard-node 同架构附件一致） | `039c897d76ab91b33aad100aee3ee0cb20b113522c117b52335c03de95a6dda0` |
| xbctl-linux-amd64 | `c45d46a6a8c606083ff6486110a3f89e929292ca8c23674b66e62ef7515844ea` |
| xbctl-linux-arm64 | `6b73e74078084c66fbf022fb6558e69c327b79701f2b34574b28b32c15f8be4d` |
| install.sh | `01948ac91482e83bcd71ec450a513f2bd8778d907770164641b779cfd68222c1` |

## v2.7.1 普通 WireGuard（已发布）

- 2026-10-07：[Release v2.7.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.7.1) 已发布，固定来源 `68dd499736780dec9c23198050775b3d58ea7cc8`。[正式流水线 37573559871](https://github.com/P0me1oo/YZ-Agent/actions/runs/37573559871) 完整 Linux 竞态检测、独立兼容包、安装器、固定 Mihomo `v1.19.31`、四组原生防火墙、双架构构建和镜像实际版本检查全部通过。
- 原 WG 八种核心/前置组合全部通过（268.75 秒），多落地与流量归属通过（1.37 秒）；这些 WG 回归经过新增管理包装层。sing-box 全包 582.518 秒；普通 WG 全包 7.022 秒、独立 Mihomo 两核心测试 3.191 秒。没有执行跨机测速，不把回归通过解释为所有环境的速度完全无波动。
- Release 的 12 个附件已实际下载，SHA256SUMS 的 11 项及 GitHub 附件摘要一致；四个实际程序的 Go 构建信息均为 Go 1.27.1、Linux 对应架构、`CGO_ENABLED=0`、上述完整提交和 `vcs.modified=false`。两个核心仍固定为下方版本；历史 `xboard-node` 附件与对应 `yz-agent` 附件完全一致。
- `ghcr.io/p0me1oo/yz-agent:v2.7.1`、完整提交标签和 `latest` 均指向 `sha256:1283e7a566caf0c2793191270be87dd738a6c8c953b001a6e134381cb7d3c60e`。amd64 清单为 `sha256:982f664c9da9819198bc644d020b0413a11f8ce6e9d8b34742c58cea41b609c6`，arm64 为 `sha256:1f05a78a3235c6c793110dec1eac9fe57662b0c485805915ab005e01da6b6710`；两个架构的来源、版本及各 5 个镜像层已匿名核验可获取。
- 回滚基线 `v2.5.0`（来源 `a706a22ca0ffc4ef6268a987718b9f870b7c3c4f`）仍可获取，清单 `sha256:7e7d688c41a522dc5f2ab165dab4d02e17cc1a4a5681c53fa23fcb6c1e945275`。回退前停用新增普通 WG 节点。未连接或更新生产服务器。

| 正式附件 | SHA256 |
| --- | --- |
| yz-agent-linux-amd64（与 xboard-node 同架构附件一致） | `a3f82d14d5e719e6af7a663b941d350b3d5aeed621007a613c71244d91453f5a` |
| yz-agent-linux-arm64（与 xboard-node 同架构附件一致） | `7583cc74e23e036ce0a2f811c05875bd5e22432eb1da9c562541b71af0b6e83b` |
| xbctl-linux-amd64 | `d873b71acee5d9b0382611513f1a8bd02c82938fba6b8e27804528d1ccc8c700` |
| xbctl-linux-arm64 | `0185370b9e1651e941930d95769812542317f4d51c2286f44e6c4059691eb5ea` |
| install.sh | `01948ac91482e83bcd71ec450a513f2bd8778d907770164641b779cfd68222c1` |

### 候选修正记录

- 纳入下方普通 WG 与来源策略功能，配套面板 `1.53.0`、管理端 `0.30.0`。仅修正测试客户端 UDP Bind 的选择，不修改产品转发逻辑、核心 fork 或固定依赖。
- `v2.7.0` 固定提交 `9ef99c5c123b0fa4db7e47b96cc7c768a1bb1ca4` 的 [Linux 流水线 37571609918](https://github.com/P0me1oo/YZ-Agent/actions/runs/37571609918) 在普通 WG 测试客户端备用 `ClientBind` 内发现数据竞争。该流水线失败，未生成 Release 或更新 latest；保留原标签，不覆盖。
- 上述失败流水线中，原 WG 八种中转组合、多落地流量归属及 sing-box 全包均通过，四组原生防火墙检查通过。普通 WG 测试改用标准 UDP Bind 后继续执行完整竞态检查与固定 Mihomo 实连。
- 修正后 Windows 本地 `go test -mod=readonly -race -count=2 -timeout 4m -tags "with_quic,with_utls,with_wireguard,with_gvisor,with_acme,with_clash_api" ./internal/directwg` 通过，两轮完整普通 WG 专项共 16.572 秒；未关闭竞态或指针检查。

## v2.7.0 普通 WireGuard（开发记录，纳入 v2.7.1）

- 基线 `8bf0b8e29de18838397f936ffc722312d2ad22ed`，保留原未提交的来源策略；配套面板 `1.53.0`、管理端 `0.30.0`。sing-box 固定 `v1.14.0-yz.2`，Xray 固定 `v0.0.0-20260930033643-7c5728ec7d0f`，没有修改核心 fork。
- `internal/directwg` 承担普通 WG 的身份、用户态收发、真实来源准入和 TCP/UDP 转发；所选核心负责路由与出站，原 WG 中转仍用已有路径。计费是有效负载字节，IP 额度复用既有规则。运行限制与版本条件见 [普通 WG](docs/wireguard-direct.md)。
- Windows amd64、Go 1.27、本机 LLVM MinGW 下，普通 WG 的竞态专项通过，覆盖两种核心 TCP/UDP、精确有效负载计数、实际限速、删除恢复、密钥轮换、到期拒绝、来源拦截、重复同端口重载及端口占用失败后恢复；状态测试覆盖全局设备额度、IPv6 /64、排除名单与并发准入。
- 测试曾暴露关闭限速后向底层转交空函数的问题，已修复；旧 sing-box outbound 不支持保活字段的问题在面板订阅生成中修复。上述通过结果来自修正后的重跑，不将首轮失败记为通过。
- 独立 Mihomo `v1.19.32` 对两种核心的普通 WG TCP 实连通过。首轮将本地监听存在误当成转发就绪，修正为实际回传就绪后再验证独立连接；没有修改客户端或跳过连接断言。正式流水线继续验证固定 Mihomo `v1.19.31`，增加普通 WG 场景。
- Windows 全量竞态回归中，除 sing-box 包外其余包通过。sing-box 两次在固定依赖 `github.com/sagernet/sing v0.9.0-beta.4` 的 `common/bufio/vectorised_windows.go:83` 触发 `checkptr: converted pointer straddles multiple allocations`，调用来自 Hysteria2 的 UDP 混淆发送，非普通 WG 接入堆栈。未关闭竞态检查或修改依赖规避，正式发布以 Linux 完整回归为门槛。
- Linux amd64/arm64 本地构建通过，已核对完整功能标签、固定依赖、架构、基线来源及 `vcs.modified=true`。临时产物仅用于验证，不作为正式发布附件；正式附件由固定提交的流水线生成。
- 用户已授权在确认原中转无回归后发布；发布前须通过 Linux 完整测试、固定 Mihomo、原 WG 多组合与流量归属验证。没有执行真实服务器操作。

## v2.6.0 大陆来源拦截（开发记录，纳入 v2.7.1）

- 修改基线为 `8bf0b8e29de18838397f936ffc722312d2ad22ed`，配套面板 `1.52.0`、管理端 `0.29.0`。实际仓库为 `P0me1oo/YZ-Agent`，本地目录沿用 `YZboard-Node`；两个核心 fork 与固定依赖不变。
- 普通代理入口、中转入口和非 WG 落地独立限制大陆来源，例外不绕过认证、线路权限与后续路由。WireGuard 暂不接入，不修改系统防火墙。网段缓存、更新失败和恢复规则见 [来源拦截](docs/source-policy.md)。
- 模型与来源数据专项通过，涵盖 IPv4/IPv6 例外、损坏数据拒绝、并发下载复用、更新失败保留旧库及重启缓存。服务层专项通过，覆盖首次缺库停止、恢复后启动、相同数据不重载、更新失败保留运行状态及关闭后的迟到响应。
- 两种核心的来源专项通过（Go 1.27.0、Windows amd64、完整功能标签）：VLESS、Shadowsocks、Hysteria2 的 TCP/UDP 拦截、例外放行、重复重载、恢复拦截及关闭；中转入口同时限制直出与中转，落地独立限制，例外仍遵守原线路与业务路由。最终专项用时 39.829 秒。
- 首轮 Xray Hysteria2 在重载后复用旧客户端会话时出现超时。测试调整为每次重载后建立新客户端，完整来源专项通过；未修改核心来保证旧会话无中断，也不承诺已有连接立即服从新策略。
- 2026-10-07：来源数据、模型、服务、面板通信、Xray 和 sing-box 共 6 个受影响包的完整回归通过；sing-box 用时 645.474 秒。执行命令为 `go test -p 2 -mod=readonly -count=1 -timeout 20m -tags "with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api" ./internal/sourcepolicy ./internal/model ./internal/service ./internal/panel ./internal/kernel/xray ./internal/kernel/singbox`。这是 Windows 本地回归，不代表 Linux 运行测试或真实服务器联调。
- Linux amd64/arm64 完整功能构建通过，产物位于 `D:/codex-tmp/yz-source-policy-20261006/`。已核对两个程序的目标架构、`CGO_ENABLED=0`、完整功能标签、固定核心依赖及来源提交；均为上述基线加未提交修改（`vcs.modified=true`），仅用于本地验证，不作为正式发布来源。amd64 SHA256 为 `942707bc7482d257c8804ad5e5c4c83b34f3430bd94bd5f817afaca023935f9b`，arm64 为 `62731aa60966c1fe6c44a861b0be5dd52af77197ee364e8e19bb17d8e50d1543`。
- 当前未提交、未发布；本地测试使用回环监听、临时身份与文档保留网段，未连接真实服务器。测试进程已退出，保留构建产物供复核；自动审批拒绝了本次 Go 临时目录的递归清理，临时目录与诊断日志暂时保留，不记为已清理。

## v2.5.0 Xray 直接接入系统 WG

- 2026-10-05：[Release v2.5.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.5.0) 已发布并核对为最新正式版，固定来源 `a706a22ca0ffc4ef6268a987718b9f870b7c3c4f`。[正式流水线 37273692140](https://github.com/P0me1oo/YZ-Agent/actions/runs/37273692140) 完整 Linux 竞态回归、Mihomo 联调、四组防火墙、安装器、双架构构建、镜像实际版本与 Release 全部通过。
- 12 个附件下载后均匹配 GitHub 大小与 SHA256，11 条校验清单一致；同架构兼容名称与主程序字节一致。四个程序实际构建信息与附件记录一致：上述固定来源、`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64，主程序的两个核心固定依赖及普通 TCP 默认设置正确。
- 正式主程序 SHA256：amd64 `8565636dd5952e35bcf3d03460b8664fca37f7f36e292ed3d5f5996d19a0bee7`；arm64 `134184c593cd9aa78c23f82269cdae357cfeb3967ebae9aef5a8fd515dcfdd83`。
- `ghcr.io/p0me1oo/yz-agent:v2.5.0` 与 `latest` 均为清单 `sha256:7e7d688c41a522dc5f2ab165dab4d02e17cc1a4a5681c53fa23fcb6c1e945275`；amd64 为 `sha256:be5d37cb5a2f56cab2b4974e91636242d9c28d49ea2841f1f3e2212abd803bc2`，arm64 为 `sha256:a571dbd32bc21fdcd44b48d4031c77f3d2f374baeaf3bbd9d951aa70bd9e7cd0`。两个架构的 OCI 来源、版本、配置摘要及全部镜像层可获取性已匿名核验。
- 回滚基线 `v2.4.3`，双架构镜像 `sha256:668c74b45d6600803c31b8d95f58fec41cf3b4d4d7459d25d8df49ef26c5945c` 已再次核验可获取；回滚前先将两端 MTU 调回不大于 1420。
- YT-HK → DGN-HK 跨机新旧对照及 MTU 验证完成，完整数据见 [测速报告](docs/wireguard-benchmark-20261005.md)。新旧约 83–96 Mbps，没有明显提速证据；新方案下载 CPU 时间较低，上传接近。1420 正常，1500 的大流量均超时；sing-box 一次丢 1/100 个 UDP 包，复测 0/100，原失败记录保留。
- 两台服务器的本次进程、程序、日志、临时密钥及专用目录已清理，端口 49183 释放；无命名网络空间及宿主 TUN 残留。YT-HK 原有 yz-agent 进程及既有监听仍在。生产实例未升级；部署时先更新前置、落地 Node，再更新面板，默认继续使用 1420。

- Node 基线 `5cfdf30a8df939384bc12ff666c1d59a7b2f6e44`，保留固定 Xray、sing-box 依赖；本次不修改核心 fork。
- Linux Xray 出站使用原核心 SOCKS 出站和线路计数，创建连接时进入该线路独立网络空间；落地在同一空间监听并直接交给本实例调度器。移除第二个 sing-box 实例和本机代理端口，隧道协议与 `v2.0.0` 以来的系统 TCP WG 相容。
- 配套面板 `1.46.0`、管理端 `0.23.0`；MTU 默认 1420，允许 1280–1500，已有配置不自动覆盖。大于 1420 的值需要前置与落地都更新，1500 不代表性能更高。
- 2026-10-05 YT-HK Linux 实测：四种核心组合、VLESS/HY2 两种入口共八组通过（289.03 秒），覆盖 TCP/UDP、用户增删、重复重载、停用恢复、固定端口改 MTU 及落地重启；两种入口核心的多落地隔离与流量检查通过（1.53 秒）。DGN-HK 的并发网络空间、BBR、TCP/UDP、错误密钥、端口占用回收与恢复四项通过。Windows 模型及 Xray 包完整测试通过。
- 开发过程中测试发现并修正三处接入问题：落地缺失核心上下文、UDP 回包未预留 SOCKS 包头空间、失败拨号返回空连接计数包装时误关闭。未跳过失败路径，以上完整组合在修正后重新通过。

## v2.4.3 VLESS 前置断线探测

- 在首轮配置调整基础上，增加 Node 模块默认运行设置 `multipathtcp=0`，恢复普通 TCP 默认监听，避免 Go 1.27 默认多路径监听拒绝 `TCP_USER_TIMEOUT`。显式多路径设置仍可覆盖默认值；面板、主控协议及两个核心 fork 不变。
- 程序入口和 Makefile 版本同步为 `v2.4.3`，已核对本地及远程标签未占用。单独的 `Linux socket check` 工作流只接受完整提交，用于快速核对监听协议和实际参数，不发布产物，也不替代正式发布的完整回归。
- 发布前 [Linux socket 检查 37262410411](https://github.com/P0me1oo/YZ-Agent/actions/runs/37262410411) 通过，固定验证来源 `036210b8060ec1665937968bca5755c964507a2e`。Go 1.27.1、完整功能标签和竞态检查下，默认监听协议为普通 TCP，实际监听及接入 socket 的等待参数均为 60000 毫秒，保活开关、30 秒首次探测与 10 秒间隔全部通过；显式多路径选择仍可覆盖默认值。
- 修正后的 Windows Xray 包完整测试通过。运行参数及适用范围见 [设备计数](docs/device-counting.md#v243-前置断线探测)。
- 2026-10-05：[Release v2.4.3](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.4.3) 已发布并核对为最新正式版，固定来源 `329053fd3c9b4d00783102ce1a95334492f5f0f2`。[正式流水线 37262566798](https://github.com/P0me1oo/YZ-Agent/actions/runs/37262566798) 全部通过，包含 Linux 完整回归、实际连接参数、双核心与 Mihomo 联调、四组防火墙、双架构构建、镜像及 Release。
- 12 个附件的大小与 GitHub SHA256 全部一致，校验清单的 11 项全部匹配；兼容名称与主程序字节一致。四个程序的实际构建信息与附件记录一致，来源为上述提交、`vcs.modified=false`、`CGO_ENABLED=0`，目标为 Linux amd64/arm64，核心固定依赖正确，主程序包含普通 TCP 默认设置。版本由流水线实际执行 amd64 程序及两个架构镜像核对；不以构建信息是否包含链接参数作为版本依据。
- `ghcr.io/p0me1oo/yz-agent:v2.4.3`、`latest` 和完整来源提交标签均指向 `sha256:668c74b45d6600803c31b8d95f58fec41cf3b4d4d7459d25d8df49ef26c5945c`。两个架构的版本、OCI revision、配置摘要及所有镜像层可获取性已核对。回滚版本 `v2.4.1` 的双架构程序和镜像仍可获取，镜像摘要为 `sha256:0227d1383f88ff3cc11ac4fd4d12622960a189b8cd5743ba5640c044c1207e0f`。
- 本次无需更新面板或核心依赖，未连接生产服务器，也未验证真实手机切网后的释放耗时。升级后仍需观察旧来源是否释放，不承诺固定 60 秒恢复。

## v2.4.2 VLESS 前置断线探测（失败验证，未发布）

- 固定标签来源 `ec49f3ebd555c6731a104b52c15bb6ab0c84305f`，修改基线 `54e827dc16d895653eaccca2c393c847e913462b`。2026-10-05 [正式流水线 37260473483](https://github.com/P0me1oo/YZ-Agent/actions/runs/37260473483) 在 Linux socket 检查失败：实际接入连接的等待参数为 0，预期 60000 毫秒；构建、镜像与 Release 阶段均未执行。标签保留用于审计，未发布此版本。
- [独立定位检查 37261774257](https://github.com/P0me1oo/YZ-Agent/actions/runs/37261774257) 确认配置解析值为 60000，但多路径监听设置参数时报 `protocol not available`，读取监听参数时报 `operation not supported`。修正纳入 `v2.4.3`，未删除或放宽失败的连接参数断言。
- 由 Node 为面向用户的 Xray VLESS TCP 入口设置空闲 30 秒后探测、每 10 秒重试、Linux 未确认数据等待上限 60000 毫秒。正常闲置连接继续保留，关闭时沿用原有设备名额回收和跨节点同步。
- 兼容关系沿用 `v2.4.1`。面板接口、管理端、SS 内部落地与 sing-box 不变，固定依赖仍为 `YZ-sing-box v1.14.0-yz.2` 和 `YZ-Xray-core v0.0.0-20260930033643-7c5728ec7d0f`；不修改两个核心 fork。适用传输和等待时间的限制见 [设备计数](docs/device-counting.md#v243-前置断线探测)。
- 新增配置回归在旧代码上失败，确认 Xray 实际读到的入口参数未开启断线探测。修改后 Go 1.27.0、Windows amd64、完整功能标签下，Xray 包完整测试通过；服务、控制平面和面板通信的设备/实时快照专项通过；双核心的中转授权、重启、重复重载、失败恢复及关闭回收专项通过。
- 新增真实核心联调使用本机回环地址启动 Xray VLESS 前置和 sing-box SS 落地。健康连接闲置 65 秒后仍能通信，重复重载后新旧连接可用，全部关闭后来源与连接数归零，再次连接正常；测试身份仅存在于内存和自动清理的临时目录。
- 首轮 Linux amd64/arm64 完整功能构建通过，构建时的源码标识为上述修改基线、`vcs.modified=true`，只用于本地验证，不作为正式发布产物；文件位于 `D:/codex-tmp/yz-vless-health-20261005/build/`。本机没有 Linux 运行环境，随后正式流水线的 socket 参数检查失败；未将 Windows 测试或交叉构建视为 Linux 参数生效的证明。

## v2.4.1 设备计数与快照续期

- 2026-10-04：[Release v2.4.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.4.1) 已正式发布并核对为最新正式版，固定来源 `488d05c3e43c022e41372cce0c19d78459febf5a`，配套面板 `v1.39.1`。
- [正式流水线 37208479669](https://github.com/P0me1oo/YZ-Agent/actions/runs/37208479669) 全部通过：Linux 完整竞态检查、兼容依赖、安装器、Mihomo 联调、四组原生防火墙、双架构构建、镜像和 Release。
- 12 个附件已下载，全部匹配 GitHub 大小与 SHA256，11 条 `SHA256SUMS` 一致；同架构兼容名称与主程序字节一致。实际程序构建信息与附件记录一致，均为上述固定来源、`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64，两个核心固定依赖与源码一致。流水线实际运行两个架构镜像确认版本与来源。
- 正式主程序 SHA256：amd64 `0e7436ea1d0768132e17bbf0552cce494d722e2c3027c1404ec460a379146b34`；arm64 `5818c22fa13109e49b9e9cd4136e25905407b36e52429b69f9fea947fd32fd29`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.4.1`、`latest` 和完整来源提交标签均为清单 `sha256:0227d1383f88ff3cc11ac4fd4d12622960a189b8cd5743ba5640c044c1207e0f`；amd64 为 `sha256:72edc1fefed0f789ceaefcaee64ff41c2c728e0fff48b10b7f8fdb53ce07ee36`，arm64 为 `sha256:3dfd37450945ceb0bac5989a18b2236ecc1468bfd4b56ad6d31bae4894bb0186`。三个标签、两个架构的 OCI 来源和版本及镜像层已匿名核验。
- 上一版 `v2.4.0` 的 Release 与镜像仍可获取，镜像清单 `sha256:fffe4623b38ba8f3fdb8b00f5e448654a6ec5b56edce0c99a1f39bde1b5654f2`；两个架构及镜像层已匿名核验。未连接或更新服务器；部署时先更新面板，再更新 Node，用户无需强制刷新或重新导入订阅。

- 修改基线 `ce92fc0290387e46584d7c4fdc75263f599466f0`，配套面板修改基线 `abde6eb1dd99e9d64837efb39520245d86ec1f22`。修改前已核对远程标签，`v2.4.1`、面板 `v1.39.1` 未占用。
- Xray 统一实际连接记录，修复设备上限变更后的漏算与关闭残留；记录按用户独立加锁，保持准入与登记连续。三个新增回归在旧代码上失败，包含并发变更后的残留计数。
- 配套面板 `1.39.1` 每十秒续期稳定设备名单，Node 保留相同有效版本续期、旧版本拒绝和三十五秒失联过期。详见 [设备计数](docs/device-counting.md)。
- 管理端和两个核心固定依赖不变，无核心源码、通信格式或流量结算变更；程序入口与构建默认版本均为 `v2.4.1`。
- Go 1.27.0、Windows amd64、完整功能标签下，普通全库及 Xray、服务、控制平面、面板通信和机器管理五包完整竞态检查全部通过。首次普通全库检查在 sing-box 包触发五分钟时限；单独复测 VLESS/Hysteria2 与两种落地核心的四组中转通过。普通全库按仓库既有二十分钟时限复跑通过，sing-box 包用时 `567.732` 秒，包含双核心中转、用户与路由热更新、重载、重启恢复及流量检查。准确命令与环境见 [设备计数](docs/device-counting.md#本地检查命令与环境)。
- Linux amd64/arm64 完整功能构建通过，实际产物均为 `CGO_ENABLED=0`、对应 Linux 架构，固定核心来源为 `YZ-sing-box v1.14.0-yz.2` 和 `YZ-Xray-core v0.0.0-20260930033643-7c5728ec7d0f`。本地构建记录的源码提交为上述 Node 基线，`vcs.modified=true`，包含未提交修复，不作为正式发布来源。程序位于 `D:/codex-tmp/yz-device-resume-20261004/build/`。
- 发布前本地验证程序 SHA256：amd64 `217b907d818b4eb43db91edb5a3fc7ca3711a8c0e29437b5973e2d0aeb6b252f`；arm64 `7ae2ae7f338d598a379b8518bb0225fa0792c2162b6377a505d86eee936d4bba`。本地阶段为 Windows 测试及 Linux 交叉构建，正式 Linux CI 与发布产物以上方记录为准，未执行真实服务器测试。

## v2.4.0 展示状态按需上报

- 开发基线 `a43d54f580f9d1d6aa2c38243aeab4e4bba611a9`，配套面板 `1.38.0`，两个核心固定依赖及管理端不变。
- 根据主控确认中的短租约决定展示采样：有人查看时每秒采样负载和详细指标，无人查看时约每 60 秒采样；用户实时网速仅在用户页面需要时发送。设备、在线、连接统计、核心控制和可靠流量保持原路径。
- 初次连接、旧面板或租约过期退回完整采样；机器声明新能力后可只发送空心跳，仍保留在线与历史记录。先升级面板再升级节点，只升级一端不代表已减少上报。
- 本地完整功能标签下，面板通信、控制平面、服务和机器管理四包普通测试通过；按需采样、共享连接确认隔离、HTTP 回退、错误确认和旧端恢复均有回归。初版测试夹具未初始化连接快照导致失败，补齐采样夹具后通过，未削弱断言。
- 首次并发检查因环境默认 `CGO_ENABLED=0` 未能启动；使用 D 盘现有编译器开启 CGO 后，四个受影响包的竞态检查全部通过。
- 2026-10-02：[Release v2.4.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.4.0) 已发布并核对为最新正式版，固定来源 `138957fc08ae2d2f03ddb5130b6b3fce75a4fc98`。[正式流水线 37022056893](https://github.com/P0me1oo/YZ-Agent/actions/runs/37022056893) 的完整 Linux 竞态、四组原生防火墙、Mihomo 联调、双架构构建、镜像及 Release 全部通过。
- 12 个附件全部匹配 GitHub 大小及 SHA256，11 条 `SHA256SUMS` 一致，同架构兼容名称与主程序字节一致。实际程序构建信息与附件记录一致，均为上述固定来源、`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64，两个核心固定依赖与源码一致。
- 正式主程序 SHA256：amd64 `a865e897b346ff6f0b5a7bca9c36a5d4fcebf9f59d0be077152b7491b01dfde3`；arm64 `3eaec3bc20be621a20b17de25f27898f6e493d952540ae4a405971fd6e5bb616`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.4.0` 与 `latest` 均为 `sha256:fffe4623b38ba8f3fdb8b00f5e448654a6ec5b56edce0c99a1f39bde1b5654f2`；amd64 为 `sha256:854525b7bffafc73758fa82ec4e6faf44724dee651221b705f68e6018df1fb6f`，arm64 为 `sha256:cb3133035361ede49cd09a8c42994980b0387520830b223ac3f908ea678ea3ef`。两个架构的 OCI 来源、版本及全部镜像层匿名可获取均已核验。
- 配套主控已更新到 `1.38.0`，节点尚未部署。只升级主控时整机 CPU 两分钟采样为 56.83%，更新前为 55.87%；节点仍完整上报，不能据此宣称优化收益。待确认节点升级范围后，先单机验证再逐台升级；上一版为 `v2.3.1`。

## v2.3.1 中转线路权限修复

- 2026-10-01：[Release v2.3.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.3.1) 已发布并核对为最新正式版，固定来源 `a78ae6b8b40b6b63d7340d4a86df06631b4989e7`。配套面板 `1.37.1`、管理端 `0.18.0`，保留之前的网速上报、自动端口放行等修改，两个核心固定依赖不变。
- [正式流水线 36871569301](https://github.com/P0me1oo/YZ-Agent/actions/runs/36871569301) 全部通过：Linux 完整竞态测试、兼容依赖、安装器、Mihomo WG 联调、四组原生防火墙、双架构程序与镜像构建。四组 VLESS/HY2 入口撤权测试、旧实例撤权和旧快照保护均在正式 Linux 检查中通过。
- 12 个 Release 附件已下载，全部匹配 GitHub 附件 SHA256，11 条 `SHA256SUMS` 一致；两个架构的兼容名称与主程序字节一致。实际程序内嵌信息与发布构建记录一致，均为上述固定来源、`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64；流水线实际运行两个架构镜像确认版本 `v2.3.1` 与来源。
- 正式主程序 SHA256：amd64 `02662c808301f8d5d9b6e5571241ae4a683ef593d2a4100930b2cc88a081a122`；arm64 `1e7fafd23bb18eba3943ba676f7ad6337d03d0bff6959f4e84c071c9f2bac9a3`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.3.1`、`latest` 和完整来源提交标签均为 `sha256:5118a3539bfbb6bf131f43ba65133c1bc5f219fe100b93cae9d5e8bea67355af`。amd64 为 `sha256:caf9331fcc59917184c3398dd1c5eebaee71e87204c4d3c738b7e65bafed2e36`，arm64 为 `sha256:b7ebb17283d652be9ae4d34f74a0ed7d3db1c6948865c6174eab92c8f9c31556`；匿名获取及两个架构的 OCI 来源、版本均已核验。
- 回滚版 `v2.3.0` 的 Release 及镜像仍可获取，镜像摘要 `sha256:d0f127fe3eaf9da848e0408ab3e708218e1e48e1330dc4872ecc22570311cb02`。先更新 Node、再更新面板；两端配套完成撤权修复，回滚任一端可能恢复旧行为。未连接或更新服务器。

### 发布前本地验证记录

以下保留发布前的本地结果，包括 Windows 扩展检查限制；正式 Linux 发布检查与产物以上方记录为准。

- 修改基线 `38448a6b5e19c3d531fa277cf0c42b709fd21b26`，是上一版正式源码后的发布文档提交，业务源码未变；配套面板 `1.37.1`，管理端仍为 `0.18.0`。已核对远程标签，`v2.3.1` 尚未占用。
- 实现逐用户线路认证与撤权关闭，拒绝旧配置和旧会话越权使用落地。Node 模型、快照摘要、用户同步以及两种核心适配层共同处理线路列表；详情见 [中转线路权限](docs/relay-route-permissions.md)。
- 核心依赖保持 sing-box `v1.14.0-yz.2`、Xray `v0.0.0-20260930033643-7c5728ec7d0f`；无本地核心替换或核心源码变更。
- Xray/sing-box、VLESS/HY2 四组本机真实核心及竞态测试通过，验证旧配置重连、旧会话请求、已有 TCP/UDP 撤权关闭、保留线路、恢复、空权限和重启。补测旧 Xray 实例撤权及重复快照不重启。
- Windows、Go 1.27.0 下执行完整包测试，除 sing-box 测试夹具分配到系统保留的 UDP 端口外，其余包通过。测试节点和回包服务改为同时分配可用 TCP/UDP 端口后，ECH 中转、普通中转、VLESS 传输、路由条件和受影响的 WG 用例全部复测通过；没有跳过或削弱断言。完整功能标签为 `with_quic,with_utls,with_wireguard,with_gvisor,with_acme,with_clash_api`。
- 竞态检查：`go test -race -p 1 -mod=readonly -tags '<上述完整标签>' ./internal/kernel ./internal/model ./internal/controlplane ./internal/service -count=1 -timeout 10m` 完整通过；两种核心包使用相同选项和 `-run 'TestRelay|TestConnTracker|TestLimitDispatcher|TestXrayUpdateUsers'` 通过。并行链接曾因本机内存不足主动中止，改为串行完成上述检查。
- 扩展竞态检查未通过：`TestHysteria2ECHRelayRuntime/xray/xray/salamander=true` 在现有依赖 `github.com/sagernet/sing v0.9.0-beta.4` 的 `common/bufio/vectorised_windows.go:83` 触发 `checkptr: converted pointer straddles multiple allocations`。未关闭指针检查、修改依赖或将失败记为通过；对应普通模式全部通过。本轮未执行完整 Linux 竞态检查或真实服务器验收。
- 本地 Linux amd64、arm64 完整功能构建通过；实际来源为上述基线加工作区修复（`vcs.modified=true`），版本 `v2.3.1`、`CGO_ENABLED=0`，两种核心依赖均与记录一致。这些程序仅用于开发验证，不作为正式发布附件。SHA256：amd64 `465f0b18acb7b55b02b8a339f079e7e790f940e4f6a8cac65fc15dd395c26073`；arm64 `b2129142522f437c7c65b726da35c711f86bc84691f8754aa9c3de8dbdddf168c`。
- 未发布、未连接或更新服务器。先升级 Node 再升级面板，两端配套才完成修复；旧面板缺省线路字段继续按旧规则工作。

## v2.3.0 移除中转来源限制与用户实时网速

本版纳入下方原计划 `v2.2.0` 的全部网速改动；不单独发布 `v2.2.0`。先升级 Node，再升级面板，可由新版 Node 在旧面板下先完成普通端口放行和旧来源规则清理。

- 2026-10-01：[Release v2.3.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.3.0) 已发布并核对为最新正式版，固定来源 `b55ff8c277409a9cae5cf704287a5bffaeaad374`。配套面板 `1.37.0`、管理端 `0.18.0`；核心依赖保持 sing-box `v1.14.0-yz.2`、Xray `v0.0.0-20260930033643-7c5728ec7d0f`。
- [正式流水线 36861353168](https://github.com/P0me1oo/YZ-Agent/actions/runs/36861353168) 的完整 Linux 竞态检测、兼容包、安装器、Mihomo WG 联调、四组原生防火墙、双架构程序和镜像构建全部通过。四组防火墙测试覆盖 UFW/firewalld 与 nftables/iptables，实际验证旧来源规则恢复普通放行及停止清理。发布前本地服务、模型、面板通信和防火墙四个包回归亦通过。
- 12 个 Release 附件已下载，全部匹配 GitHub 附件 SHA256，11 条 `SHA256SUMS` 一致，同架构兼容名称与主程序字节一致。实际程序内嵌构建信息与发布的构建记录一致，均为上述固定来源、`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64，两个核心固定依赖正确。
- 正式主程序 SHA256：amd64 `69974888ca41bd9738c35e111df087e9b1e4cceb71f1c3d9d8ed977fd898e7c3`；arm64 `9caf608469bfe1e38fbea27342f76f36b66d4f86acdc6dfd5372d22568cf17c0`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.3.0`、`latest` 和完整来源提交标签均为 `sha256:d0f127fe3eaf9da848e0408ab3e708218e1e48e1330dc4872ecc22570311cb02`；amd64 为 `sha256:fb6b2648765742861f3be3bf6c895e1d412274d722234fb824a525f90bb1af94`，arm64 为 `sha256:f79053c5958025ea39719b6dd318483abb083e69ea24aa8beca8b8c0b231320c`。匿名获取与两个架构的 OCI 来源、版本均已核验，流水线实际运行两个架构镜像并确认版本。
- 本地附件核验首次错误假定构建信息会保留链接参数，实际输出不包含这些参数；改为逐项匹配发布构建记录，并核对流水线中程序的实际版本输出后通过。未修改程序或正式测试。
- 回滚基线 `v2.1.0` 的 Release 附件及镜像仍可获取，镜像摘要 `sha256:ee2221870645e670fb0eb6806593421e93c0438d4661c04c71c5913ca6901a88`。回滚会恢复旧来源限制行为，须配套评估面板版本和规则。未连接或更新生产服务器。

### 开发阶段记录

以下保留发布前的本地验证过程；“未发布”等状态只指当时，正式来源与产物以上方记录为准。

面板 `1.37.0`、Node `v2.3.0`、管理端 `0.18.0` 移除自动来源 IP 白名单、出口核对、手动确认和待确认提示，恢复已有自动端口放行。中转绑定、运行开关和端口跳跃不变。

必须配套更新节点程序：只更新面板不能清理旧节点的来源规则。新版 Node 忽略旧面板来源策略；先建立普通放行，再清理本实例旧来源规则，写入失败保留旧规则并重试。保留旧规则格式读取与清理代码，不认领手工或其他实例规则。没有启用 UFW/firewalld 的环境仍不自动安装或启用防火墙。

以下旧版本说明保留为历史记录，不代表新版行为。本次未发布、未操作服务器。

最终本地验证：完整功能标签下服务、模型转换、面板通信、防火墙四个包回归通过；Linux amd64、arm64 构建及 Linux 防火墙测试程序交叉编译通过。固定核心依赖不变，来源为当前提交加原有网速改动与本次删除功能改动（vcs.modified=true）。未执行真实 Linux 防火墙运行验收。配套面板完整回归 431 项、4,682 次断言通过，产物摘要见面板 YZ_COMPATIBILITY.md 本次记录。

## 用户实时网速开发记录（原计划 v2.2.0，已合入 v2.3.0）

- 开发基线 `7187f65f4d2772b5dd82f2506b53b44557b3290f`，配套面板 `1.36.0`、管理端 `0.17.0`。正式核心依赖保持 sing-box `v1.14.0-yz.2`、Xray `v0.0.0-20260930033643-7c5728ec7d0f`。
- 在 Service 中复用累计流量采样，状态新增可选 `user_speeds`，按用户编号对应 `[上传字节/秒, 下载字节/秒]`。省略表示无有效采样，空对象表示全部零速。方向为用户视角，不应用计费倍率，不保存历史。
- 进程启动、采样失败、计数回退或超过五秒采样间隔后重新建立基准。可靠流量批次、补报、连接数和双核心运行保持原路径。
- 新 Node 对旧面板仍走既有兼容路径；完整网速显示需要上述配套版本。当前未发布，未连接真实服务器。
- 本地完整功能标签的服务、面板通信、流量统计包回归通过。Linux amd64、arm64 构建通过，实际产物均为 `CGO_ENABLED=0`，来源为上述基线加本次工作区修改（`vcs.modified=true`），核心固定依赖与前版一致；不是正式发布产物。
- 最终网速专项和两种核心统计专项通过，覆盖真实采样间隔、新用户、空快照、重复时间、失败恢复、计数回退、计费不被网速采样清空，以及双核心停止/启动、重载后的累计流量连续性。命令为 `go test -p 1 -mod=readonly -timeout 5m -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' -run 'TestUserSpeed|TestXrayGetUserTraffic|TestXrayTrafficKeeps|TestConnTrackerRoutedConnectionTracksTraffic|TestConnTrackerPacketCopyPreservesCounters|TestKernelTrafficSurvivesRestart' ./internal/service ./internal/kernel/xray ./internal/kernel/singbox`，三个包均通过；本轮未运行完整 `./...` 或 Linux 竞态检测。
- 本地构建 SHA256：amd64 `66a46652eac53086dc0efe86fc7eb93f1943a33509a4d6b0f418319bd218d20d`，arm64 `a9412878c4f2d5e19fe8d7c845015ace6854b113b6c21716acd03bf5a4237b00`。保留在 `D:/codex-tmp/yz-user-speed/`，仅用于本次验证；本功能尚未真实服务器联调或发布。

## v2.1.0 内置中转来源防火墙

- 开发基线 `574841029367da9fd7e0a999c8b76c74286a4a02`，配套面板 `1.35.0` 和管理端 `0.16.0`。保持当前固定核心依赖和系统 WG 格式。
- 新增落地来源策略、按中转目标回报的系统选路地址，以及待确认/规则失败告警；旧面板未下发来源策略时不会自动为绑定前置的落地新增全开放规则。
- 防火墙专项及服务专项通过，覆盖双栈来源、地址改变、旧全开放规则替换、重复同步、错误保持、运行中新增冲突、分批启动、相邻范围恢复和正常清理后回滚旧格式。Windows 下未执行原生 Linux 防火墙验收或竞态检测。
- Windows 完整功能标签回归使用 `go test -p 1 -mod=readonly -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./...`。除 sing-box 整包触发默认 10 分钟超时外，其余包通过；sing-box 使用相同标签单独加 `-json -timeout 20m` 复测通过，109 项测试、144 个子用例，耗时 641.241 秒。最终包含“无旧规则的待确认落地与普通节点共用端口”保护，防火墙整包回归通过。
- 开发阶段源码的 Linux amd64、arm64 完整功能构建通过，均为 `CGO_ENABLED=0`。实际依赖仍为 sing-box `v1.14.0-yz.2` 和 Xray `v0.0.0-20260930033643-7c5728ec7d0f`；来源为上述开发基线加当时未提交修改，`vcs.modified=true`，不是正式发布产物，也不包含随后原生验收发现的兼容修正。
- 本地产物 SHA256：amd64 `c10f58cf2eec0159c46f5f50f7e54a5f16d576484e65938b761d1f18f5266881`；arm64 `540ee9effebc4dc0c592f0b63ae3b43cbed9be217dd81be888b77ecc06900d00`。
- 发布前原生验收发现 UFW 精确 IPv6 来源不一定带 `(v6)` 标记，以及 firewalld 的 `--get-target`、`--get-ports` 仅支持永久配置。修复来源解析并改查当前运行区域与服务配置；补充回归通过。隔离环境补齐 `/dev/stdin` 等设备后，四组 UFW/firewalld 与 nftables/iptables 的完整原生验收通过，覆盖双栈 TCP/UDP 来源允许与拒绝、旧规则替换、重载与异常退出恢复。上面的摘要仅对应早期本地验证产物。
- 正式标签固定来源 `f687dbfd8fc2c4f2940f9cbb4d0affc2795a405b`；[正式流水线 36792771602](https://github.com/P0me1oo/YZ-Agent/actions/runs/36792771602) 的完整 Linux 竞态检测、兼容包、安装器、Mihomo WG 联调和四组原生防火墙全部通过。此前失败的检查保留记录，不将发布前过程写成一次通过。
- 发布完成（2026-10-01）：[Release v2.1.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.1.0) 已核对为最新正式版；正式流水线的双架构构建、运行版本检查、镜像与 Release 全部通过。12 个附件已下载并核对 GitHub SHA256，11 条 `SHA256SUMS` 全部匹配，同架构兼容名称与主程序字节一致。实际程序与构建记录均为上述固定来源，`vcs.modified=false`、`CGO_ENABLED=0`、Linux amd64/arm64，固定核心依赖不变。
- 正式主程序 SHA256：amd64 `92215b45aa91db6201313e68a4ce9a6c4d6b6dcf8d01629608edcea9c61e04b9`；arm64 `fe8fce81299870627c389e75f75c21191a9e7d459efc67816ee3e1d0cda4de60`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.1.0`、`latest` 和完整来源提交标签均为 manifest `sha256:ee2221870645e670fb0eb6806593421e93c0438d4661c04c71c5913ca6901a88`；amd64 为 `sha256:2c4daacb5d64f1646a153015e822eeec545ed7a97527821b06a05228774d18d0`，arm64 为 `sha256:c36eb7fcab37e958eb5fa1acef093f94446f52578af69071db92ec3979199718`。匿名读取和两个架构的 OCI 来源、版本均已核验。
- 由用户先更新面板 `1.35.0`，再更新前置，等待出口回报并处理待确认来源后更新落地。旧 WG `1.x` 仍需双端迁移，不能与 `2.x` 混用。回滚基线 `v2.0.0` 的 Release 附件仍可获取；回滚前先由新版正常停止并完成来源规则清理。未连接或更新生产服务器。

## v2.0.0 系统 TCP WG 中转

- 修改范围仅为 Node；面板沿用现有 WG 参数，Linux 自动切换系统 TCP。内部连接格式改变，入口和落地必须一起升级，旧版不能混用。
- sing-box 与 Xray 的正式依赖不变；新增的运行层使用独立网络空间、TUN 和现有 wireguard-go 依赖，不修改宿主默认路由。包含下节 `v1.26.2` 误重载修复。
- 双核心八组互通与重载、mihomo TCP／UDP、多落地计费及 DGN-HK 真实 BBR 套接字验证通过，详情和权限要求见 [系统 WG 说明](docs/system-wireguard.md)。跨机速度未作对照，不承诺具体提速幅度。
- 发布完成（2026-10-01）：[Release v2.0.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v2.0.0) 已核对为最新正式版，固定来源 `5688d6ed596cf9e7be7f49f25b4432390f081b6e`。[正式流水线 36771738458](https://github.com/P0me1oo/YZ-Agent/actions/runs/36771738458) 的完整 Linux 竞态、兼容包、安装器、mihomo 联调、双架构构建、镜像运行版本及 Release 全部通过。前置开发流水线的测试已通过，随后取消重复构建，由正式标签流水线完成交付。
- 12 个附件全部下载并通过 GitHub SHA256，11 条 `SHA256SUMS` 全部匹配；同架构兼容名称与主程序字节一致。实际程序及附带构建记录的来源一致，`vcs.modified=false`、`CGO_ENABLED=0`，固定核心依赖不变。主程序 SHA256：amd64 `26d8488fb31a7b33b76fa2143bfeb588ea55d0f1c2baa2c80516738f4640d4aa`，arm64 `f28bbf4df6f1bf36517f78cf4f76e038d6016d12f4c14dc53de47f569ee9a7c2`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v2.0.0`、`latest` 和完整来源提交标签均为 manifest `sha256:af311ee077023fec093174db195ea5c955fb47636136cfe7d63b29c1172a7b25`；amd64 为 `sha256:e1ebbd058e37532812d7e12f5574d80ea1fc3d6a3146091c2cf54ff21ccba7dd`，arm64 为 `sha256:0188e84c581fb9993e514c1f4b20f949ca80352edfc1447191f8320498b505a6`。匿名读取、两个架构的 OCI 来源与版本均已核验。
- 升级由用户在服务器执行：先落地、再入口，两端均运行 `yz-agent upgrade`，然后用 `yz-agent version`、`yz-agent service status` 确认。两端版本不一致期间 WG 不可用；回滚基线 `v1.26.2` 也必须两端同步回滚。不需要更新面板或重建节点；未代用户更新生产服务器。

## v1.26.2 配置误重载修复

- 紧急修复基于已发布 `v1.26.1` 的运行代码，只修复机器模式配置复制时空列表变成空值的问题，避免相同配置反复触发核心重建；不包含上节系统 WG 改造。修复源码与回归测试已同步回当前开发目录。
- 配套面板 `1.33.2`、管理端 `0.14.0`；已有 `1.33.0`／`1.33.1` 面板无需为此修复升级。协议和数据结构保持兼容，Xray 仍固定为 `v26.9.3` / `7c5728ec7d0f6deb2facac71f4187bbd76acbb6f`，sing-box 仍为 `v1.14.0-yz.2`。
- 原代码本地复现：同一配置与用户经过三轮实时推送、HTTP 拉取，触发六次重载；修复后为零，真正修改端口仍只重载一次。两台机器的只读日志在同一完整小时各出现 24 次 Xray 核心重建，服务进程没有自动重启。详见 [排查与修复说明](docs/realtime-snapshot-disconnect.md)。
- 本地 Windows Go 1.27.0 正式功能标签全量测试 22 个测试包通过。Git Bash 的安装路径和名称迁移测试失败于符号链接的 `readlink` 断言，相关源码未修改；同版本 Linux 发布流程全部通过，包括 20 个安装目录场景、68 个名称迁移场景。
- 发布完成（2026-10-01）：[Release v1.26.2](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.26.2) 当时为最新正式版，固定来源 `7bafc1381d66d8c3c114cbbf73a5cb1bdb953c79`。[工作流 36762012566](https://github.com/P0me1oo/YZ-Agent/actions/runs/36762012566) 的完整 Linux 竞态检测、兼容包、安装器检查、双架构构建、镜像运行版本校验和 Release 全部通过。
- 12 个附件全部下载并与 GitHub SHA256 匹配，11 条 `SHA256SUMS` 全部通过，同架构程序与兼容名称文件字节一致。四份程序的实际来源均为上述完整提交，`vcs.modified=false`、`CGO_ENABLED=0`，目标为 Linux amd64／arm64，固定核心依赖及 `with_gvisor` 已核对。主程序 SHA256：amd64 `d7c0cd0eaa8ea0a8bbd50f2ce6bf7493adbf2d477f7516dea12ed23ebcd81c83`，arm64 `3d064d83452bf6c0fdb5d80340414a249bb5ae7d47021b7e896f68c096b583dc`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.26.2`、`latest` 与完整来源提交标签均为 manifest `sha256:a56ccd1d2cb4f6eee1d5f8829622f7db043e7766c78354b514d6342cc5e540a6`；amd64 为 `sha256:d108fe584017ec7bce241c3cbd0b8037be949253b3bdf9860afd12fda635d085`，arm64 为 `sha256:5314cc8beaf2d06fd0ac006c5a54db0e057bef267dfc8c9e7bc960f86e86aba7`。匿名镜像读取、两个架构的 OCI 来源和版本均已核验。
- 前置与落地 Node 均需更新，建议先落地、再前置；升级重启会中断已有连接。回滚版本 `v1.26.1` 保持 WG 格式兼容，但仍包含本次修复的故障。未更新生产服务器，修复后的实际 SSH 会话需部署后观察。

## v1.26.1 WireGuard 中转

- 配套面板 `1.33.0`、管理端 `0.14.0`；新增 WG 中转落地，VLESS／HY2 前置与两种核心的四种组合均已验证。
- Xray 固定为 `v26.9.3` / `7c5728ec7d0f6deb2facac71f4187bbd76acbb6f`，Go 模块引用 `v0.0.0-20260930033643-7c5728ec7d0f`；sing-box 仍为 `v1.14.0-yz.2`。新增 `with_gvisor` 构建条件，gVisor 固定为 `github.com/sagernet/gvisor v0.0.0-20260727.0-sing-box-mod.1`，匹配 sing-tun 的用户态栈接口。
- 本地八种组合（VLESS／HY2 × 两种前置核心 × 两种落地核心）通过 TCP／UDP、重复重载、撤销用户、停用恢复与落地重启验证；多落地选路和流量统计通过。真实 Mihomo 1.19.31、sing-box 客户端经 Xray VLESS + Reality + TCP → sing-box WG 的 TCP／UDP 测试通过，目标为本地测试服务。
- 带正式功能标签的全量测试中，其余包通过，服务包的 `TestShutdownSavesTrafficWhenPanelUnavailable` 一次因退出时发送次数不足失败；未修改该测试或服务实现，随后整个服务包独立重测通过，该测试再连续运行 10 次通过。失败原因尚未确证，不将全量描述为一次通过；本机未运行竞态检测。
- 2026-09-30 经用户明确授权，通过 Netcatty 完成 DGN-HK 前置、YT-HK 落地的真实测试。Mihomo 1.19.31 与完整 sing-box 客户端使用真实面板订阅，八种组合的 HTTPS 出口核对及 UDP DNS 均通过；停用后的十六次旧订阅访问被拒绝，启用后原配置恢复。落地核心切换与重启恢复通过，切回核心的一轮有四条线路初次超时，重试后约 16.5–18.1 秒成功，不承诺无中断。
- 退出后 163 个批次全部处理，69 个含用户流量；用户上传 184,229 字节、下载 428,527 字节，与唯一批次合计一致，落地用户扣费批次及失败任务均为零。早期直接出站接口探测曾失败，完整客户端验证通过；控制面临时隧道曾中断并恢复，不把过程写成一次全通过。两台测试实例、身份、配置、数据和隧道均已清理，未更新生产服务。
- Linux amd64／arm64 交叉构建通过，Go 1.27.0、CGO 关闭、包含 `with_gvisor`；固定双核心依赖已核对。来源为基线 `cba2308a90a22dc6700e6c8c5b4e886bde094e6c` 加本次未提交修改，`vcs.modified=true`，不是 Release。
- 本地测试构建 SHA256：amd64 `242f350aa4cd4df2810a00558644c42759a6d8f4b5162f0e8fc91150021b2ee4`；arm64 `a9181f5b1c7e5d894f67efe434d8b394ae1c533c2c893b0d73558811aa57ccab`。原构建缺少用户态栈，补上构建标签并固定匹配 gVisor 后完成构建，不修改两个核心 fork。

- 发布前复核：Windows、Go 1.27.0 下执行 `go test -mod=readonly -count=1 -tags 'with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api' ./...`，sing-box 测试包触发默认十分钟超时，其他测试包通过；WG 专项复测通过（204.078 秒），单独完整 sing-box 包在诊断用二十分钟总时限内通过（530.822 秒），未改测试断言、场景时限或正式测试命令。上述结果使用旧 Xray 依赖。
- 首次 Linux 全量竞态检测（[运行 36660695515](https://github.com/P0me1oo/YZ-Agent/actions/runs/36660695515)）发现 Xray WG 设备事件线程读取监听回调与初始化写入同时发生，VLESS、HY2 前置均能触发。核心补丁使用监听打开时的同一把锁保证回调初始化完成；核心新回归的十轮 Linux 竞态检测通过。Node 已固定修复提交，完整竞态与发布构建结果在完成后追加。
- 第二次竞态检测（[v1.26.0 运行 36664060367](https://github.com/P0me1oo/YZ-Agent/actions/runs/36664060367)）发现 Xray 落地设备先收包、后安装转发处理函数，网络栈读写冲突；前一处监听回调竞争未再报告。核心 `v26.9.3` 将转发初始化放到设备构造之前，新首包回归在旧代码稳定失败、修复后连续十次通过。`v1.26.0` 没有生成 Release 或镜像，后续使用新标签 `v1.26.1`。
- 发布完成（2026-09-30）：[Release v1.26.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.26.1) 来源为 `1ab30205c95cca8d89cedd9e597d819eb73851c8`，已核对为 GitHub 最新正式 Release。[标签工作流 36665531773](https://github.com/P0me1oo/YZ-Agent/actions/runs/36665531773) 的完整 Linux 竞态、兼容包及安装器测试、双架构构建、镜像运行版本检查和 Release 全部通过。
- 12 个附件全部下载并与 GitHub SHA256 匹配，11 条 `SHA256SUMS` 全部通过，同架构 `yz-agent` 与兼容名称程序字节一致。四份程序的实际构建来源均为上述完整提交，`vcs.modified=false`、`CGO_ENABLED=0`，目标为 Linux amd64／arm64；主程序包含 `with_gvisor` 及本节列出的固定双核心、gVisor 依赖。主程序 SHA256：amd64 `1d1cdea1b93cdf49199c95ff38c905f7112448598e72bf4c592ee30d20080303`，arm64 `fd0c88551152109ab541d0995fe37f3de10b9766f1bd00ebe45e3464639957c5`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.26.1`、`latest` 与完整来源提交标签均为 manifest `sha256:4e85d61ecdf74658d058ecb7a3fafab853dcf708dd753d3a12f24e58f64d7ccf`，amd64 为 `sha256:7b41b07297e53b01124eee7cf73f8d983c2c1545e0427c72171dfcea96768f2e`，arm64 为 `sha256:944cb42f069bc8c43cf2f2d20ab1fb77592c58164f65f2f7faef27e86749ae49`。匿名获取、两架构 OCI 版本和来源提交均已核对。
- 回滚基线为 Node `v1.25.1`、面板 `1.32.0`；回滚前停用新增 WG 线路，保留待上报流量批次。跨机验收使用修复前的工作区程序，最终修复通过上述完整竞态与构建验证；没有再次连接或更新生产服务器。

本文件记录可发布的 Node 构建与内嵌内核之间的固定关系。构建上线时必须使用明确的 Node Release Tag 和固定的 Xray fork commit，不能依赖 `main` 或其他移动分支。

## v1.25.1 实时通信与发布回归修正

- 配套面板 `1.32.0`、管理端 `0.13.0`。运行逻辑与下节已完成真实联调的 v1.25.0 测试程序一致，核心依赖不变；本次修正命令入口测试并递增版本。
- v1.25.0 云端测试在两个版本命令用例失败，原因是断言仍要求 v1.24.0，并非运行时故障。该流程未执行构建和发布，没有 Release；旧标签保留。修正后同时核对版本、构建时间和提交信息，未删除或跳过用例。
- 修正后的正式功能标签命令包回归通过：`go test -mod=readonly -count=1 -tags 'with_quic with_utls with_wireguard with_acme with_clash_api' ./cmd/yz-agent`。最终来源的云端完整并发检测与构建检查也已通过。
- 发布核验（2026-09-30）：来源提交 `8627e6d578f50864c792c9d18fa2305b9f81fe0a` 的 [Release v1.25.1](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.25.1) 已发布，且为 GitHub 最新 Release。12 个附件全部下载并与 GitHub digest 匹配，其中 11 个文件与 `SHA256SUMS` 匹配，同架构 `yz-agent` 和兼容名称 `xboard-node` 字节一致。四份程序的实际构建信息均为该提交、`vcs.modified=false`、`CGO_ENABLED=0` 和对应 Linux 架构；固定核心仍为 YZ-sing-box `v1.14.0-yz.2`、YZ-Xray-core `v0.0.0-20260926140203-434e1c025c93`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.25.1`、来源提交标签和 `latest` 均为 manifest `sha256:a6e35dff6efb3833dd83e3dd67f8f75c3453820a7214be42bac87adc09c42451`，包含 `linux/amd64`（`sha256:4207716eacdb7f289523b134c7d0891729b9cf92e1b95557484fc315cad9e221`）和 `linux/arm64`（`sha256:90de014380a3fb30dfd525ba91999ef218c1a1f3bed87f6321edf835ef728304`）。两种架构的 OCI 来源提交与版本均已匿名核对；云端完整并发检测、双架构构建、镜像运行版本校验和 Release 全部通过。未更新生产服务器。
- 回滚基线仍为 v1.24.0，保留待上报批次。

## v1.25.0 实时通信（未发布，并入 v1.25.1）

- 修改基线 `381dc0c8a352c7e93d3036e8c8bb9be98447c360`，配套面板 `1.31.0` 和管理端 `0.12.0`。核心依赖沿用 `v1.24.0` 的固定版本，两个核心 fork 没有修改。
- 节点状态独立每秒采样，空快照清空，未知状态不推断为零；长连接认证与基线同步完成后切回，HTTP 默认十秒兜底。流量沿用原落盘批次、确认和重试周期，跨通道保持原编号。
- 配置、用户、设备使用有版本的完整快照，拒绝旧 HTTP 覆盖新推送。机器模式通过当前共享连接发送，支持后续发现 WebSocket。
- 旧面板未声明新协议时继续原 HTTP 报告。回滚基线为 Node `v1.24.0` 和面板 `1.29.0`；保留未确认批次文件，不能通过删除待上报流量完成回滚。
- 本地正式功能标签全量测试（22 个测试包）、机器连接专项及 `go vet` 通过；Linux amd64、arm64 测试程序构建和固定核心来源核验通过，测试构建标记为 `vcs.modified=true`，不是正式 Release。
- 2026-09-30 真实 Linux/Redis 联调通过：两种核心分别收发、机器共享连接同时管理双核心、WebSocket 断开和静默后的 HTTP 回退、空机器后续绑定、后续启用连接、封禁清空、重载与离线重启补报均已核对。丢确认后约五秒用 HTTP 重发原批次，最终九个非空唯一批次与用户累计一致：上传 4,980,736 字节、下载 3,932,160 字节。测试服务与实例数据已清理，详细过程见配套面板 `docs/realtime-acceptance.md`。
- 真实请求失败发现错误日志含认证查询参数，已修复请求错误包装并保留取消错误识别；定向测试和双架构重新构建通过，修正版在真实连接拒绝时未输出测试令牌。

## v1.24.0 真实连接数上报

- 配套面板 `1.29.0`、SubscriptionHub `4.51.0`；固定 Xray 与 sing-box 依赖不变，核心 fork 不修改。上一发布版本为 `v1.23.0`。
- 节点报告新增每用户真实连接数和按实际出网节点拆分的连接数。旧面板忽略字段；新面板配旧节点时没有真实连接样本。原有在线来源、设备数限制、流量结算保持原口径。
- 本地验证：`go build ./...` 通过；Xray、sing-box 同一 IP 多连接与关闭回收的定向测试通过，节点报告序列化和服务快照测试通过；服务、跟踪器、控制面与命令包测试通过。未连接真实服务器。
- 发布核验（2026-09-28）：来源提交 `c5a157480e2392b9c71877bbc12102f8f01bbf0c` 的 [Release v1.24.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.24.0) 已发布，且为 GitHub 当前最新 Release。12 个附件全部下载并与 GitHub 摘要匹配；其中 11 个文件与 `SHA256SUMS` 匹配，同架构的 `yz-agent` 和 `xboard-node` 字节一致。四份构建信息均为该提交且 `vcs.modified=false`，目标为 `linux/amd64` 或 `linux/arm64`，`CGO_ENABLED=0`；固定核心依赖为 YZ-Xray-core `v0.0.0-20260926140203-434e1c025c93`、YZ-sing-box `v1.14.0-yz.2`。镜像 `ghcr.io/p0me1oo/yz-agent:v1.24.0`、`latest` 和来源提交标签均为 manifest `sha256:704999dd4275718f53db0f3d57200eef3644153d9f6d2ab16a9b64e136fcd9ca`，包含 `linux/amd64`（`sha256:7d338184abf048d62938c211a41360a2b2b401e5632bdde48ecbc766e2c8b5ab`）和 `linux/arm64`（`sha256:97c9df6f7e65da9248686c65054404373c6aee6fe65e3a7deeb309f5b48712e4`）；两个架构的 OCI 来源提交和版本标签均已核对。标签工作流的测试、双架构构建、镜像和 Release 全部通过。本机没有 Docker，镜像清单通过 GHCR 接口核对。未连接或更新生产服务器。

## v1.23.0 按实际节点上报在线来源

- 修改起点为已发布的 Node `v1.22.0`（`9217d00`），配套面板 `1.28.0`、SubscriptionHub `4.50.1`。核心固定依赖不变：Xray `v0.0.0-20260926140203-434e1c025c93`，sing-box `v1.14.0-yz.2`；两个核心 fork 没有改动。
- 节点报告新增可选字段 `relay_user_alive`，只在中转入口且有在线连接时出现。旧面板忽略该字段；新面板配旧 Node 时收不到拆分数据，连接统计仍按整入口记录。
- Xray 在调度器中按连接携带的线路编号登记出网节点（与 `user>>>…>>>relay` 流量计数使用同一编号），sing-box 在连接跟踪器中按实际选中的出站登记；两者都在连接关闭时回收，重复关闭不重复扣减。排空中的旧 Xray 实例继续参与合并。
- 本地验证（Windows/amd64）：`go build ./...`、受影响包的 `go vet` 通过；`internal/kernel/xray`、`internal/kernel/singbox`、`internal/tracker`、`internal/service`、`internal/panel`、`internal/controlplane` 测试通过。新增用例覆盖两种内核按落地与直连拆分来源、关闭回收、重复关闭，以及普通节点不登记。本机没有 cgo，未运行竞态检测。未连接真实服务器。
- 发布核验（2026-09-28）：来源提交 `ae4fce8f36928ec9919eae47e46d14ab3d08a3a9` 的 [Release v1.23.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.23.0) 已发布，且为 GitHub 当前最新 Release。12 个附件全部下载；11 个文件通过 `SHA256SUMS`，12 个附件又与 GitHub 摘要一致；`yz-agent` 与 `xboard-node` 同架构附件字节一致。四份构建信息均为该提交且 `vcs.modified=false`，Go `1.27.1`、`CGO_ENABLED=0`，主模块版本 `v1.23.0`，核心依赖为 YZ-Xray-core `v0.0.0-20260926140203-434e1c025c93`、YZ-sing-box `v1.14.0-yz.2`。镜像 `ghcr.io/p0me1oo/yz-agent:v1.23.0`、`latest` 和来源提交标签均为 `sha256:da04cbc3eb40220d4bbd4dfa3620cb9f310c031e10460e0d2f4391cccda2caad`，包含 `linux/amd64`（`sha256:9ccb6b5f3e6e17f3422c491df030e4c6693080e4a4613a50a7efa843ff0a80bd`）和 `linux/arm64`（`sha256:b78b2d23bb0d1cd84d6336e869a59e8b515ac7d9a4d038281ecfc6ff59d78192`）；两个架构的 OCI 来源提交和版本标签均已核对。标签工作流的测试、两个架构构建、镜像和 Release 均通过。本机没有 docker，镜像清单通过 GHCR 接口核对。未连接真实服务器。
- 回滚基线为 Node `v1.22.0`、面板 `1.27.1`；回滚后插件的连接统计退回按整入口记录。

## v1.22.0 路由条件与 BT 识别

- 修改起点为已发布的 Node `v1.21.0`（`5e05939e1c81c25b849b59101e83cf43e7285101`，发布记录提交 `5039d6b`），配套面板 `1.26.0`、管理端工程 `0.9.0`。核心固定依赖不变：Xray `v0.0.0-20260926140203-434e1c025c93`，sing-box `v1.14.0-yz.2`；两个核心 fork 没有改动。
- 面板路由新增可选字段 `protocol`（目前只有 `bittorrent`）、`port`（逗号分隔的端口或范围）和 `network`（`tcp`/`udp`），与目标地址同时满足才命中。旧面板不下发这些字段，生成的规则和配置哈希与 `v1.21.0` 相同。
- 兼容风险：旧 Node 不认识这些字段。只填新条件的路由会被旧 Node 整条跳过；同时填了目标地址的路由会被旧 Node 当成“只按地址匹配”，范围变大。先升级全部 Node，再在面板里使用新条件。
- BT 识别使用两个核心自带的嗅探：Xray 在入站开启嗅探、不改写目标；sing-box 使用 `sniff` 动作并只启用 BT 识别器。只有绑定了协议条件的节点开启。
- 中转入口自身线路的直连规则移到面板路由之后，入口绑定的路由对入口自身用户生效；逻辑节点仍在面板路由之前选择落地。
- 本地验证（Windows/amd64，Go 1.27.0，带发布构建标签）：`go vet ./...` 无告警，`go test ./...` 中 22 个有测试的包全部通过。新增用例覆盖条件规范化与拒绝未知值、旧版路由序列化不变、两种内核的规则生成与自带解析器校验，以及两种内核真实收发：Shadowsocks 与 VLESS（UDP 走 XUDP）下 BT 握手和 uTP 建连包被拦截、普通流量放行，“端口 6881 + 仅 UDP”只拦 UDP，中转入口自身用户的 BT 被拦截而经入口到落地的 BT 流量放行。本机没有 C 编译器，`-race` 由标签工作流执行。未连接真实服务器。
- Linux/amd64 和 Linux/arm64 均已用发布功能选项完成本地交叉构建；构建信息确认目标架构及固定的 Xray、sing-box fork 依赖。工作区未提交，构建信息中的 `vcs.modified=true` 属于预期状态；本地验证文件已清理，正式附件由标签工作流生成。
- 发布核验（2026-09-27）：来源提交 `b3364ed54164e00f6a3b61296243b50dd56a28f6` 的 [Release v1.22.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.22.0) 已发布。12 个附件全部下载；11 个文件通过 `SHA256SUMS`，全部附件又与 GitHub 摘要一致；两个架构的构建信息均为该提交且 `vcs.modified=false`。镜像 `ghcr.io/p0me1oo/yz-agent:v1.22.0` 与 `latest` 均为 `sha256:997c70765c60bc1eee50d8cf628721554d29321365ae8ac1549aeecd401fe20c`，包含 `linux/amd64`（`sha256:e087f63f87aa827fa8191295777dd6fa70b2d30614b81d78b8408a21de027a7f`）和 `linux/arm64`（`sha256:60f16ee153259e42b25ee46111b92f0588c1625d15e1161ab5837df3f956bee0`）；两个架构的 OCI 来源提交及版本标签均已核对。不可变的来源提交标签对应镜像摘要 `sha256:a6218dc61ea93b911ff41c408b7ed51402eefdd7a4022e33af3e5e8a4f976443`。标签工作流的测试、两个架构构建、镜像和 Release 均通过。未连接真实服务器。
- 回滚基线为 Node `v1.21.0`、面板 `1.25.0`、管理端 `0.8.0`。回滚 Node 前先删除或改回使用新条件的路由，否则会出现上面的兼容风险；回滚后中转入口绑定的路由恢复为对入口自身用户不生效。

## v1.21.0 综合修复

- 修改起点为已发布的 Node `v1.20.0`，配套面板 `1.25.0`、管理端工程 `0.8.0`。Xray 固定为 `v26.9.1` / `434e1c025c93d72310c83bdb3bbcfa23fe4b8317`，Node 模块依赖为 `v0.0.0-20260926140203-434e1c025c93`；sing-box 仍固定为 `v1.14.0-yz.2`。
- 未上报的流量批次和新增累计流量写入节点配置目录，使用临时文件、同步和替换保证文件完整；重启后沿用原报告编号继续上报，面板按编号去重。面板不可用时保留文件，独立运行模式不创建该文件。
- 每个用户持有固定的限速器，套餐调整、开始限速和取消限速会立即作用于已有 TCP/UDP 连接；速度统计按实际采样间隔换算，请求成功只计一次。
- 两个核心的 IPv6 设备计数统一按 `/64` 网段合并，面板设备详情也返回网段地址。sing-box 补上 `0.0.0.0/8` 与 `::/127` 的拦截；Alpine/OpenRC 普通日志文件按大小轮转。
- Node 上报完整公网来源，由面板先按精确地址或网段排除，再合并 IPv6 `/64`；面板下发的跨节点设备键已经过滤，不再被 Node 按原始地址二次排除。两个核心各自保存设备排除名单，不会互相覆盖。
- sing-box 在入口节点只拦截字面内网 IP，先选中转再解析其他域名；本机直连和落地出口在解析后拦截内网地址。按 IP 放行的自定义规则在解析后仍能生效。中转使用原域名，保留落地 DNS 选择。
- Xray 的 PROXY 头可信名单跟随内核实例及其监听，不再是整进程共用。退出补报的 90 秒从等待在途请求开始计，最后请求使用同一截止时间；到期时待确认批次留在磁盘，下次按原编号重发。
- 日志轮转改为旧文件改名后切换实际写入目标；程序文件日志与 Linux 普通文件标准输出、错误输出均不再复制后截断，避免轮转窗口丢日志。
- 配置热重载更换日志输出文件时，轮转任务同步替换检查路径并立即检查新文件；即使启动时未配置文件输出，之后切换到文件也能开始轮转。OpenRC 标准输出与错误输出的固定路径继续纳入检查。
- 日志热重载回归（2026-09-26）：新增测试覆盖启动无文件、切换到文件及再次换文件后旧路径停止轮转；轮转模块和主程序在普通及完整功能标签下的测试均通过。
- `device_ip_exclude` 名单同时作为可信前置服务器名单：Xray 名单内来源可选携带 PROXY 头，名单外来源不解析；名单为空时旧接收开关也不重新信任所有来源。sing-box 不支持接收 PROXY 头，打开设置时记录明确提示。
- 发布核验（2026-09-26）：Node 提交 `5e05939e1c81c25b849b59101e83cf43e7285101` 的 [Release v1.21.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.21.0) 已发布，12 个附件全部下载并通过 `SHA256SUMS` 和 GitHub 附件摘要核对；两个架构的正式程序均为 `vcs.modified=false`，实际模块包含上述固定 Xray 依赖。镜像 `ghcr.io/p0me1oo/yz-agent:v1.21.0` 与 `latest` 均为 `sha256:e8e615c45554a4505c9df32da707bde2726dae1983d47bc2536093982d52298b`，包含 `linux/amd64`（`sha256:2191bf9a4a25fded1ee589e3dc481cfa114398c74ae784ec982f4576eeedf65f`）和 `linux/arm64`（`sha256:c37dcb6fd144eb607b4e8389252827ed96a0192e567e383080331b26ec713e4e`）；镜像版本和来源提交标签已核对。Node 标签工作流的测试、两个架构构建、镜像和 Release 均通过。面板完整 PHP 回归使用 `pdo_sqlite` 通过（313 项、3,697 个断言）；管理端 `npm run verify` 通过（29 项行为测试、33 项浏览器测试和开发模式检查）。未连接真实服务器。
- 回滚基线为 Node `v1.20.0`、面板 `1.24.0`、管理端 `0.7.0`。

## 不计入设备数的来源名单（v1.20.0，已发布）

- 发布来源：Node `v1.20.0` / `2ea9ece0b1ce9e0da044273b487c9d07e27ebf9a`，配套面板 `v1.24.0` / `26c545e34de1f5ae45f487cf1b95ed67b6829351`。Release <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.20.0> 的 12 个附件已下载，`SHA256SUMS` 全部匹配；`yz-agent` 两个架构的构建信息为上述提交、`vcs.modified=false`，核心依赖为 YZ-Xray-core `v0.0.0-20260922231406-f242ad693152`、YZ-sing-box `v1.14.0-yz.2`。镜像 `ghcr.io/p0me1oo/yz-agent:v1.20.0` 与 `latest` 为 `sha256:5fc352f414f522d01b4f8f90a4d88587e5dc031b89520c98114c97868e46d18f`，`linux/amd64`、`linux/arm64` 的 OCI 来源提交一致。标签工作流的测试、构建、镜像和 Release 均通过。
- 修改起点为已发布的 `v1.19.0`（`e642f5966d74adeab6dd59db91d120e1530fdb18`，发布记录提交 `757350f98afea91e53be4788d9109176c997020c`）。核心固定依赖不变：YZ-Xray-core `v0.0.0-20260922231406-f242ad693152`，YZ-sing-box `v1.14.0-yz.2`。配套面板 `1.24.0`、管理端工程 `0.7.0`。
- 节点配置新增可选字段 `device_ip_exclude`（IP 或网段列表，对所有节点相同）。该字段不参与配置变化判断，只改名单时不重载内核；WebSocket 推送、定时拉取和启动时都先应用名单。字段缺失按空名单处理，旧面板下行为与 `v1.19.0` 相同。
- 两种核心登记所有来源地址，设备准入和设备上报只计“公网且不在名单内”的来源，名单变化对已有连接立即生效。设备超限事件的已计入来源数按同一口径统计。
- 节点上报的在线人数按全部活跃来源计算，修复 `v1.17.3` 起只经内网或本机转发连接的用户不计入节点在线人数的问题。
- 本地验证（Windows/amd64，Go 1.26.4）：相关包 `go vet` 通过；带发布构建标签的 `go test ./...` 21 个包全部通过，新增名单解析、tracker 上报、Xray 与 sing-box 准入、服务层不重载共 5 项；`linux/amd64`、`linux/arm64` 交叉构建通过。开发构建的 VCS revision 为修改起点 `757350f`，`vcs.modified=true`，不可作为正式发布产物。本机没有 C 编译器，未运行 `-race` 并发检查；未连接任何服务器，未做真实 flux 转发联调。
- 回滚基线为 `v1.19.0`。回滚后面板下发的名单被忽略，转发机地址重新计为一台设备；节点在线人数恢复为只按公网来源统计。
- 本版合入尚未发布的 `v1.19.1`（下节）：升级下载超时后改用镜像重试，校验文件只从 GitHub 下载。

## Release 下载超时切换（v1.19.1，未发布，并入 v1.20.0）

- `yz-agent upgrade` 仍先查询并固定最新正式版本；下载该版本的程序附件时，GitHub 直连单次 2 分钟超时后，按 `https://gh-proxy.org/` 加原始链接重试一次。镜像请求同样限时 2 分钟；HTTP 错误及文件校验失败不触发切换。校验文件 `SHA256SUMS` 只从 GitHub 直连下载，避免镜像同时提供程序和校验值，直连超时即停止升级。
- 保留同一 Release 的 SHA256 校验和现有安装事务。直连超时的部分文件在镜像重试前删除；两次失败时原程序不被替换。
- 配套面板 `1.23.1`（并入 `1.24.0`） 的远程任务有效期为 10 分钟；旧面板仍采用原有 15 分钟有效期，两边无协议或核心依赖变化，可分别升级。
- 当前仅为本地修改，尚未发布或进行真实服务器验证。回滚基线为 Node `v1.19.0`。

## 双栈公网地址回报（v1.19.0，已发布）

- 发布来源：Node `v1.19.0` / `e642f5966d74adeab6dd59db91d120e1530fdb18`，配套面板 `v1.23.0` / `85b1441a23a1fad8a195acb367ed4bb9a56725c2`。Node Release 包含 `linux/amd64`、`linux/arm64` 程序和 `SHA256SUMS`；镜像 `ghcr.io/p0me1oo/yz-agent:v1.19.0` 的 manifest 为 `sha256:6e5f72f97fbf417f406bd25e6f03bcbb9db3dbcb9d9d226622e2b361cd455291`，与 `latest` 一致，包含两个目标架构。面板镜像 `ghcr.io/p0me1oo/yzboard:1.23.0-85b1441` 为 `sha256:757369e5f6c1202c7d92520da087859773bd9ce26d2e36644154a1af4987873f`，同样包含两个目标架构。
- 本版一并合入设备数超限上报：Xray 与 sing-box 两种核心在拒绝新公网来源时记录事件，随原有状态上报发送给面板 `1.23.0` 的插件钩子；并发和速率事件格式不变。旧面板忽略新类型事件，核心固定依赖及节点配置不变。
- 修改起点为已发布的 `v1.17.4`（提交 `022aa4c2070d806b1a87503acd4c82cd9b2b7e41`），并合入尚未发布的 `feat/reality-anti-abuse`（`v1.18.0`，提交 `0d2a344588303bc0fc606fa3fbb9ef6223ed3035`）。下节 REALITY 防盗用模式记录的基线、配套和回滚版本以本节为准。核心依赖未改动：Xray 仍固定为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260922231406-f242ad693152`，sing-box 仍为 `github.com/P0me1oo/YZ-sing-box v1.14.0-yz.2`。
- 新增 `internal/panel/machine_address.go`：只经指定地址族（`tcp4` 或 `tcp6`）调用面板 `POST /api/v2/server/machine/address`，沿用已有机器鉴权；与原有面板连接一样不走系统代理、校验证书，单次最长 15 秒，不保留空闲连接。`internal/machine/machine.go` 在启用远程控制时启动回报循环：启动时回报一次，之后每 5 分钟一次，面板返回 404 时降为每小时一次。
- 配套面板 `1.23.0`：面板按来源地址族分别记录公网地址，管理列表 IPv4 在上、IPv6 在下；某一地址族的最近回报比另一种旧 15 分钟以上时不再显示。本版可与旧面板混用，只是不显示第二个地址；旧 agent 配合新面板时，面板只能看到控制请求的那一个地址。
- 本地验证（Windows/amd64）：合并后 `go build ./...` 与 `go test ./...` 全部包通过。新增用例覆盖按指定地址族连接、旧面板 404 与其他错误、面板返回非公网来源、启动时两个地址族各回报一次，以及旧面板下本轮只请求一次后退避；本机 IPv6 回环可用，两个地址族的用例均实际执行。
- 未验证：真实双栈服务器上的实际回报效果；未连接任何服务器。
- 回滚基线为已发布的 `v1.17.4`。回滚后 agent 只发控制请求，面板保留最后记录的地址，另一地址族在 15 分钟后不再显示。

## REALITY 防盗用模式（v1.18.0，未发布，并入 v1.19.0）

- Node 修改起点：`feat/reality-anti-abuse` 分支，基线为 `v1.17.1` 的提交 `a1adc31`。核心依赖未改动：Xray 仍固定为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260922231406-f242ad693152`（fork `v26.8.1`，上游 `v26.9.9`），sing-box 仍为 `v1.14.0-yz.2`。
- 改动范围仅限 Xray 配置生成：新增 `internal/kernel/xray/reality_guard.go`，`buildRouting` 增加防盗用规则参数并把这些规则排在所有面板规则之前。未修改内核、面板通信协议、节点配置格式和流量口径，无数据库迁移。
- 面板下发字段为 `tls_settings.anti_abuse`（布尔，默认 `false`）。开关关闭或未下发时生成的配置与 `v1.17.1` 完全一致；旧面板不下发该字段，Node 行为不变，可与旧面板混用。
- 配套面板 `1.22.0`、管理前端 `0.5.0`。面板需要先升级才能在管理端看到并保存这个开关；只升级 Node 不会自动开启任何节点的防盗用模式。
- 本地验证（Windows/amd64、Go 1.27.1）：`go build ./...` 与 `go test ./...` 全部包通过，其中 `internal/kernel/xray` 新增 8 项防盗用用例，覆盖回源改写、专用入口形状、两条路由规则的顺序、四种不跳转场景、开关取值兼容、域名规范化、端口解析和本机端口分配避让；生成的完整配置由 `serial.LoadJSONConfig` 实际解析通过。
- 未在本机覆盖：`-race` 需要 CGO；`install_paths` 与 `install_name_migration` 在 Windows Git Bash 下因 `ln -s` 退化为文件复制而断言失败，与 `v1.17.0` 记录一致，本次未改动安装脚本。两项均由 Ubuntu CI 覆盖，发布前以 CI 结果为准。
- 未在真实节点上验证实际握手效果：本机只验证了生成的配置内容与内核解析，未连接服务器做 REALITY 探测对照。
- 回滚基线为 Node `v1.17.1`（核心 `v26.8.1` / `f242ad6931521c1d56245e3566dcf7bc11b9571c`）。回滚后已开启该开关的节点会恢复成原来的伪装回源行为，面板上的开关值保留但不再生效。

## 代理下载时限（v1.17.4，已发布）

- 来源基线为 `v1.17.3`。Node 下载 Release 附件的单次总时限从 120 秒改为 5 分钟；面板单次远程操作的 15 分钟有效期不变。
- 2026-09-24 线上只读排查：五台机器均在下载 `v1.17.3` 的 `yz-agent-linux-amd64` 附件约 120 秒后失败，服务保持运行。WAP.AC-TW 的完整下载复测在 125 秒内收到 51,478,516 / 74,207,392 字节后超时，支持下载时限不足的判断。
- 旧版代理的内置下载时限不会因新版本发布而改变；首次升级需由用户使用不受旧代理时限约束的安装器路径。未执行生产服务器更新。
- 配套面板仍为 `1.21.2`；核心固定依赖、配置和通信格式不变。来源提交为 `dd24a534745f52b9c8a52617dd3c4f56d1f5b071`，Release 为 <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.17.4>；已发布 12 个附件，包含 Linux amd64/arm64 程序、安装器、校验清单和构建信息。镜像 `ghcr.io/p0me1oo/yz-agent:v1.17.4` 与 `latest` 已更新，发布 manifest digest 为 `sha256:46b1fa23be65190223e4855461ddd00f66d1f60b843408c253a1908aa13251a5`，包含 `linux/amd64` 与 `linux/arm64`。回滚基线为 `v1.17.3`。

## 公网来源设备计数（v1.17.3，已发布）

- 两种核心只将用户连接的公网来源 IP 用于设备准入和设备快照。私有、回环、链路本地、共享地址、文档地址及无效地址不占名额；连接数限制和流量仍照常工作。公网 IPv4、IPv6 分别按规范化地址计数，IPv4 映射地址与对应 IPv4 合并。
- 内网中转场景：入口若看到客户端公网出口，入口计一次；出口若只看到入口服务器的内网地址，出口不再增加设备数。跨节点同一公网来源继续由面板快照去重。面板需配套 `1.21.2`，前端详情工程配套 `0.4.7`；Node 的核心固定依赖与通信格式不变。
- 来源提交 `80e993b2c843d6642946a081b4c5f4f1d16450a8`；Release <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.17.3>，包含安装脚本、校验清单、两个架构的程序及构建信息。镜像 `ghcr.io/p0me1oo/yz-agent:v1.17.3` 与 `latest` 指向 manifest `sha256:bade09a4f6d41cab78e02a3dcddd260de8d1129bfc8758f70a1913a56e947cd9`，包含 `linux/amd64` 与 `linux/arm64`，两个架构的 OCI 来源提交一致。回滚基线为 `v1.17.2`；旧版仍会把内网地址计入设备数。
- 验证：公网地址分类、Xray 与 sing-box 两个内核的完整包测试、服务层、面板通信层和命令行版本检查均通过；正式 CI 的测试、两个架构构建、镜像发布和 Release 通过，下载的构建信息均记录上述来源提交且 `vcs.modified=false`。面板完整 PHP 回归 294 项、3581 个断言通过，未连接真实服务器。

## 在线设备计数与限制（v1.17.2，已发布）

- 面板现有设备记录按节点上报的来源 IP 跨节点去重，保留约 300 秒；Node 本次统一两种核心的准入规则。来源 IP 是节点实际看到的连接上一跳，不是物理设备标识。内网地址可能来自同机转发、容器网络或内网上一跳；仅凭地址类型无法归因，不能统一排除。
- 直连按客户端出口地址计数；链式连接和填写中转 IP 的外部转发按连接目标节点的转发出口地址计数。面板内置中转使用独立落地凭据，只在入口按客户端连接来源计数一次。不同节点看到相同 IP 合并为一个名额，不同 IP 分别占名额。
- sing-box 与 Xray 均使用面板的跨节点快照，快照超过两分钟或控制通道断开时退回本地活跃连接。已有来源继续使用，名额满时新来源被拒。面板显示可能因约 300 秒保留期、上报延迟或已建立连接暂时超过上限；本次不主动踢除已建立连接。跨节点同时建立连接仍可能在快照到达前各自占名额，若要求严格上限，需要面板提供原子预留接口和故障策略。
- SS 密码无法可靠区分共用出口的物理设备。若未来要求按真实设备数限制，需要客户端提供可验证且不能随意伪造的设备身份，并为每台设备分配独立凭据；现有 SS 订阅不能直接满足。此版本没有改变面板字段、Redis 格式或核心 fork，配套现有面板设备快照接口。
- 来源提交 `08a6f0a88be06b4193eb9b0a304fd905b66ec06a`；Release <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.17.2>。镜像 `ghcr.io/p0me1oo/yz-agent:v1.17.2` 与 `latest` 指向 manifest `sha256:a408563040bd5cbca3d349c463ad7235616ef63c5c84844f912bfd998db946df`，包含 `linux/amd64` 与 `linux/arm64`。回滚基线为 `v1.17.0`。
- 本地 Windows/amd64 使用正式依赖执行 `go test ./...`，全部包通过；面板现有设备去重单测 1 项、3 个断言通过。Linux/amd64 开发构建通过，未进行真实服务器连接测试。

## Reality 传统与混合握手兼容（v1.17.1，随 v1.17.2 发布）

- Xray fork 固定为 `v26.8.1` / `f242ad6931521c1d56245e3566dcf7bc11b9571c`，上游仍为 `v26.9.9` / `52a412d9e2f5c2a5142b1b4e2ab3771dacb8b120`。正式依赖版本为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260922231406-f242ad693152`，不是本地路径或移动分支。
- 修复目标是让 Xray Reality 入站同时接受传统和混合握手；Node 的面板通信和节点配置格式不变，sing-box fork 版本不变。Mihomo 订阅自动保留混合握手信息由面板 `1.21.0` 提供。
- 核心回环互通测试使用固定 mihomo 和 YZ-sing-box 客户端，通过两种目标站点、重连、混合并发、数据传输和错误认证；实际协商算法另由 Xray 客户端测试断言。Node 的 Xray 配置包在临时本地核心替换下通过；sing-box 运行时包在 120 秒测试上限处超时，不能据此报告 Node 完整回归通过。
- 核心扩大回归中的 Sudoku 端到端测试在内部构建阶段超时，尚未完成该场景。正式发布前还需完整测试、目标架构构建、固定模块解析和构建来源核验，不能沿用 `v1.17.0` 的 CI 结果。
- 当前无新的 Node Release、安装包或镜像，服务器继续使用既有已发布版本。回滚基线为 Node `v1.17.0`，其核心仍要求客户端携带混合握手信息；回滚时需核对所用客户端订阅。

## Xray 内核同步至 v26.9.9（v1.17.0，已发布）

- Node 修改起点：`74a066c3a5ec42417f99a4acfc6ad808f5dfdcc3`；原 Xray 依赖为 `b4caa82d6414196565599c19ebc1b53e331349b6`，基于官方 `v26.7.11`。
- 新核心：`YZ-Xray-core v26.8.0` / `9fcf874e21147978c5117e4832c78b4adadd4320`，上游基线为官方 `v26.9.9` / `52a412d9e2f5c2a5142b1b4e2ab3771dacb8b120`。核心侧合并已推送；产品版本改用独立三段语义版本，不再使用 `-yz.N` 后缀。
- 正式 `go.mod` 的 replace 固定为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260922055117-9fcf874e2114`，`go mod verify` 全部通过，临时本地路径未进入正式依赖。`internal/buildinfo` 的上游 Tag、上游 commit、fork 版本和 fork commit 同步更新。
- 保留 YZ 用户统计、用户与落地流量归属、动态限速、SS2022 时间校准、缓冲写入统计、XUDP 与 UDP 关闭兼容、HY2 会话关闭同步补丁；节点配置、面板通信格式和流量口径不变。
- 工具链同步至 Go `1.27.1`（本地、CI、镜像），`go.mod` 的 go 指令提升为 `1.27`。sing-box fork 保持 `v1.14.0-yz.2`，共享间接依赖随 tidy 更新（gRPC、protobuf、quic-go、REALITY、OpenTelemetry 等）。
- 本地验证（Windows/amd64、Go 1.27.1）：正式依赖下 `go test ./...` 的 20 个包全部通过，含双核心中转、配置、控制通道与服务回归；`sing-anytls`、`sing-shadowsocks`、`singbridge`、`hysteria`、`v2raygrpclite` 等依赖包测试通过；`tests/upgrade_version_test.sh`、服务管理和默认内核脚本测试通过；`linux/amd64`、`linux/arm64`、`windows/amd64` 以正式构建参数编译通过。
- 未在本机覆盖：`-race` 需要 CGO；`install_paths` 与 `install_name_migration` 在 Windows Git Bash 下因 `ln -s` 退化为文件复制而断言失败，与 `v1.16.1` 记录一致，本次未改动安装脚本。两项均由 Ubuntu CI 覆盖，发布前以 CI 结果为准。
- 核心侧的补丁清单与验证记录见 YZ-Xray-core 的 `YZ_FORK.md`。
- CI 核验（2026-09-22）：Node 运行 `35720158391`（Tag `v1.17.0`）的测试、双架构构建、镜像和发布作业全部成功，Ubuntu 上的 `-race` 全量测试与安装脚本测试通过，补齐了本机未覆盖的两项。核心 fork 提交 `9fcf874e` 的三平台「Tests and Checkings」及两个构建工作流同样全部成功。
- 发布核对：Tag `v1.17.0`，来源 `806a3db3911fc22967f37ce86c85d866c02ab31d`，Release <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.17.0> 已标记为 latest。12 个附件已下载，`SHA256SUMS` 的 11 项全部匹配。
- 四个程序均为 Go `1.27.1`、对应 Linux 架构、`CGO_ENABLED=0`、五个功能标签，模块版本 `v1.17.0`，`vcs.revision` 为上述来源且 `vcs.modified=false`；附带的 buildinfo 确认 Xray 固定为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260922055117-9fcf874e2114`，sing-box 仍为 `v1.14.0-yz.2`。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.17.0` 与 `latest` 指向同一 manifest `sha256:f424d767b24a5b3c56ce586790fc7401b428d3f6aed5347d9918cceed035885b`，包含 `linux/amd64`、`linux/arm64`；OCI 标签的 version 为 `v1.17.0`、revision 为上述来源。
- 回滚基线为 Node `v1.16.1`（核心 `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`）。配套面板无需同步升级。尚未在真实服务器执行线上更新。

## 升级版本检查（v1.16.1，已发布）

- Node 修改升级命令、安装器及机器操作结果上报；配套面板 `1.20.3`、前端 `0.4.3`。核心依赖、节点配置和服务手动重启入口未变。
- 默认升级固定最新正式 Tag，比较当前版本后决定是否进入原有校验及安装事务；显式 `--version` 保留历史回滚行为。
- 控制回报新增可选 `operation.result`：`updated`、`up_to_date`、`current_newer`。面板仅对升级的后两种成功结果允许不换进程完成；实际更新和手动重启仍要求新进程回报。错误码新增 `release_query_failed`、`current_version_failed`、`current_version_invalid`、`latest_version_invalid`。
- 旧面板不能完整处理新结果；部署顺序应先更新面板及前端，再更新 Node。新面板兼容 Node `v1.16.0` 不带结果字段的旧回报；旧 Node 的升级策略不会因更新面板而改变。
- 本地 `go test ./internal/agentcli` 通过，覆盖版本判断、正式版查询、远程执行去重及原有下载校验、回滚；`tests/upgrade_version_test.sh`、服务管理和默认内核脚本测试通过。
- Windows Git Bash 将 `ln -s` 生成为文件副本，目录迁移和名称迁移测试分别在管理入口及 `readlink` 断言失败；未跳过或弱化这些断言，仍需 Linux 环境复验。
- 发布核对：Tag `v1.16.1`，来源 `8443fb3ced88e1811a865de4ff7490ccb8b2129b`，CI `35665787739` 成功；Release <https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.16.1>。
- 12 个 Release 附件已下载，`SHA256SUMS` 全部匹配；GHCR `ghcr.io/p0me1oo/yz-agent:v1.16.1` 与 `latest` 指向 manifest `sha256:2fda8c14719f22bb72cda3ca0440806c6678ad0f5306b642540529223c79e218`，包含 `linux/amd64`、`linux/arm64`，OCI revision 为上述来源。

## 服务器远程管理（v1.16.0，已发布）

- 发布核对（2026-09-21）：固定 Tag `v1.16.0`，来源 `541cc67c1f886225c944f5c2d38091de8df5d872`，CI `35590758071` 全部成功。
- 正式 Release：<https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.16.0>。12 个附件已下载，`SHA256SUMS` 的 11 项全部匹配；双架构程序的实际构建来源一致，`vcs.modified=false`，核心固定依赖未变。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.16.0` 与 `latest` 指向 manifest `sha256:bcda43f7d8697847882f6e21434b4835e8c1b4c63426636fe637563a9ad9f35b`；包含 `linux/amd64`、`linux/arm64`，OCI revision 为上述来源，version 为 `v1.16.0`。
- 配套面板 `1.19.0`；回滚基线为 Node `v1.15.1`、面板 `1.18.1`。未执行线上更新。
- 新功能配套面板 `1.19.0` 和管理前端 `0.4.0`。旧面板返回 404 时原有服务不受影响；旧 Node 需先完成一次常规升级。
- `go.mod`、`go.sum` 和两个核心仓库未改动；双核心共用机器控制通道。
- 当前进程版本和进程标识用于上报，配置重载保留标识，服务重启产生新标识；执行器完成且新进程回报后面板才确认成功。
- 远程操作要求 Linux root 安装，以及 systemd（含 systemd-run）或 OpenRC（含 setsid）。复用已有 CLI 校验和回滚事务，本机全局执行锁避免同机实例并发操作。
- 安装目录 `remote-operations` 只保存任务及固定结果码，不含凭据；15 分钟超时只表示未确认，不强杀安装或回滚事务，执行锁一直保留到子进程结束。解析最新正式版的请求限时 30 秒。
- 已发布，未连接真实服务器。
- 本地 `go test ./...` 通过，包括两个核心、配置、控制通道及服务回归；后续执行器去重、迟到结果隔离及安装锁补充通过 `go test ./internal/agentcli ./internal/panel`。实际 systemd/OpenRC 服务操作尚未在真实服务器验证。
- Linux `amd64`、`arm64` 均以 `-mod=readonly -trimpath -buildvcs=true` 和 `with_quic with_utls with_wireguard with_acme with_clash_api` 构建通过。正式附件的 VCS revision 为发布来源，`vcs.modified=false`；两个固定核心依赖未变。

## 连接限制与超限日志修复（v1.15.1，已发布）

- 发布核对（2026-09-21）：固定 Tag `v1.15.1`，来源 `14450d777c35417645c51a48b28f2ea3b49aa0c0`，CI `35525200829` 全部成功。
- 最新正式 Release：<https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.15.1>。12 个附件已下载，SHA256SUMS 的 11 项全部匹配；四个程序的实际构建来源一致，`vcs.modified=false`，核心固定依赖未变。
- 镜像 `ghcr.io/p0me1oo/yz-agent:v1.15.1` 与 latest 的 digest 均为 `sha256:63873464d1675cc2c9497a4da8b3e1d08e0ca8d60009a5e07893aed2f5a50fec`；linux/amd64、linux/arm64 的 OCI revision 均为上述来源，version 均为 `v1.15.1`。
- 本地 Go 全量测试与带 with_quic 的核心中转、落地监听测试通过。配套面板 `1.18.1`，回滚基线为 Node `v1.15.0`；未执行线上更新。

- 中转修复：在共用服务层隔离落地普通用户全量、增量和轮询同步，防止内部 Shadowsocks 入站不支持用户更新后停止监听；两种核心均适用。配置重载仍更新内部凭据，失败配置不会被用户消息绕过；支持旧面板，建议配套面板 `1.18.1` 的增量推送过滤。与既有连接限制修复共用本修订版本。
| 项目 | 标识 |
| --- | --- |
| 修改基线 | `0435ed7`（`v1.15.0` 发布记录提交） |
| Go 模块 / 分支 | `github.com/P0me1oo/YZ-Agent` / `dev` |
| 修改范围 | 保留 Xray 超限日志提至 Info 的修复；两内核合并并发检查与名额占用，Xray 调度失败一次性回收，周期超限记录快照后清理 |
| 行为变化 | 并发准入不再超发，失败回收不泄漏或重复扣减；超限统计的次数与观测值在同一快照中读取，已删除用户的迟到事件被忽略；观测值指拒绝时已占用名额的最大值，含正在调度的连接 |
| 核心依赖 | 未修改，沿用 `v1.15.0` 的固定 Xray 与 sing-box 依赖 |
| 上报字段与配置 | 未修改，沿用 `v1.15.0` |
| 目标配套面板 | 兼容 YZboard `1.18.0`；`1.18.1` 另行修复后台生成用户及试用套餐的限制同步 |
| 发布信息 | 已发布，详见本节发布核对 |

## 连接数限制（v1.15.0，已发布）

| 项目 | 标识 |
| --- | --- |
| 正式来源 Tag / commit | `v1.15.0` / `fd3fadf55df303afcff043c3ff25bdebda9ccc14` |
| 正式 Release | [v1.15.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.15.0)，2026-09-19 发布，已核对为最新正式 Release；12 个附件：两个架构的 `yz-agent`、同内容的 `xboard-node` 兼容附件、`xbctl` 迁移附件、安装器、四份构建信息和 `SHA256SUMS` |
| 发布 CI | [35446867828](https://github.com/P0me1oo/YZ-Agent/actions/runs/35446867828)：测试、双架构构建、镜像版本校验和 Release 全部通过 |
| 不可变镜像标签 | `ghcr.io/p0me1oo/yz-agent:fd3fadf55df303afcff043c3ff25bdebda9ccc14`；`v1.15.0` 与 `latest` 已核对指向同一镜像，可匿名获取 |
| 镜像索引 | `sha256:22f525717a5afd00e8be87a43e897e5b0682cb31463e07061b4fcff17e4c2f9f` |
| 平台与 OCI 标识 | `linux/amd64`、`linux/arm64`；两架构均为 `revision=fd3fadf55df303afcff043c3ff25bdebda9ccc14`、`version=v1.15.0` |
| 修改基线 | `cf4a51097930b765be3bd64baccec1baa0608c0d` |
| Go 模块 / 分支 | `github.com/P0me1oo/YZ-Agent` / `dev` |
| 修改范围 | 新增每用户并发连接数与每秒新建连接数上限的准入判断，并汇总超限事件随状态上报回传面板 |
| 内核接入 | Xray 和 sing-box 各自在新连接路径上接入；共用 `internal/model` 的 `ConnLimiter` 接口，避免内核包反向依赖 `internal/limiter` |
| 核心依赖 | 未修改。Xray 与 sing-box 沿用原有固定依赖和兼容副本 |
| 新增依赖 | 无。令牌桶沿用已有的直接依赖 `golang.org/x/time v0.15.0` |
| 上报字段 | 状态上报新增可选 `limit_events`，元素为 `{user_id, kind, limit, observed, count}`，`kind` 取 `conn` 或 `rate` |
| 独立部署配置 | `standalone.users[].conn_limit`、`conn_rate_limit`，省略或填 0 表示不限制 |
| 新增指标 | `ConnLimitEvents`，进程启动以来连接数或速率超限被拒的累计次数 |
| 向后兼容 | 面板未下发新字段时用户上限为 0，全部走无锁快速路径，不做计数也不解析用户标识，行为与 `v1.14.0` 一致 |
| 目标配套面板 | YZboard `1.18.0`，已发布。连接数限制与权限组排序同版发布，面板侧的连接数限制记录见该版本条目 |
| 本地验证 | `go test ./...` 全部包通过；覆盖限流器重建与令牌桶调速、内核准入、上报事件快照和面板客户端载荷 |
| 未在本地验证 | 未与真实面板或真实客户端做端到端联调；未在真实流量下核验并发与速率的限速效果 |

本次同时推送了 `dev` 分支和 `v1.15.0` 标签，两次工作流并发运行且都写入 `ghcr.io/p0me1oo/yz-agent:<完整 commit>`，分支那次覆盖了标签那次，使该标签一度指向 `version` 为 commit 字符串的分支构建。`v1.15.0` 与 `latest` 未受影响，重跑标签工作流后三个引用已指向同一镜像。后续发布应先推标签、确认完成后再推分支。

## 当前正式发布（v1.14.0，2026-09-15）

展示名与 GitHub 仓库统一为 `YZ-Agent`，程序、服务与管理命令使用 `yz-agent`，Go 模块为 `github.com/P0me1oo/YZ-Agent`，GHCR 发布目标为 `ghcr.io/p0me1oo/yz-agent`。旧 `/etc/xboard-node` 安装数据迁到 `/etc/yz-agent`；节点通过 `yz-agent run` 启动。面板通信格式及固定双核心依赖保持原有约定。

本次仅发布 Node 仓库的改名与迁移变更；当前安装、升级和回退命令见 [README](README.md#升级)。

| 项目 | 标识 |
| --- | --- |
| 正式来源 Tag / commit | `v1.14.0` / `1bd29cbf23a72c682f25b66beae3ec874b527501`；后续发布记录提交不改变构建来源 |
| Node 上游基线 | `cedar2025/xboard-node` 的 `v1.13` / `0a29338e1f102a462363ce3527417029f89bab28` |
| Release | [v1.14.0](https://github.com/P0me1oo/YZ-Agent/releases/tag/v1.14.0)；发布时间 `2026-09-14T17:37:19Z`，对应新加坡时间 2026-09-15；已核对为 GitHub 最新正式 Release |
| 正式发布 CI | [34874770653](https://github.com/P0me1oo/YZ-Agent/actions/runs/34874770653)，测试、双架构构建、镜像与 Release 全部通过 |
| 安装附件 | 两个架构的 `yz-agent`、同内容的 `xboard-node` 兼容附件、`xbctl` 迁移附件、安装器、四份构建信息及 SHA256SUMS，共 12 个 |
| 镜像 | `ghcr.io/p0me1oo/yz-agent:v1.14.0`，支持匿名拉取；完整提交标签与 `latest` 指向同一镜像 |
| 不可变镜像标签 | `ghcr.io/p0me1oo/yz-agent:1bd29cbf23a72c682f25b66beae3ec874b527501` |
| 镜像索引 | `sha256:92b1b6ff60d9e99aa7c36df6cb5d6dcdc115a3566ad1438f3436a6fb24de7aec` |
| 镜像平台与 OCI 标识 | `linux/amd64`、`linux/arm64`；两架构均为 `revision=1bd29cbf23a72c682f25b66beae3ec874b527501`、`version=v1.14.0` |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`；实际 replacement 为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260907200713-b4caa82d6414` |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427`；实际 replacement 为 `github.com/P0me1oo/YZ-sing-box v1.14.0-yz.2` |
| 面板兼容核对 | 只读核对当前面板 `1.15.2` / `c5333caef4d917aa3d9b00d5205a8a7f80ddab30` 的机器安装入口；旧下载地址和原参数继续有效，通信格式不变，不要求配套发布面板 |
| 回滚基线 | Node `v1.13.1` / `ebc52dfd522c140bb03ac34940b46ad77523c58c`；旧镜像 `ghcr.io/p0me1oo/yzboard-node:v1.13.1`，索引 `sha256:6cd65852f0c11a85296660add721f843a6f94d0f7b0ccc81d72e72076638b1eb` |

Linux 正式 CI 完成 `make test`：20 个安装目录场景、68 个名称与目录迁移场景、2 个原目录恢复检查、2 个防火墙回退清理检查及服务模板、默认内核检查全部通过；完整 Go 测试与六个依赖测试包的数据竞争检测通过。发布前修复了部分 Bash 版本在错误回调中沿用原失败状态的问题，目录尚未搬迁时能够按原身份恢复服务。

12 个 Release 附件已下载，实际 SHA256 与 GitHub 附件摘要一致；SHA256SUMS 的 11 项记录全部匹配。两个旧程序名附件与对应的 `yz-agent` 内容一致。四个程序的实际构建信息与附件记录一致，均为 Go `1.26.4`、模块版本 `v1.14.0`、对应 Linux 架构、`CGO_ENABLED=0`、上述来源与 `vcs.modified=false`；两份核心 replacement 及模块校验值匹配固定依赖，`xbctl` 不链接核心。

四个程序内嵌的安装器与正式 `install.sh` 及固定提交中的文件逐字节一致。新旧仓库的 `releases/latest/download/install.sh` 地址都返回本版安装器，SHA256 为 `31131e24ace7bcda452cb1df5cf95e18cddf94a8e8229729e59b094983f665a9`。两个架构的镜像均在 CI 中执行了版本检查；匿名获取的索引、平台清单、配置及 OCI 标识与正式来源一致，入口为 `yz-agent`，默认参数为 `run -c /etc/yz-agent/config.yml`。

| 正式附件 | SHA256 |
| --- | --- |
| `yz-agent-linux-amd64` | `11304b2f3f27be786b68e50f5439cd67eee82fb7941d9ebce3b28576e33e895f` |
| `yz-agent-linux-arm64` | `86377c7642c4be2c1e3fa8df92c163174c154f634b5573b85a2196f7acca86a5` |
| `xboard-node-linux-amd64` | `11304b2f3f27be786b68e50f5439cd67eee82fb7941d9ebce3b28576e33e895f` |
| `xboard-node-linux-arm64` | `86377c7642c4be2c1e3fa8df92c163174c154f634b5573b85a2196f7acca86a5` |
| `xbctl-linux-amd64` | `96ac64b20ea4de689aa3f56b8705702e4b08b72ed0b51e80848388133b212e74` |
| `xbctl-linux-arm64` | `9b99545cc37b59741ace2a363ac1bd9295e8e1494f5665ec7dbe6ed14e430292` |
| `install.sh` | `31131e24ace7bcda452cb1df5cf95e18cddf94a8e8229729e59b094983f665a9` |
| `SHA256SUMS` | `76a3ddb604758d5ca74272669c56038140153edd7e2936ea4e4bb46821b26d35` |
| `yz-agent-linux-amd64.buildinfo.txt` | `7df894896673b1efa557ecafbd48b2aad8ec9d8bae4d9855357255c039eaa293` |
| `yz-agent-linux-arm64.buildinfo.txt` | `bd6882d0d97e190c611454b2b10fa8ea86314b3f69ff46fc455c47a43b779f2b` |
| `xbctl-linux-amd64.buildinfo.txt` | `607bb07dc986b9a0147e816d6f30396552a4a7c7a4a2dffa1ff3d46bd5bc080e` |
| `xbctl-linux-arm64.buildinfo.txt` | `c5e19bbeb778123b12cce11c9770410c5e1bc52207f5c1c497aef614585a9f8e` |

| 镜像平台 | 平台 manifest |
| --- | --- |
| `linux/amd64` | `sha256:334f3d03b2f893d4426a552cb7d301bfa7e802739b940289d7c02ca7fbfdadeb` |
| `linux/arm64` | `sha256:73e7c069a77bf59cdb3c290b3fb52103f4d06b6c47eb22dbf6cf67f8e8841996` |

本次只需更新 Node。仍使用 YZ 旧版 `xbctl` 的服务器先执行两次 `xbctl upgrade`：第一次更新程序和升级器，第二次完成名称与目录迁移；随后使用 `yz-agent version` 和 `yz-agent service status` 检查。已完成改名的安装使用 `yz-agent upgrade` 常规更新。Docker 部署同步使用新镜像地址和 `/etc/yz-agent` 容器内配置挂载路径；服务器操作由用户执行。

## 上一正式发布（v1.13.1，2026-09-10）

| 项目 | 标识 |
| --- | --- |
| Node 正式版本 | `v1.13.1`；Tag、Release、安装包及双架构镜像已发布并核验 |
| 正式来源 Tag / commit | `v1.13.1` / `ebc52dfd522c140bb03ac34940b46ad77523c58c`；后续发布记录提交不改变此构建来源 |
| Node 上游基线 | `cedar2025/xboard-node` 的 `v1.13` / `0a29338e1f102a462363ce3527417029f89bab28` |
| Release | [v1.13.1](https://github.com/P0me1oo/YZboard-Node/releases/tag/v1.13.1)，当次正式版本；发布时间 `2026-09-09T16:56:00Z`，对应新加坡时间 2026-09-10 |
| 正式发布 CI | [34378744231](https://github.com/P0me1oo/YZboard-Node/actions/runs/34378744231)，全部通过；来源为本节固定提交 |
| 正式安装附件 | Node、xbctl 各两个 Linux 架构，安装器、四份构建信息和 SHA256SUMS，共 10 个附件 |
| 正式镜像 | `ghcr.io/p0me1oo/yzboard-node:v1.13.1`；完整提交标签和 `latest` 已核对指向同一镜像 |
| Docker manifest | `sha256:6cd65852f0c11a85296660add721f843a6f94d0f7b0ccc81d72e72076638b1eb` |
| Docker 平台与 OCI 标识 | `linux/amd64`、`linux/arm64`；两架构均为 `revision=ebc52dfd522c140bb03ac34940b46ad77523c58c`、`version=v1.13.1` |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`；实际 replacement 为 `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260907200713-b4caa82d6414` |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427`；实际 replacement 为 `github.com/P0me1oo/YZ-sing-box v1.14.0-yz.2` |
| 配套面板 | [v1.13.3](https://github.com/P0me1oo/YZboard/releases/tag/v1.13.3) / `f88d243b7e7683e183bf0a3d62af1173220b0855`，已正式发布；包含上游同步、默认内核和 64 MiB 插件上传 |
| 配套面板镜像 | `ghcr.io/p0me1oo/yzboard:1.13.3-f88d243`；manifest `sha256:fe398445e0f793c50585f184e1b6babcb80bd33379297676c7d03612b381330e`；版本别名及 `latest` 一致，包含两个 Linux 架构 |
| 上一正式 Node（回滚） | [v1.13-yz.24](https://github.com/P0me1oo/YZboard-Node/releases/tag/v1.13-yz.24) / `af69ef598f4f75b5bfa0509b1e1d01a653378d47` |
| Node 回滚镜像 | `ghcr.io/p0me1oo/yzboard-node:v1.13-yz.24`；manifest `sha256:86c8e0f646ae124fbf44e862bdf3796a5090dd9bb66856826ced8c68662dae24`，两个架构及来源已核对 |
| 面板回滚镜像 | `ghcr.io/p0me1oo/yzboard:1.13.0-2f29916`；来源 `2f2991633d7f9d841165e68e66aff50af494cce3`；manifest `sha256:376fc1668d9a51531098b4d35c0787fe3d4e8e3a10d9b93ca3e720d1cd71cd20` |

Linux 正式 CI 完成 `make test`：安装器服务、默认内核和路径测试，全量 Go 与六个相关依赖包的数据竞争检测均通过；随后完成双架构构建、构建来源核验及两个架构的镜像版本运行检查。amd64 的 Node、xbctl 已执行版本检查，arm64 Node 镜像经 QEMU 执行版本检查。

10 个 Release 附件已下载，实际 SHA256 逐个匹配 GitHub 附件摘要；`SHA256SUMS` 中的 9 项记录均匹配对应附件。安装器内容与固定提交逐字节一致。四个程序的实际 `go version -m` 输出与构建信息附件一致，均为 Go 1.26.4、对应 Linux 架构、模块版本 `v1.13.1`、`CGO_ENABLED=0`、上述来源和 `vcs.modified=false`。Node 的实际核心 replacement 及模块校验值保持固定；xbctl 不链接核心。

| 正式附件 | SHA256 |
| --- | --- |
| `xboard-node-linux-amd64` | `fb41a70ed8b300d16ef7b3e7d6903076ef592e2b0f0e591e88c73256a681c60e` |
| `xboard-node-linux-arm64` | `7eb314ba70caa8262dd59c87d2e32b6a098408b149b12e3346f016ef29574d07` |
| `xbctl-linux-amd64` | `eda43f8449738c6f129a04aa1baf98b45e01ba6647b1701ccc7516664ba87dc1` |
| `xbctl-linux-arm64` | `d2c2009b50217a875b9097a183524ad330748d7feef5af51f3318c341990831f` |
| `install.sh` | `b884dd685a95ec4890a5335c2f742fa8615ef85968cb825d7d1116f3fb5b7491` |
| `SHA256SUMS` | `3a4c35e720b6e661261da38e3008c7995d14cb61d8c721fccbddf81b5b79d407` |
| `xboard-node-linux-amd64.buildinfo.txt` | `f9bf5349e7d6af1411886ef3541ab52e887fd81fc0f0177e6f90e161578ace1c` |
| `xboard-node-linux-arm64.buildinfo.txt` | `9cda7b4b39f6b51c12f923e1e7c9304c0b0354f8328dea2925228d18746ba4ac` |
| `xbctl-linux-amd64.buildinfo.txt` | `734aa1da9c9e0251c4d20340e8359f120d62951dc2f942bec8bdd59d7d223f32` |
| `xbctl-linux-arm64.buildinfo.txt` | `c8e9f5b09d56c892e577f62247fe38ecd2a2204c2dc9818ec2bea2c532952de4` |

通过匿名 GHCR 接口核对版本、完整提交及 `latest` 标签，镜像索引、平台清单和配置的实际 SHA256 全部一致；两个架构的 OCI version 与 revision 均符合本节来源。

| Node 镜像平台 | 平台 manifest |
| --- | --- |
| `linux/amd64` | `sha256:c01154c7cea2db68514a2b8c281eb9e2aaf2491ead9c724671d4c82d0f3ff34a` |
| `linux/arm64` | `sha256:591d67e0a4b9d843e337248af07159c1d4af5c35fb2e9bddb1c690f80c3db8bf` |

服务器更新由用户执行，顺序为 Node `v1.13.1`、面板 `v1.13.3`。常规 Node 升级使用 `sudo xbctl upgrade --version v1.13.1`，再用 `sudo xbctl version` 和 `sudo xbctl service status` 检查；保留上表历史版本作为回滚基线。

## 新建绑定默认内核（v1.13.1，已发布）

| 项目 | 标识 |
| --- | --- |
| 本版 Node 版本 | `v1.13.1`，标准三段正式版本；替代此前未发布的 `v1.13-yz.25` 计划，正式产物见顶部记录 |
| 修改基线 | `af69ef598f4f75b5bfa0509b1e1d01a653378d47` |
| 配套面板 | `1.13.3`；面板新建节点默认 sing-box，VLESS 默认 Xray，并下发明确的 `kernel_type` |
| 安装与绑定 | 未指定 `--kernel` 的新绑定默认 `singbox`，VLESS 默认 `xray`；单节点未指定协议时读取面板配置，面板明确选择的内核优先 |
| 已有实例 | 升级不改配置；重复安装或绑定时，未显式指定内核则保留原内核配置和继承关系；无效的已有配置不被覆盖 |
| 历史省略值 | 配置文件和环境变量部署没有指定内核时继续按 Xray 加载，防止旧部署在升级后切换内核；新建配置由 xbctl 显式写入默认值 |
| 机器模式 | 仍以面板每个节点下发的内核为准，新机器的 sing-box 默认值不会覆盖已有节点下发的 Xray 或 sing-box |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`，未修改 |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427`，未修改 |

单节点新绑定仅提供编号时，使用本次安装凭据读取现有 V1 配置接口，确认协议与面板已选择的内核；不保存接口响应或额外凭据。查询失败、缺少协议或内核无效时停止创建配置。传入 `--node-type vless` 可直接使用 Xray 默认值，也可以通过 `--kernel` 显式选择；已有绑定不因面板暂时无法连接而重新选择内核。

机器模式由配套面板分别选择每个节点的内核。新建 Docker 部署示例显式设置 `kernel=singbox`，VLESS 则设为 `kernel=xray`，旧的环境变量部署不会因升级而改变省略值的含义。

2026-09-09 本地验证使用 Go `1.26.4`、`windows/amd64`。测试覆盖新建、重复安装、旧格式与多实例继承、显式内核覆盖、面板协议发现、错误配置保留，以及机器模式下两种默认值与两种节点内核的组合。

| 验证项 | 结果 |
| --- | --- |
| Go 回归 | `go test -mod=readonly -count=1 -p=1 -tags "with_quic with_utls with_wireguard with_acme with_clash_api" ./...` 全部通过；未启用 `-race` |
| 单节点协议发现 | 补齐自动发现后，重新运行 `go test -mod=readonly -count=1 ./cmd/xbctl ./internal/panel ./internal/config` 通过，覆盖 VLESS 例外、面板显式选择、查询失败和离线重复绑定 |
| 安装器 | Bash 语法检查、`tests/install_kernel_defaults_test.sh` 和 `tests/install_service_manager_test.sh` 通过；安装器测试使用参数替身，不操作真实服务 |
| 面板接口 | 配套面板 116 项测试、1927 个断言通过；V1 仅用节点编号可返回协议和内核，V2 机器发现与配置下发保留已有节点内核 |
| Linux 构建 | Node 与 xbctl 的 `linux/amd64`、`linux/arm64` 四个构建通过，使用 `CGO_ENABLED=0`、`-mod=readonly -trimpath -buildvcs=true`，验证版本为 `v1.13-yz.25-dev` |
| 构建来源 | 四个程序的 `vcs.revision` 均为本节修改基线，`vcs.modified=true`；Node 实际替换模块仍为上表两份固定核心依赖，属于未提交源码的验证产物 |

以上为 2026-09-09 的开发验证记录，原开发构建名称和摘要不改写为正式版本。正式发布使用提交后的固定 `v1.13.1` Tag，已完成 Linux 完整测试、双架构构建、安装包校验和镜像版本检查，实际结果见顶部正式发布记录；服务端核心依赖沿用上表版本。

从本版起，新正式 Tag、Release 和程序版本使用 `v<主版本>.<次版本>.<修订号>`；上游基线单独记录。历史 `-yz.N` Tag、Release 与镜像保持原样，安装器和 `xbctl upgrade` 继续支持显式下载旧版。发布顺序为 Node `v1.13.1`、面板 `v1.13.3`。

以下各节保留此前的开发和历史发布记录，其中“未发布”“待发布”等状态仅对应当时的验证阶段。当前正式版本及最近回滚基线以顶部 `v1.14.0` 发布记录为准。

## 直连出站切换兼容（v1.13-yz.24，未发布）

| 项目 | 标识 |
| --- | --- |
| 目标 Node 版本 | `v1.13-yz.24`；当前为本地源码修改，尚未创建 Tag、Release 或发布镜像 |
| 修改基线 | `b5ce51f5dea000545d8a4ea6adde0074a9ee7146` |
| 修改范围 | Node 的 sing-box 直连出站参数转换、单一源地址约束、错误传递及相关测试 |
| 主控兼容 | 沿用现有 `custom_outbounds` 与节点内核选择字段，面板无需修改保存格式 |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`，未修改 |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427`，未修改 |
| 旧配置兼容 | 转换 `ForceIPv4`／`ForceIPv6`、`AsIs` 和单一源地址绑定；原始面板配置不被改写，其他原生选项按目标内核校验 |
| 验证状态 | 本地全量 Go 测试、相关依赖测试和双架构构建通过；数据竞争检测与安装器路径测试受本机环境限制，详见下文；尚未发布或更新服务器 |

2026-09-09 本地验证使用 Go `1.26.4`、`windows/amd64`，完整功能标签为
`with_quic with_utls with_wireguard with_acme with_clash_api`。

| 验证项 | 结果与范围 |
| --- | --- |
| 原问题复现 | 修改前的 sing-box 配置解析以 `unknown field "domainStrategy"` 失败，与服务器诊断结果一致 |
| 全量 Go 测试 | `go test -mod=readonly -count=1 -p=1 -tags "with_quic with_utls with_wireguard with_acme with_clash_api" ./...` 通过；未启用 `-race` |
| 出站兼容回归 | 固定内核解析、参数冲突、原始配置不变、SS2022 AES-128／AES-256、域名 TCP／UDP、IPv4／IPv6 实际源地址、错误地址族拒绝、路由预解析、UDP 会话后续目标和 IPv4 映射地址通过 |
| 生命周期回归 | 首批用户、重复同步与重载、停止恢复、错误配置修正、旧格式与原生绑定互换及流量恰好累计通过 |
| 依赖回归 | `Makefile` 列出的 AnyTLS、两份 SS2022、Xray singbridge／Hysteria 和 sing-box gRPC 共六个包的普通测试通过；依赖未修改 |
| 安装器测试 | `tests/install_service_manager_test.sh` 通过；`tests/install_paths_test.sh` 在 Git Bash 默认模式下因符号链接被复制为普通文件而无法通过 `fresh` 场景，启用 `MSYS=winsymlinks:nativestrict` 后明确报 `Operation not permitted`；未修改或弱化测试 |
| 数据竞争检测 | 已尝试设置 `CGO_ENABLED=1` 运行 `go test -race`，编译阶段报 `C compiler "gcc" not found`，未完成检测 |
| Linux 构建 | Node 与 xbctl 的 `linux/amd64`、`linux/arm64` 构建通过，使用 `-mod=readonly -trimpath -buildvcs=true`、`CGO_ENABLED=0`，临时版本为 `v1.13-yz.24-dev` |
| 构建来源检查 | 四个程序的 `vcs.revision` 均为上述修改基线，`vcs.modified=true`；Node 的内核版本、替换模块与校验值保持上表固定依赖；这些是本地未提交修改的验证产物 |

跨内核转发测试仅使用回环监听、内存生成的测试身份和本地 DNS。Xray 测试配置单独放行回环目标，以满足其 freedom 出站的默认私有地址限制。
正式发布前仍需在具备 C 编译器和原生符号链接的 Linux 环境完成 `make test`；本次没有执行 Linux 程序或更新生产节点。

## 自动防火墙与端口跳跃（v1.13-yz.24，待发布）

| 项目 | 标识 |
| --- | --- |
| 目标 Node 版本 | `v1.13-yz.24`；本轮为功能开发和隔离验证，尚未创建正式 Tag、Release 或镜像 |
| 功能开发基线 | `1d74d19cbb738e6fcde466361c24a186b8deec60` |
| 功能提交 | `ade17c59c021fdeeec7a19c4ebb5e5cb9ccce17f` |
| 并行安装器改动 | 合并固定提交 `b5ce51f5dea000545d8a4ea6adde0074a9ee7146`，保留 `v1.13-yz.23` 的自定义程序目录及升级回滚 |
| 已验证构建来源 | `7b3a7b434790ecf7238b4977d02db5610b4db7e5`；独立分支构建 `v1.13-yz.24-dev`，Node 与 xbctl 的两个 Linux 架构、来源及摘要均通过检查 |
| 配套面板 | `1.13.0`，功能提交 `cee871e25a54b180e384346689664f538c8c2887`；通过 `port_hopping` 下发端口集合，`server_port` 保持单一监听端口 |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6` |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427` |
| 修改范围 | Node 防火墙生命周期、UFW/firewalld、nftables/iptables、端口集合、配置和 xbctl 配置保留；没有修改核心仓库或依赖 |
| 验证记录 | [防火墙与端口跳跃验证](docs/firewall-validation.md) |
| 使用和回滚 | [配置说明](docs/firewall-port-hopping.md)；回退 Node `v1.13-yz.23` 前先准备手工规则或取消跳跃，再正常停止新版回收规则 |

下方正式发布引用仍指向已经发布的版本。本轮构建来源和校验值单独记录，不将开发构建列为正式发布。

## 自定义程序目录（v1.13-yz.23）

| 项目 | 标识 |
| --- | --- |
| 当前正式 Node 版本 | `v1.13-yz.23`；Tag、Release、双架构安装包及镜像已发布并校验 |
| 正式来源 commit | `1944c8eb7982c4f6156d6adff8e8a734cdc1813b` |
| 本次修改基线 | `1d74d19cbb738e6fcde466361c24a186b8deec60` |
| 修改范围 | 安装器、xbctl 的程序目录与升级回滚、systemd/OpenRC 服务路径及相关测试 |
| 配置与主控兼容 | 保留 `/etc/xboard-node` 和原日志位置；主控通信、配置格式及两个内核的依赖均未变更 |
| 旧安装 | 无目录记录时使用 `/usr/local/bin`；可使用新安装器的 `upgrade --bin-dir` 迁移 |
| 旧版本回退 | 自定义目录下拒绝缺少目录支持的旧 xbctl；先用新安装器迁回默认目录，再回退到 `v1.13-yz.22` 等旧版本 |
| 验证范围 | 本地和 Linux CI 的安装、迁移、错误与中断恢复；正式产物验证见下文，过程与限制见 [自定义安装目录说明](docs/custom-install-directory.md) |

## HY2 ECH 前置入口（v1.13-yz.22）

| 项目 | 标识 |
| --- | --- |
| 该版 Node 版本 | `v1.13-yz.22`；Tag、Release、双架构安装包及镜像已发布 |
| 本次 Node 修改基线 | `0066db507d5fe26698528175d69e30522fa2f4ce` |
| 配套面板版本 | `1.12.0`，正式来源 `c2d6873ec055dbb8d48184eb296d50db6c85e529` |
| Xray 固定依赖 | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6`，本次没有修改核心 |
| sing-box 固定依赖 | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427`，本次没有修改依赖 |
| 修改范围与验证 | HY2 ECH 密钥写入、运行配置与中转校验、实际握手及中转；见 [验证记录](docs/hy2-ech-validation.md) |

以下记录 `v1.13-yz.23` 的正式发布结果；Node 回滚基线为 `v1.13-yz.22`，面板沿用 `1.12.0`。`yz.22` 的验证保留在历史发布记录中。

## v1.13-yz.23 发布引用与回滚基线（历史记录）

| 项目 | 标识 |
| --- | --- |
| Node 本版版本 | `v1.13-yz.23`；固定来源使用同名 Git Tag |
| Node 本版来源 commit | `1944c8eb7982c4f6156d6adff8e8a734cdc1813b` |
| 上一正式 Node 版本（回滚） | `v1.13-yz.22`；自定义目录安装需先用新版安装器迁回 `/usr/local/bin` |
| Node 适用分支 | `upgrade/singbox-v1.14.0` |
| Node 上游发布基线 | `v1.13` |
| Node 上游基线 commit | `0a29338e1f102a462363ce3527417029f89bab28` |
| Node 本版 Release | [v1.13-yz.23](https://github.com/P0me1oo/YZboard-Node/releases/tag/v1.13-yz.23)；完整来源、架构和校验值由附件中的构建信息与 SHA256SUMS 固定 |
| Node 回滚 Tag / commit | `v1.13-yz.22` / `2aa021b65481a14b1d34ff9f594939387c5f0f05` |
| Node `yz.19` 修复基线 | `89c2753390356f51df3d8fc133ae8064fa8ed669` |
| Node `yz.17` 验证构建 commit | `ada7bb60b18bf14b80e171030b82bc0f3412beb6` |
| Node Release 构建工具链 | `Go 1.26.4`（`go.mod` 要求 `go 1.26`） |
| Node Release 构建 | Node、xbctl 的 `linux/amd64` 与 `linux/arm64` 安装包、安装器、四份构建元数据和 SHA256SUMS，共 10 个附件 |
| Node 本版 Docker 标签 | `ghcr.io/p0me1oo/yzboard-node:v1.13-yz.23`；完整提交标签和 `latest` 已同步并核对同一 digest |
| Node 本版 Docker manifest | OCI index `sha256:e041bab08ea982bd205cbe72e93509175de79cbb2c827f73e80d7c7ea76810c2`；包含 `linux/amd64` 与 `linux/arm64` |
| Node 回滚 Docker manifest（yz.22） | OCI index `sha256:8c831eca80ebc66680055e0f6f443a2c0e1830a28fc6bab638fc7a0487a54235`；包含 `linux/amd64` 与 `linux/arm64` |
| 历史 Docker manifest（yz.16 记录） | OCI index `sha256:f3e0895ebc04ac603158a5b96413e7695e5c7a1abd596ee864d7d4852b0b4665`；用于历史版本审计 |
| Node 本版 Docker OCI 标识 | 两架构均为 `revision=1944c8eb7982c4f6156d6adff8e8a734cdc1813b`、`version=v1.13-yz.23` |
| YZboard 兼容版本 | `1.12.0`；沿用 `yz.22` 的通信与内核配置，本次安装目录修改不要求更新面板 |
| YZboard 本版来源 commit | `c2d6873ec055dbb8d48184eb296d50db6c85e529`，Tag `v1.12.0` |
| YZboard 本版镜像 | `ghcr.io/p0me1oo/yzboard:1.12.0-c2d6873`；manifest `sha256:39065c1b1fb66537e62f8b18f8c44c21a8ae0e64b3d120944573a17cfd471aa6` |
| 历史 YZboard 兼容代码 | `f91568d72ffb55205cbcd9b15a8476283a017683`（面板 `v1.11.0`） |
| 历史 YZboard 镜像（1.11.0） | `ghcr.io/p0me1oo/yzboard:1.11.0-f91568d`；manifest `sha256:9ec52732a2f93f77e1ae6f34e314cf9399b26a8c4febf4a82db2e32cd7e651b4` |
| Xray 官方仓库 | `XTLS/Xray-core` |
| Xray 上游预发布 Tag | `v26.7.11` |
| Xray 上游 Tag commit | `50231eaff98ccc31b5cbd247a721c16e97fe5ec1` |
| YZ-Xray-core 源码 Tag | `v26.7.11-yz.6` |
| YZ-Xray-core 当前已固定版本 / commit | `v26.7.11-yz.6` / `b4caa82d6414196565599c19ebc1b53e331349b6` |
| Node 当前 Xray replace | `github.com/P0me1oo/YZ-Xray-core v0.0.0-20260907200713-b4caa82d6414` |
| Xray 模块校验值 | `h1:s4BnktK25n8oj8+sQmfD2n86e+JmekassicYU4F+YFs=` |
| YZboard 兼容标识 | `xray-v26.7.11-yz.6`（面板 `1.12.0`） |
| sing-box `require` 版本 | `v1.14.0` |
| sing-box 实际 replacement | `github.com/P0me1oo/YZ-sing-box v1.14.0-yz.2` |
| sing-box 官方基线 | `v1.14.0` / `0b8995879f29a9b98ee027bc17b75e101445b238` |
| sing-box 兼容仓库 | [P0me1oo/YZ-sing-box](https://github.com/P0me1oo/YZ-sing-box)；保留用户、路由热更新和 Mieru |
| sing-box 兼容 Tag / commit | `v1.14.0-yz.2` / `09615a105e219076330d9d2a25ea1e2e733d5427` |
| sing-box 模块校验值 | `h1:KL0agFYXpL1qEUsa+toI8VhlUVuQser2AVYL3unVkKk=` |
| sing-box 验证依赖 | 正式 `go.mod` 使用远程固定 Tag；前期隔离实测使用同一兼容源码的本地 replacement |
| AnyTLS 上游基线 | `anytls/sing-anytls v0.0.11` / `130d2e61b8895727bfed4942c535e91b246a9603` |
| AnyTLS 实际 replacement | `./compat/sing-anytls`，随 Node 固定提交构建；仅修复流关闭状态和回调的并发访问，来源与移除条件见 [补丁说明](compat/sing-anytls/README.yz.md) |
| SS2022 原模块基线 | `sing-shadowsocks v0.2.8` / `e0612494bafdd1429e9632bc52fd278585d28690` |
| SS2022 实际 replacement | `./compat/sing-shadowsocks`，关闭补丁随 Node 固定提交构建，来源与移除条件见 [补丁说明](compat/sing-shadowsocks/README.yz.md) |

Node 自身版本保持独立，不伪装成 Xray 版本。Node 延续上游 `v1.13` 版本线；`yz.5` 支持首版 Shadowsocks 中转，`yz.6` 至 `yz.9` 延续既有安装、出站和用户同步修订，`yz.10` 新增 VLESS 落地、VLESS Encryption 和当前 Xray 传输矩阵，`yz.11` 为安装器与 `xbctl` 增加 Alpine Linux/OpenRC 生命周期支持，`yz.12` 修复机器模式首个用户同步与失败回滚，`yz.13` 增加 REST/WS 双通道对账、ETag 事务回滚和权威设备快照，`yz.14` 增加 SS2022 进程内时间校准、健康状态和主动诊断，`yz.15` 增加机器模式节点级内核选择，`yz.16` 增加用户-落地节点流量归属上报，`yz.19` 明确失败配置停止和健康失败状态，不自动恢复旧配置。Xray 的上游版本、YZ fork patch 版本和 Node 发布版本分别记录，便于升级、回滚和定位构建来源。

先前的 `v0.1.0-yz.1` Tag 保留用于审计，但其版本低于上游 `v1.13`，不作为部署或升级目标，也不创建对应 Release。

`yz.17` 将 sing-box 官方基线更新为 `v1.14.0`，修复 UDP 统计、用户更新并发、稳定认证身份、路由更新回滚和 Mieru 监听生命周期。兼容源码与 Node 的 Xray 依赖独立；本次没有修改 YZboard 或 YZ-Xray-core。

正式 `go.mod` 与 `go.sum` 固定两个主内核的远程版本和校验值；AnyTLS 与 SS2022 兼容源码随 Node 提交固定。服务器安装版本由用户执行升级后改变。

## v1.13-yz.23 发布验证（2026-09-09）

Node 的 [发布前 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34269113262/attempts/2) 与
[正式发布 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34270886003) 均从
`1944c8eb7982c4f6156d6adff8e8a734cdc1813b` 执行完整 Linux `make test`。
各完成 690 项 Go 测试及子测试、20 个新增安装器场景和已有服务文件测试，无失败、无跳过、无数据竞争报告。
发布前发现并修复了 Linux Bash 信号退出后重复回滚的问题；另一次既有 HTTPUpgrade 用例的 `EOF`、同提交重跑和本地复验结果见 [过程记录](docs/custom-install-directory.md)。

正式 Release 发布时间为 `2026-09-08T19:57:07Z`，对应新加坡时间 2026-09-09。
10 个附件已下载，逐个核对 GitHub 附件摘要与 `SHA256SUMS`；安装器内容与固定提交一致。
四个二进制的实际构建信息与附件逐项一致，均为 Go 1.26.4、对应 Linux 架构、`CGO_ENABLED=0`、
上表来源和 `vcs.modified=false`。Node 程序实际解析到上表固定内核、模块校验值和本地兼容模块；xbctl 不链接内核。
CI 已运行 amd64 的 Node、xbctl，以及两个架构的 Node 镜像，确认版本与来源；arm64 镜像版本检查通过 QEMU 执行。

| 正式产物 | SHA256 |
| --- | --- |
| `xboard-node-linux-amd64` | `849ac862547850481d4d49c1697858088c4d31be2924a33d611e5bf1b4197992` |
| `xboard-node-linux-arm64` | `803cc7886843d60efb48dbc3ecaec7b27aa2bb63dde90b49ca0fa4e2ee1101a6` |
| `xbctl-linux-amd64` | `6f11c35e2bc4141c512640f3eed24f12999fe4a962c686d52eedaa132f675190` |
| `xbctl-linux-arm64` | `c6d00ae4f429718b08656829b34b1e3f001c9d6da51b2e57cd54b29a8735ffee` |
| `install.sh` | `12ff414f6004a5a4b886055904c39cc75ee7c772cc3a6717546c4079824a7ef1` |
| `SHA256SUMS` | `dd4f56e44742445ff5a564d1170b5b3cf9df1dbe4dc62457752eae949b6fdeb9` |
| `xboard-node-linux-amd64.buildinfo.txt` | `3e04725b37960b68eb4a737b7545200cc712fc4f96e237dcab25bfa75dd26d05` |
| `xboard-node-linux-arm64.buildinfo.txt` | `eebc37582244cd595736fd7e1e62970635d92b0929644191d9e7540b2f409e71` |
| `xbctl-linux-amd64.buildinfo.txt` | `3191f6954cee9a529680efb6bafcdd4cc50f7c7105defe21dad08a76394dca68` |
| `xbctl-linux-arm64.buildinfo.txt` | `ddfaf1f40728080b68581bafb392df45e3c4c95b0e750e832a4bf6a8c838ca60` |

版本标签、完整提交标签与 `latest` 均指向上表 OCI index，已通过匿名读取确认；两个架构的 OCI revision 与 version 一致。

| 镜像平台 | 平台 manifest |
| --- | --- |
| `linux/amd64` | `sha256:1e363a6a2e0d6e83eb827bf2dd076625acc50be7669437c9a8c3541c902e2ad2` |
| `linux/arm64` | `sha256:22168dbb80120bb5919c23399624e027ff91bcdf071eca71c77bdeb72014ff2a` |

安装器测试使用隔离目录和模拟服务；本次未进行生产迁移、Linux 实机服务与系统重启挂载验收或 arm64 实际转发测试。
回退至 `v1.13-yz.22` 前须使用新版安装器将自定义目录迁回默认目录，并保证默认分区具备所需空间。
发布结果通过单独的文档提交补充，已发布 Tag 与产物来源保持固定。

## 历史发布验证：v1.13-yz.22（2026-09-08）

Node 的 [正式发布 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34172378951) 从 `2aa021b65481a14b1d34ff9f594939387c5f0f05` 执行
Linux `make test`，主模块和六组兼容模块共 661 项测试及子测试通过，无失败、无跳过、无数据竞争报告。
HY2 ECH 测试及子测试为 21 项，包含正常握手、错误公钥拒绝和八组中转组合；外部 Mihomo 客户端的八组联测在 Windows 本地完成。

两个架构的安装包与镜像构建、来源检查和镜像版本运行均通过。10 个 Release 附件已下载核对
GitHub 附件摘要、SHA256SUMS 和实际模块信息，四个二进制均为 Go 1.26.4、对应 Linux 架构、
`CGO_ENABLED=0`、上述 `yz.22` 来源和 `vcs.modified=false`，运行版本为 `v1.13-yz.22`。
两个 Node 程序实际使用上表固定内核与兼容模块；xbctl 不链接内核。

| 正式产物 | SHA256 |
| --- | --- |
| `xboard-node-linux-amd64` | `172eb498e07d421021f9fdc026a4556ff46bb3f86e4722740703ecc53ff2f51a` |
| `xboard-node-linux-arm64` | `151a6da01a1b3faea98d9202a8a8787deccb938fbe3a63834bd8626044298f83` |
| `xbctl-linux-amd64` | `74e273bae6890f07f0ebff28bc812b3b1b708bbf8c0fd1e708b9f12868e95b81` |
| `xbctl-linux-arm64` | `dfabeced808e2dbd954849635235c06803f05b3ffa164ba754d2947f6ff82813` |
| `install.sh` | `19d5556a52da021209f10ad88d06d26e7050747df2ba00a778f08e66a1c2372a` |
| `SHA256SUMS` | `276e4870dea001170f6245317096000d9b278e0c57b7eee2634563b14bc51f39` |

该版发布时，版本标签、完整提交标签与 `latest` 指向 `sha256:8c831eca80ebc66680055e0f6f443a2c0e1830a28fc6bab638fc7a0487a54235`，两个架构的 OCI 来源和版本均一致，支持匿名拉取。
Linux amd64 runner 已执行实际回环转发；arm64 通过 QEMU 运行镜像版本检查，未进行 arm64 实际转发。
本次没有进行真实服务器测试或外部 DNS ECH 配置部署验证。

配套面板 [v1.12.0](https://github.com/P0me1oo/YZboard/releases/tag/v1.12.0) 已发布，面板测试为 60 项、813 个断言；
镜像固定来源、两个架构和 `latest` 已核对。先升级相关 Node，再更新面板和订阅。
回退到 Node `v1.13-yz.21` 或面板 `1.11.0` 前，应先关闭 HY2 入口的 ECH 并刷新订阅。
发布结果以单独文档提交补充，已发布 Tag 与产物来源保持不变。

## 历史发布验证：v1.13-yz.21（2026-09-08）

Node 的 [发布前 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34158600477) 与
[正式发布 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34159504349/attempts/2) 均从 `2f08f4134d352e127828e1e15aeaa4cfd479864c` 执行完整 `make test`，
各完成 637 项测试及子测试，无跳过、无竞争报告。两个架构的安装包与镜像构建、构建来源检查和镜像版本运行均通过。
正式 CI 第一次因回环临时端口被占用而失败；新 runner 使用同一源码、Tag 和全部检查重跑后通过，首次记录保留在验证文档中。

10 个 Release 附件已下载，逐个核对 `SHA256SUMS` 与 GitHub 附件摘要。四个二进制的实际构建信息与附件一致，
均为 Go 1.26.4、对应 Linux 架构、`CGO_ENABLED=0`、上述 `yz.21` 来源和 `vcs.modified=false`。
Node 二进制实际使用上表两个远程内核及随源码固定的 AnyTLS、SS2022 兼容模块；xbctl 不链接内核。

| 正式产物 | SHA256 |
| --- | --- |
| `xboard-node-linux-amd64` | `5ef02f9b680c847758cf6c820f1780f089013d704602b1ee198733ee8f5d6db0` |
| `xboard-node-linux-arm64` | `2b2d604a509446ac17d6cdd58c27807c864cdcf0e19b976d0e4dd602b4cb960d` |
| `xbctl-linux-amd64` | `acc594ec027646aef34d70437572cacf2e8f86935630c5199a918cac3e50daf9` |
| `xbctl-linux-arm64` | `21a141e023c071b689295ddd3d39082eee658f61004b6cd591053a03af14032e` |
| `install.sh` | `19d5556a52da021209f10ad88d06d26e7050747df2ba00a778f08e66a1c2372a` |

完整附件校验清单见 [SHA256SUMS](https://github.com/P0me1oo/YZboard-Node/releases/download/v1.13-yz.21/SHA256SUMS)。
该版发布时，Node 三个镜像标签均解析到 `sha256:500bd8ac445a38ae76550bc2d66c7fd9700515255ab92e9276020bc6136984a0`；面板的不可变标签、`1.11.0` 与 `latest` 也已核对一致，
面板来源构建见 [run 34161072639](https://github.com/P0me1oo/YZboard/actions/runs/34161072639)。两仓库的两个 Linux 架构及 OCI 来源、版本均已逐项核对。

Xray `v26.7.11-yz.6` 的 [三平台测试](https://github.com/P0me1oo/YZ-Xray-core/actions/runs/34158811734)、
[多平台构建](https://github.com/P0me1oo/YZ-Xray-core/actions/runs/34158811725) 和
[Windows 7 打包](https://github.com/P0me1oo/YZ-Xray-core/actions/runs/34158811778) 均通过。
核心依赖以源码 Tag 固定并内嵌在 Node 安装包、镜像中；本轮未另行创建独立核心二进制 Release。

发布后的补充记录使用单独的文档提交，已发布 Tag 与产物来源保持不变。生产服务器的安装版本由用户执行更新后改变。

## `yz.21` sing-box 中转与并发修复

本版配套面板为 `1.11.0`。sing-box 支持
VLESS/HY2 入口和 Shadowsocks/VLESS 落地，可与 Xray 混用。
2026-09-08 固定 Xray `v26.7.11-yz.6` 和 sing-box `v1.14.0-yz.2`，更新 `go.mod`、`go.sum` 和构建标识。
用户身份按「用户 × 线路」展开，以原生 `auth_user` 规则选路，再映射回真实用户进行限速、设备限制和计费。

认证、用户映射和路由更新按过渡规则协调；删除或轮换用户后，旧 HY2 会话的新请求不能退回默认出站。
未知线路不通过认证。用户和线路计数在内核重建、停止恢复时继续累计，落地不加载面板用户。
sing-box 的线路总量按实际出站上的用户有效载荷计算，Xray 保持原有内部出站口径。

任一端使用 sing-box 时，VLESS 内部链路支持 RAW/TCP、WebSocket、gRPC、HTTPUpgrade，
不支持 VLESS Encryption、TCP 头部伪装及无效 Vision 组合。使用步骤见 [中转说明](docs-relay.md)，
本轮运行、两机测试、性能测量和构建记录见 [sing-box 中转验证](docs/singbox-relay-validation.md)。

Xray `yz.6` 保留 VLESS 首批缓冲上传计数修复，并同步 UDP 缓存及 HY2 会话的关闭状态。sing-box `yz.2` 同步 gRPC 初始化与关闭，修复 SS2022 多用户兼容副本的关闭逻辑；原 SS2022 模块的同一修复随 Node 源码固定。用户套餐和用户-线路明细继续使用原有计数路径。

原三类修复在 Xray `yz.5` 阶段分别由新增用例复现，修复后四个相关包各连续 10 轮 `-race` 通过，共 180 项测试及子测试执行。该阶段 Windows/amd64 的 Node 完整普通测试通过：17 个有测试的包、609 项测试及子测试，无失败或测试跳过；面板 57 项测试、549 个断言通过。

Linux/amd64 完整 sing-box 包并发检测耗时 126.042 秒，142 项测试及子测试全部通过，无跳过、无竞争报告；此前失败的混合内核与 gRPC 分支全部保留。YT-HK、DGN-HK 使用修复后依赖完成 60 次转发及生命周期请求，覆盖 TCP/UDP、用户增删、重复同步、重载和停止恢复。原 Xray `yz.4` 下的失败结果保留在验证文档的历史部分。

上述为发布前工作区的本地及双机验证。正式安装包和镜像已从上表固定 Node 提交构建、发布并核验；结果见本版发布验证。升级时先更新相关 Node，再更新面板并启用新拓扑；上一正式版本用于回滚。

发布前完整 Node 并发检测 [run 34155848942](https://github.com/P0me1oo/YZboard-Node/actions/runs/34155848942) 曾在 HY2 会话关闭处发现另一类竞争，该次未进入构建和发布。补充修复固定为 Xray `yz.6`，5 项会话回归连续 10 轮 Linux 并发检测共 50 次通过，无竞争报告；新依赖随后通过了上述完整 Node 发布验收。

## `yz.20` HY2 前置入口基线（并入 yz.21 发布）

本次修改起点为 Node `94e2a76e42c1f059126b588b2d02f49e54fd8246`，配套面板起点为
`eff2fa22531f2e15168d3e7e96d8ab45639b1969`。源码目标为 Node `v1.13-yz.20` 与面板 `1.10.0`，
该轮没有单独创建 `yz.20` Tag、Release 或镜像，相关功能最终随上文 `yz.21` 一同发布。

HY2 前置入口复用 YZ-Xray-core `601226e180d3684a5eabb8bc901c99f499398db1` 的认证 UUID 路由能力，
入口和落地均使用 Xray，内部协议仍为 Shadowsocks/VLESS。该轮固定依赖未变，联调发现 VLESS 出站上传漏计；后续修复与依赖接入见上文 `yz.21` 记录。
同时修正用户热更新成功后未更新配置指纹的问题，避免随后相同配置同步误触发重建、中断 HY2 会话。

`relay` 配置和三类流量报告的结构不变。应先升级 Node，再启用面板中的 HY2 前置入口。
使用方式、证书和混淆要求见 [中转说明](docs-relay.md)。

### 本地验证状态（2026-09-07，Xray yz.3 历史结果）

当时固定核心下，`TestHysteria2RelayRuntime` 的实际 TCP/UDP 路由、Salamander、用户变更、重载、恢复及用户流量断言通过，
但最终 VLESS 落地出站上传计数为零，运行测试因此失败。
根因是 Xray `BufferToBytesWriter` 的普通字节写入绕过计数器，导致 VLESS 首批缓冲写入漏计；用户套餐和用户-落地明细的计数路径不受此问题影响。

用本地临时覆盖补上字节写入计数后，Node 完整 Go 测试及核心 `common/buf` 测试通过。
独立的核心回归用例还覆盖缓冲刷新、部分写入及失败时的实际字节计数，确认多缓冲区写入不会重复累计。
临时覆盖未修改核心仓库和正式依赖，不能作为正式发布验收；需在修复纳入、固定到远程不可变提交后重新验证。

安装器服务文件测试和 AnyTLS 兼容模块测试通过。Windows 环境下 `go test -race` 因未启用 CGO 无法执行；完整 race 检查仍需具备 C 编译器的环境。

使用正式 `go.mod`、关闭临时工作区及覆盖后，`xboard-node` 和 `xbctl` 的 `linux/amd64`、`linux/arm64` 交叉编译通过。
产物已核对目标架构、`CGO_ENABLED=0`、Xray/sing-box 实际 replacement 和 VCS 信息：
`vcs.revision=94e2a76e42c1f059126b588b2d02f49e54fd8246`、`vcs.modified=true`。
这些产物来自未提交工作区，仅用于编译验证，包含的 Xray 仍是上述未修复统计问题的固定依赖；未执行 Linux 运行验收，也未作为 Release 发布。

## `yz.19` 正式发布（2026-09-07）

发布提交为 `d22037477a7e97825990eb35e41d12926c117680`。[发布前 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34066413890) 与 [正式发布 CI](https://github.com/P0me1oo/YZboard-Node/actions/runs/34066869570) 均通过，两个架构的镜像版本命令与来源提交一致；arm64 镜像运行检查使用 QEMU。

[GitHub Release](https://github.com/P0me1oo/YZboard-Node/releases/tag/v1.13-yz.19) 包含 10 个附件。安装包的 Go 1.26.4、Linux 架构、`CGO_ENABLED=0`、五个 Node 功能标签、实际模块和 `vcs.modified=false` 已核对；发布附件摘要与 SHA256SUMS 一致。完整构建信息和校验值以 Release 附件为准。

| 安装产物 | SHA256 |
| --- | --- |
| `xboard-node-linux-amd64` | `4b6334e15854da2b9ddbc5557a52bc43bc12e986b56c6a3d50516dcb760dd078` |
| `xboard-node-linux-arm64` | `f755ee4c76dd30fd57da40a0f3753373e4eef609d682387ab7327fb64c2f06f7` |
| `xbctl-linux-amd64` | `b3a4e0805ffbb6edd4262b576129083d39971a3707fc4c911839c797e71db1b6` |
| `xbctl-linux-arm64` | `9ab77eff9cc7f6c2bfb9139c07599d9211038a35a3d85aeed392722f3609193c` |
| `install.sh` | `19d5556a52da021209f10ad88d06d26e7050747df2ba00a778f08e66a1c2372a` |

固定镜像引用为 `ghcr.io/p0me1oo/yzboard-node@sha256:8b65c52c0c0f59a24c56ab48ced7a1dda9a07c6948edc3f454b41c140d999818`。`v1.13-yz.19` 与 `latest` 均指向该 index；amd64 manifest 为 `sha256:826ac2d52b00bef1510080bb79f9b76dc12bd8844ad3856f38cf3a5fa5c0cb54`，arm64 manifest 为 `sha256:d93cee9e308cfa77c448031f992ade9e45042647b0edc313ee6041dffc09f064`。两份镜像配置中的 OCI revision 和 version 均与本次发布一致。

上一正式 Node 版本为 `v1.13-yz.16`。本次未执行生产服务器升级；升级时同步服务停止等待时间为 150 秒，具体要求见下文。

## `yz.19` 失败状态修复（2026-09-07）

配置、协议、端口、出站或用户应用失败时，Node 直接记录包含操作、内核和底层原因的错误，停止当前内核并将节点健康状态标记为失败。面板最新的失败配置和用户快照会保留为待修正状态；相同失败快照不会被定时采样、REST 或 WebSocket 反复启动，只有配置或用户实际变化后才允许重新尝试。首次启动失败的进程继续保持控制通道和健康端点，等待修正后的面板配置。

本次只修改 YZboard-Node，未修改 YZboard 或 YZ-Xray-core。详细行为和测试命令见 [Node 修复验证](docs/node-reliability-validation.md)。

配置校验在节点服务内统一执行，REST、WebSocket 和首次同步均保留无效快照并停止对应内核；用户增删不能绕过配置或证书错误。删除问题用户会尝试启动剩余用户，单个节点或实例初始化失败不会取消同一进程的其他节点。整体健康端点返回 503 表示存在失败项，其他节点仍可继续转发。

首次发布前 CI 在 AnyTLS 用户删除测试中捕获上游 `dieErr`、`dieHook` 数据竞争，因此未发布该构建。Node 内增加固定上游源码的最小兼容补丁，保留完整生命周期测试，并单独执行依赖包的并发测试。两个主内核的固定版本未变；AnyTLS 本地 replacement 的身份由 Node 提交及原始文件校验清单共同记录。

`yz.19` 最终开发验证已完成：Windows amd64 通过 18 个包、586 项测试及子测试；YT-HK Linux amd64 `-race` 通过 5 个包、331 项测试及子测试，失败、跳过和数据竞争均为 0。AnyTLS 底层关闭回归重复 50 轮、真实用户生命周期重复 20 轮全部通过。12 个实际进程场景通过，包括两种多节点模式下的端口冲突、无效出站与初始 HTTP 失败隔离，以及等待 18 秒的退出报告和失败重试。Node、xbctl 双架构构建和 amd64 运行时版本检查通过；arm64 未进行实机运行。验收包为 `runtime-validation.tar.xz`，大小 130250888 字节，SHA256 `aa3f59474867e7c727beb793af1186044b44ab97dee2298da40f49bcbd67f424`。原有 7 个监听未变化，临时目录、测试进程和上传包已清理，Netcatty 会话已关闭。

进程退出等待两分钟，安装器的 systemd/OpenRC 模板等待 150 秒。已有部署通过 xbctl 单独替换二进制时还需同步服务停止等待设置；Docker/Compose 也应设为 150 秒。发布 CI 核对完整来源提交、干净源码标识与双架构元数据，Docker 版本检查通过后才更新正式标签。

## `yz.18` 可靠性修复（2026-09-06）

该轮只修改 Node，沿用当时固定的 sing-box、Xray 依赖和既有面板接口。修复范围包括内核监听退役、出站应用与失败恢复、空用户同步、REST 用户重试、跨实例流量累计和退出上报。详细不变量、执行命令和验证状态见 [修复验证](docs/node-reliability-validation.md)。

`yz.18` 开发构建来自当时未提交的修复，保留实际的 `vcs.modified=true` 标识。该轮正式发布前需要提交、固定 Tag、重新构建并更新记录；下文 `yz.17` 的历史校验值不能用于 `yz.18` 修复产物。

Windows amd64 全量测试通过：17 个包、555 项测试及子测试；`go vet` 与安装器脚本检查通过。YT-HK 上实际执行四个 Linux amd64 `-race` 测试包，共 301 项测试及子测试，全部通过、无跳过、无数据竞争。Node、xbctl 双架构构建和 amd64 运行时版本检查通过；arm64 尚未进行实机运行。测试产物和结果按 [修复验证](docs/node-reliability-validation.md) 归档，本次远程测试文件已清理。

验证归档为 `yznode-v1.13-yz.18-test-linux-89c2753.tar.gz`，大小为 206497020 字节，SHA256 为 `7ced3892a85b142ff873efea731149123f3c61afb2287f0794b1c69d06a719a3`。归档包含八个二进制及其校验值、源码清单、构建元数据和本次 Linux 实测结果；逐文件校验值以包内 `SHA256SUMS` 为准。

## `yz.17` 固定依赖验证（2026-09-05）

远程 Tag 指向上表中的完整兼容提交。下载的 Go 模块中，1187 份源码、模块文件及第三方来源文件与该提交的原始 Git 内容逐字节一致；657 项模块版本与隔离实测使用的依赖列表一致。`go mod verify` 通过，Xray replacement 保持原有固定提交。

使用正式 `go.mod` 在 Windows amd64 执行 `go test -mod=readonly -count=1 -tags 'with_quic with_utls with_wireguard with_acme with_clash_api' ./...`，全部 17 个测试包通过，共 522 项测试及子测试，没有失败或跳过。本轮为普通测试；相同源码和依赖版本的 Linux race 结果见下文。

以下产物从 `ada7bb60b18bf14b80e171030b82bc0f3412beb6` 的干净源码构建，版本为 `v1.13-yz.17`，构建时间为 `2026-09-05T14:14:13Z`，工具链为 `Go 1.26.4`，`CGO_ENABLED=0`。`go version -m` 已确认两个 Linux 目标架构、远程固定的 sing-box 与 Xray 模块，以及一致的源码提交和 `vcs.modified=false`。完整构建参数和校验值由产物附带的 `build-metadata.json` 与 `SHA256SUMS` 保存。

| 固定依赖构建产物 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `9e71a840ab5716eb005c7ad4d8ff7fbb8f5c42a335dd709cb32e6f618d656ddf` |
| `xboard-node-linux-arm64` | `0f7884d02c2902a7df1198da3ffc8882af444b62e212f83a41ac5fe985a011dc` |
| `xbctl-linux-amd64` | `c7ba1724e0852168bb0795d09fe7944d6bc6c9daa4b349dddaba589040d961cb` |
| `xbctl-linux-arm64` | `5b0086dde3af4a69f960e77962d1af7a8f40040921e9177be4888b573fb13bba` |
| `install.sh` | `8e7c5c21210020f283ebc793e7c6deb8b389648060dc689b88653293c6c6d8dc` |

## `yz.17` 开发验证（2026-09-05）

该轮结果对应 `v1.13-yz.17-test`。Node 使用升级分支的未提交改动及当时的本地兼容核心；这些开发结果不代表正式发布。测试方法和未覆盖的场景见 [sing-box 升级验证](docs/singbox-v1.14-validation.md)。

| 检查 | 结果 |
| --- | --- |
| 核心普通测试 | `./route ./route/rule` 通过；包含规则集事务、并发匹配、初始网络通知和连接转交 |
| Linux amd64 race | Node 全部 17 个测试包及核心 `route` 包通过；未跳过测试，数据竞争报告为 0 |
| 协议与用户生命周期 | 13 个 TCP 场景、10 个 UDP 场景通过；覆盖重复增删、已有连接、新流、重载及恢复 |
| 空用户重启 | SOCKS、HTTP、普通 Shadowsocks、SS2022 AES-128 均拒绝未授权连接，重新添加用户后恢复 |
| Mieru 监听生命周期 | TCP/UDP 停止后重启通过，端口被占用时明确返回启动错误 |
| 安装器检查 | 服务管理器测试、Bash 语法和 Python 语法检查通过 |
| YT-HK 隔离安装 | 使用最终 amd64 产物完成安装、重复安装、模拟面板用户同步、路由回滚及恢复、流量与状态上报、systemd 重启 |
| 原服务与清理 | 原服务 PID 和程序校验值未变化；一次性实例、凭据、上传程序和测试日志均已清理，测试 SSH 会话已关闭 |
| 目标架构 | `linux/amd64`、`linux/arm64` 的 Node 和 xbctl 构建通过；arm64 仅完成构建与元数据检查 |

构建时间为 `2026-09-05T13:13:22Z`，工具链为 `Go 1.26.4`，可安装产物使用 `CGO_ENABLED=0`。`go version -m` 已确认两个目标架构、sing-box `v1.14.0` 的本地 replacement、固定的 YZ-Xray-core replacement，以及 Node 的 `vcs.revision=7802e87136e62ebfc79048207b39323556c7cabc`、`vcs.modified=true`。这些是开发构建的实际标识；正式依赖固定后必须重新提交并构建发布产物。

| 开发产物 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `8734c3e69d773ad8167545a5566d1eb9126fe7bb93b0a3cf142c17f1a44e9ae6` |
| `xboard-node-linux-arm64` | `191840244cbb1d4509e9ae5e12642349e029e3f7957f45716fa8974fb3424242` |
| `xbctl-linux-amd64` | `a46b5e529b319be5b85a92c78b77a8bb078dadb57574d0799b48b78a1e183272` |
| `xbctl-linux-arm64` | `b8442e4a1d267c381353718e3049a761289cadd1300a94e6b10b74b8cf9bba3f` |

真实安装使用的开发包 SHA-256 为 `369862973dcc38a9551fc8d04f161bc4084a93ea0da76d2171f94d6df0fbf245`；包含全部 18 个测试二进制的 race 包 SHA-256 为 `eedf0cda1bf48f5b8b2c91985f0482c1f06322e79ab5875e024465bea4fd3ca0`。上传后已在服务器重新校验。

上述校验值对应使用本地 replacement 的开发产物。使用远程固定依赖重新构建时，应以该次产物附带的 `build-metadata.json` 和 `SHA256SUMS` 为准，不沿用开发产物的校验值。

## 兼容约束

- Xray 的 Hysteria2 用户转换使用 v26.7.11 的 `hysteria/account.MemoryAccount{Auth: ...}`，同时保留 `MemoryUser.Email` 的 `user@<id>` 映射。
- Xray fork 提供的 Dispatcher、用户级限速、统计计数器和在线 IP/连接状态能力继续由 Node 使用。
- Node 的流量方向保持 `[upload, download]`，由内核累计计数器交给 tracker 计算增量，再由面板客户端上报。
- 中转入口的 `relay_user_traffic` 形状为 `user_id => logical_node_id => [upload, download]`，只用于用户-落地归属分析，不参与套餐扣除；`relay_traffic` 继续负责落地节点总量。
- 每次刷出的报告批次带有进程启动标识和递增序号组成的 `report_id`；HTTP 失败时保留完整批次并复用 ID，避免面板重复累计。
- Xray REALITY 入站的 `realitySettings.minClientVer` 由 Node 显式写入，默认 `0.0.0`，可通过 `kernel.reality_min_client_ver` 覆盖。缺省该字段时 v26.7.11 会使用内置下限 `26.3.27`，低于该版本的客户端握手会被拒绝。
- v26.7.11 已移除未加密 Shadowsocks。历史配置中的 `none`/`plain` 会显式返回错误，不会静默转换成其他加密算法。
- `go.mod` 的 Xray `require` 版本只用于保持模块路径兼容；实际代码由 `replace` 固定到上表中的 fork pseudo-version。提交前应使用 `go list -m -json github.com/xtls/xray-core` 复核替换路径和版本。
- Xray 中转通过携带线路编号的认证身份和 `vlessRoute` 规则选路；sing-box 中转按用户与线路生成认证身份，并使用原生 `auth_user` 规则。Node `yz.21` 起入口与落地可混用两种内核，内部传输按两端共同能力校验。
- 面板 `relay` 段与 `relay_traffic` 上报字段属于 YZboard `1.1.0` 起的接口；旧面板不下发该字段时 Node 行为不变。
- 安装器从 `yz.6` 起默认写入 `kernel.type: xray`；`yz.15` 起代码层缺省也按 Xray 处理空值。机器模式下节点的面板 `kernel_type` 优先于机器级默认值；独立实例仍可显式执行 `xbctl config kernel <xray|singbox>` 切换。
- xray 可承载的入站协议为 vmess、vless、trojan、shadowsocks、hysteria；tuic、naive、anytls、mieru、socks、http 只能由 sing-box 承载。安装器和 `xbctl config kernel` 都会在未显式确认时拒绝把这些节点切到 xray。
- 自定义出站从 `yz.7` 起接受 `direct`/`freedom` 与 `block`/`blackhole`，由 Node 翻译成目标内核的原生名；`settings.send_through` 在 xray 下提升为 outbound 级的 `sendThrough`。`settings` 内其余字段原样透传，需按目标内核的字段名填写，跨内核切换时要同步调整。
- 从 `yz.8` 起，同一用户 ID 的 UUID 变化会被视为凭据替换，Xray `UserManager` 必须先删除旧凭据再添加新凭据；任一步失败都不得推进 Node 内部用户状态，并由 Service 尝试使用完整用户集重建内核。
- 从 `yz.9` 起，Xray 的 Shadowsocks 2022 动态用户密钥按面板约定从 UUID 前 16 或 32 字节生成标准 Base64；静态启动配置和运行时增删用户必须得到同一密钥。
- 从 `yz.10` 起，中转 child/landing 同时接受 Shadowsocks 和 VLESS。VLESS 的入口客户端参数放在 `relay.children[].vless`，落地内部身份放在 `relay.vless`；服务端顶层继续承载 `decryption`、Reality 私钥和证书配置。
- 两端均为 Xray 时，VLESS relay 支持 RAW/TCP、WS、gRPC、XHTTP、HTTPUpgrade、mKCP、Hysteria；Reality 只允许 RAW/TCP、gRPC、XHTTP，Hysteria 必须使用 TLS，H2/HTTP 和 mKCP header/seed 会在启动前拒绝。任一端使用 sing-box 时，内部传输限于 RAW/TCP、WS、gRPC、HTTPUpgrade，并按传输校验安全组合。
- `yz.10` 当时沿用已固定的 YZ-Xray-core pseudo-version，本项协议扩展未新增核心补丁。入口和落地 JSON 由该核心自带解析器覆盖验证。
- `yz.11` 的安装器自动识别正在运行的 systemd 或 OpenRC。OpenRC 路径固定使用 `/etc/init.d/xboard-node`、`supervise-daemon` 和 `default` runlevel，日志写入 `/var/log/xboard-node.log`；凭据仍保存在权限为 `0600` 的 `/etc/xboard-node/credentials.env`，启动脚本只按 `KEY=VALUE` 解析，不执行其中内容。
- `yz.14` 的 SS2022 时间校准只在 Node 进程内提供可选时间函数，不修改系统时间。Xray 需要 `v26.7.11-yz.2` 的上下文时间服务补丁；sing-box 使用相同服务，避免每个实例重复查询 NTP。
- `yz.15` 的机器模式按节点创建独立内核服务；只有发现到 sing-box 节点时才创建 sing-box 服务。节点内核变化只重启目标节点，Xray-only 机器不会启动空的 sing-box。

## `yz.14` 时间校准兼容约束

- 普通 SS2022 入站、VLESS 前置中的 SS2022 出站和落地 SS2022 入站共享同一校准结果。VLESS 客户端入口本身不依赖该时间戳。
- 校准器默认并行查询三个 NTP 源并使用有效偏移中位数；查询失败不会猜测时间，最近成功结果超过三个查询周期后回退系统时间。
- `/healthz` 的时钟降级保持 HTTP 200；只有节点组件启动中或失败继续返回 HTTP 503。`xbctl doctor time` 的异常状态返回非零退出码。
- 当前 `go.mod` 已固定 YZ-Xray-core `v0.0.0-20260907151131-4c8f533bce32`，对应 fork `v26.7.11-yz.4` 和 commit `4c8f533bce3258e1c03469d5a6013152988aac04`。正式构建前仍需确认该核心提交可回滚，并不得改回本地路径 replace 或移动分支。

## `yz.13` 同步兼容约束

- WebSocket 仍用于即时推送，但 Node 在连接正常时至少每 5 分钟执行一次 REST ETag 对账；面板推送丢失不会再让配置或用户状态长期停留在旧版本。
- 一次 REST 对账只有在配置、用户和配置规范化全部成功后才提交 ETag。内核应用失败时 Node 保留失败快照和失败状态，不会用旧配置继续运行；相同快照不自动重试，面板下发新配置或新用户状态后才重新应用。
- Node 的 `alive` 和 `online` 都是权威全量快照。空对象表示没有在线设备或用户；YZboard `1.7.0` 会据此清理旧缓存并把在线人数写为 0。
- 设备快照同时通过周期 HTTP 报告和 WebSocket 上报，两条路径读取同一份不可变快照，不再互相消耗。sing-box 的跨节点设备状态按 2 分钟判断过期。
- 流量报告继续复用 `report_id`。YZboard `1.7.0` 会先持久化报告并在单个数据库事务中结算；升级面板时必须执行新增迁移，否则 Node 会持续保留并重试未被接受的批次。

## 构建与版本检查

发布构建示例：

```bash
VERSION=v1.13-yz.11 make build-linux
```

两个二进制的 `-v`/`version` 输出都包含：

- Node 自身版本、构建时间和提交短 SHA；
- Xray 上游 Tag/commit、YZ fork 版本/commit，以及实际模块替换版本；
- sing-box 请求版本和实际 replacement 版本。

`v1.13-yz.15` Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `9f10f11ed8d449b63893cdd7cdb150c7d3fa37239a12968b5e6f71c1c7d7e41d` |
| `xboard-node-linux-arm64` | `f1719755cab857bbbb4961adb1c17e53e76bc6cd428b2e029898be8a209d273c` |
| `xbctl-linux-amd64` | `e10813146d9a643928d039ce2bff222e521cb5b5b0d8205d1684584da2e9aae9` |
| `xbctl-linux-arm64` | `df8b5b69bf58b05acb80a61df40f97f437eae48d25d21982e9bef90a2e4a0531` |
| `install.sh` | `9b685f508ad44ca179914175595fd3bd1c32f1c40ba617177e7807e41317e7ba` |
| `SHA256SUMS` | `838546fd99216921fdbdabdc8bbb1dfba96d5b603bd0c268eb04ba136b3cc61d` |

`v1.13-yz.11` Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `a6228fdd6e41f3753934635165a221405ad841cfabf1c3d6558f120df131b92b` |
| `xboard-node-linux-arm64` | `4874ba28d26cf5f12a0c18cbbab02f440b32218ff173c5a0ec8696fa4bb7e6bf` |
| `xbctl-linux-amd64` | `a1aa15df6f2f23692227d09e2b2bd17665feea0147f7f6157a83477422bb5fb0` |
| `xbctl-linux-arm64` | `cb506202d724a55929e7b9ecbbf31e0ad29e008649c0850d158bb08823e1de08` |
| `install.sh` | `9b685f508ad44ca179914175595fd3bd1c32f1c40ba617177e7807e41317e7ba` |
| `SHA256SUMS` | `9a657fd90efb1d0ab4122d1562902f2aa0a99e57138d86c25630d35823b38170` |

`v1.13-yz.10` Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `ef103c4de2ec4d5e50785491897ccbf0b6c77be5b85c9011f8703aa2d9df333d` |
| `xboard-node-linux-arm64` | `7c0bb626d775eac127ca5e0fce8a7d7381417df61af6fb0471cc2b60a1f54a36` |
| `xbctl-linux-amd64` | `368ce32546c3e4cd431bf788744cb1ebbf997f57f4123e63671aaf3c5a51a14d` |
| `xbctl-linux-arm64` | `cdcbc9a3c811592c546c2761c07bff0e600d0304aec4829c296fdb2858b3a54f` |
| `install.sh` | `d9e6df2cf7b1cd0441c1d2a74d55a2149ed2f25a18120c530fbb650f89bab431` |
| `SHA256SUMS` | `e3c87d67623b787f6f08ff0372d6aa1201cab3954ee60c1cd1dfee2b20c24bdc` |

`v1.13-yz.9` Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `1f2d6c170aed2479ac365089bc185a1d6baa7714a053f701cbb074e578b14340` |
| `xboard-node-linux-arm64` | `95d0b2ce6810ba326ad1e1b7860a8e9a479039431eee84d29b033e2e91501d01` |
| `xbctl-linux-amd64` | `b6f10695cf20c1db407025233853d41da692c3c896c407aac723a11517dad9d4` |
| `xbctl-linux-arm64` | `47fb158e462c5289bdd02f49ac01248f3bea45c30cca02acf1497c1587ac121f` |
| `install.sh` | `d9e6df2cf7b1cd0441c1d2a74d55a2149ed2f25a18120c530fbb650f89bab431` |
| `SHA256SUMS` | `ce25e451979d2275ed9a9ccc10e15613f6b380afbf8674179dcbd8a7552bc770` |

`v1.13-yz.8` Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `9fef57ea43c0fefc9df516863d6753d7435a4f28a33dc3e9eec0d6c5d5d091f0` |
| `xboard-node-linux-arm64` | `65edb812c6893ca3953927f94635c0d865b57298a9f0405ed93563b26d94eed8` |
| `xbctl-linux-amd64` | `a38964e43a5a6ad76d160f6de955fc9d641e3fef48821c92fa0f53decbe5f705` |
| `xbctl-linux-arm64` | `7986dc8386bb82b49b359afbc5d6a99cf8b5631d6eda9a8531e9f757e16470f0` |
| `install.sh` | `d9e6df2cf7b1cd0441c1d2a74d55a2149ed2f25a18120c530fbb650f89bab431` |
| `SHA256SUMS` | `cd57fa28b929b5512f12cfba35e4eae01348c604ca170d13fd3c4deacddf0194` |

`v1.13-yz.7` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `df82755f05292e989a47fa6b7047586f2ae96c00dec8275c13b45e404f3a1a63` |
| `xboard-node-linux-arm64` | `b40510fe856c6c998ccf0a904e59cbda5093550e21c7874c9d324eed80662822` |
| `xbctl-linux-amd64` | `b127af9b59ed2ae5ee6401398158eb0d930f71f9642066dd18fa8eaa8eb05392` |
| `xbctl-linux-arm64` | `b9509d4be3e84d700f17416c13ca23a33c0d0aaa443481673d96abf07bc0d911` |
| `install.sh` | `d9e6df2cf7b1cd0441c1d2a74d55a2149ed2f25a18120c530fbb650f89bab431` |
| `SHA256SUMS` | `cabf9ed0b3af7bd6e5a12f3bcaec67d493dd63329942c812ff302995ed144c23` |

`v1.13-yz.6` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `97c1603121ed6564b45432098eb2d3470be4f330e236b377aa81f039e6e1aae0` |
| `xboard-node-linux-arm64` | `021c0eb0e1ce4fc2b39be18cb397c35c288bf0657097aefe1bc87c28a4efb84d` |
| `xbctl-linux-amd64` | `18bb034e8c880c3aacc5b214ba5e055b45953c7d073c5e87778b7ee88e0a48d6` |
| `xbctl-linux-arm64` | `d4f5a6771a039e5be02174c21addf936bb2a76c00c8ea24636a42d09e684c3a7` |
| `install.sh` | `d9e6df2cf7b1cd0441c1d2a74d55a2149ed2f25a18120c530fbb650f89bab431` |
| `SHA256SUMS` | `c4955fb132756ef9309dc8ba6fd10b3563b35a5255f479d624272eb302d5ce33` |

`v1.13-yz.5` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `336c1efae66987d32be24c59033abc45f1a0e444679abdcf2948c17ea819495f` |
| `xboard-node-linux-arm64` | `d68001dae1eefbdbc00a99e435debf3316570753a334873b81fe8918b157a766` |
| `xbctl-linux-amd64` | `202eadca74a18995189f9c33e51feddeede921ba985c9eecdafb252591e8ebaa` |
| `xbctl-linux-arm64` | `b05e4e90e9a46dfcbcf4f8386b85e4ba9354e9928bdcc92d6b427330890bbe2e` |
| `install.sh` | `32b0317588421622f4ea24d97ab8a5b813a1c767c0c0e43d9e20fb5f8f977f8e` |
| `SHA256SUMS` | `cab369760d4d299b6a5570fbfb5361c941af40e0b95ad45b58e45b2aa4c81bb2` |

`v1.13-yz.4` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `ba23e86f7e7e331d6d5e21d59c59b3eebd1e521ea82eff2832a5faf74c990a8a` |
| `xboard-node-linux-arm64` | `c2d4db57ae6171d58c7fa1b36f2af9458202333b73c6809a0d9d405735cea86d` |
| `xbctl-linux-amd64` | `5daac44d10a074ab3b12237dc37d2b2a9b5d86f578cfe317f171f86e583c639d` |
| `xbctl-linux-arm64` | `72b84b04961c7344aca16c549f61a8cfe652df44871e29a71fcabb71fec75243` |
| `install.sh` | `32b0317588421622f4ea24d97ab8a5b813a1c767c0c0e43d9e20fb5f8f977f8e` |
| `SHA256SUMS` | `a96778a437a3d20de673c84e63b6e4ad84df3ef610f8f6ed684a5eacd0c36eb0` |

`v1.13-yz.3` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `898bfa76a81bfb71f01a5964d8bef8a8032874507086ccbf00e60975a0a0715e` |
| `xboard-node-linux-arm64` | `ccc53f19466e2c9fcf8afeb8ebe3a2ffc70bff199d928243bc2b078df677fde4` |
| `xbctl-linux-amd64` | `e017b653baf8819ab9cdec416daa04c9a35e9ae03a35f36468c019ec524f02bf` |
| `xbctl-linux-arm64` | `c1b62e0846d49fe0e20527127f772aedb73213990e6352748a2ed53476b84eb5` |
| `install.sh` | `32b0317588421622f4ea24d97ab8a5b813a1c767c0c0e43d9e20fb5f8f977f8e` |
| `SHA256SUMS` | `e1082c8c53d4111709683217d187cb6186e04fc900cfa4da7fc972ecba4d33e1` |

`v1.13-yz.2` 历史 Release 资产校验值：

| 资产 | SHA-256 |
| --- | --- |
| `xboard-node-linux-amd64` | `26ceefd8d190abf46eae64c254fb7a8cda5737f46cabe2980b53c62812aed7ca` |
| `xboard-node-linux-arm64` | `9f4b9b5e5178f36c9708f35399e53857a69a1f2a5908d4184775cbd56a306c88` |
| `xbctl-linux-amd64` | `13b477631bae112134588a184422cb91345bda168fee97987c44a542ece2298f` |
| `xbctl-linux-arm64` | `e0c5eb94288a3d2c4d813fa1bc227d76000e20dae74aac6c6324c0b9ce44f19a` |

当前构建与发布检查沿用 [Makefile](Makefile) 和 [CI 工作流](.github/workflows/ci.yml)：

```bash
go list -m -json github.com/xtls/xray-core github.com/sagernet/sing-box
make test
# VERSION 使用本次已授权发布的正式 Tag；以下示例仅构建本地未发布源码。
make build VERSION=v2.30.0
make build-all VERSION=v2.30.0
```

节点主入口为 `./cmd/yz-agent`，历史管理兼容入口为 `./cmd/xbctl`。正式安装附件优先使用 `yz-agent-linux-<架构>`，安装器和升级器同时兼容 `agent`、`xboard-node` 和历史独立 `xbctl` 附件；附件、安装器和 `SHA256SUMS` 必须来自同一固定 Release，替换前核对程序实际版本与目标版本。回滚须传入明确历史 Tag。

工作流按固定 Tag 执行验证、双架构构建和 Release 附件上传，同一完整 SHA 的已成功检查可按工作流条件复用。镜像发布为独立操作：`workflow_dispatch` 的 `publish_docker` 默认为 `false`，只有单独获得镜像发布授权后才开启；提交、推送、Tag、Release 和服务器更新均不包含镜像发布授权。安装包发布完成以授权范围内附件可获取、来源与校验一致为准；只有另行发布镜像时才检查多架构 manifest。Xray fork 的回滚边界由 Node `go.mod` 的固定 pseudo-version 和对应 fork commit 确定。

## 后续上游同步

同步新的 Xray 预发布 Tag 时：

1. 先记录官方 Tag 和对应 commit，再合并到 YZ fork；
2. 解决冲突时保留 Hysteria2 用户识别、统计、Dispatcher 和限速补丁及其测试；
3. 产品继续使用独立的 `v主.次.修订` 正式版本，记录固定上游基线，不再新增 `-yz.N` 后缀；
4. 同步更新本文档、`go.mod/go.sum`、Node Release Tag、构建信息和变更说明。


## 2.33.0 本地运行管理功能（2026-11-07）

已实现配置应用优化、节点本机与核心出站检查、管理员只读对账、证书状态/续期、配置拓扑、套餐自动临时限速。配套面板 2.6.0、管理端 0.91.0、Agent 2.33.0；源码未提交、未发布、未部署，保留此前工作区改动。详细功能与检查范围见 ../YZboard/docs/node-operations.md。

- PHP SQLite 完整 1666 项无失败（10 项 MariaDB 专项跳过）；MariaDB 11.4.8 严格分组与独立 Redis 的 1666 项、32388 断言全部通过。最后的状态序号与用户显示补充验证两种数据库各 14 项、136 断言通过。
- 前端 151 项行为检查通过；新增操作 5 个浏览器场景在最终页面中全部通过，配套套餐权限组 2 项此前通过；源码、构建与资源检查通过。桌面和手机共用真实页面，临时预览仅替换接口数据。
- Agent 完整正式标签竞态回归 40 个测试包通过（sing-box 运行包约 660 秒），未报告数据竞争；环境条件测试不代表执行了生产防火墙/Mihomo外部专项。最后状态编号变化的 service 全包竞态及相关专项再次通过。两个核心与固定依赖保持原来源。
- Linux amd64、arm64 构建验证通过，属于当前未提交工作区验证产物，非已发布附件。临时文件位于 `/tmp/yz-operations-20261107-4v0nF4`。

没有安装系统软件、开放防火墙、提交、推送、发布或操作生产。预览仅监听源码服务器本机 `127.0.0.1:4187`，每次启动24小时后自动停止。

## 2.43.0 工作区：YZboard Next 中转

尚未发布。新增可选完整线路计费和内部 TLS 公有证书验证，核心依赖不变。模型、通信、计数器、双核心和服务的相关竞态测试通过。使用 OVH-CA 面板、Huawei-SG sing-box、MeowBox-US Xray、YT-HK 两种客户端完成 270 项中转与生命周期真机检查；面板工作区验收见 `YZboard-Next/docs/relay-acceptance.md`。本次仅运行独立临时实例，未更新原有节点服务。


## YZboard Next 协议补齐联调（2026-11-20）

Next 的 Naive 下发 `naive_username=uuid`，与连接跟踪使用的 UUID 身份一致，凭据轮换撤销旧身份；未发送该字段的旧面板保留数字用户名。Xray SOCKS 支持显式 TLS，通用 TLS 配置保留 ALPN。

本次协议联调的 HTTPUpgrade 首包修复位于相邻 YZ-sing-box 工作区。正式 go.mod 尚未切换，联调使用 Next 的 `tools/build-protocol-test-agent.sh` 创建临时模块文件显式替换核心，不修改正式依赖或已有模块缓存。实际结果与远端授权状态见 Next 的 `docs/protocol-expansion-acceptance.md`。

## Next 端口转发（2.45.0 本地开发）

新增机器级 Realm／nftables 转发接口和系统 TCP 拥塞算法只读上报，不修改代理核心依赖。Next 0.19.0 在 OVH-CA、Huawei-SG、YT-HK 测试环境验收，构建基于当前工作区且 `vcs.modified=true`，未正式发布。行为与条件见 [端口转发](docs/port-forwarding.md)。
