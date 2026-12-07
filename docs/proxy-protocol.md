# 中转连接的真实来源 IP

节点通过顶层 `accept_proxy_protocol` 开关与 `trusted_proxy_ips` 可信前置 IP 名单控制 TCP PROXY v1/v2 协议头解析。

## 节点接收开关与可信来源要求

- 仅读取节点顶层 `accept_proxy_protocol` 布尔配置，不再从 `networkSettings.acceptProxyProtocol` 读取旧兼容开关；新建默认关闭。
- 开启 `accept_proxy_protocol` 时，必须同时配置非空合法的 `trusted_proxy_ips`（且下发有效访问策略版本），仅来自可信前置网段的连接才会信任 PROXY 协议头；未配置可信前置网段时拒绝开启并一律不信任外部代理头（本地调度入口 `BalancerReceiver` 仅信任本机回环）。
- 关闭 `accept_proxy_protocol` 时不解析任何来源的 PROXY 头。
- 配置变更通过实时同步触发实例重载，各节点相互隔离。

## 使用方式

以前置 Realm 转发为例，在 Realm 规则中仅开启发送 PROXY v2：

```json
{
  "accept_proxy": false,
  "send_proxy": true,
  "send_proxy_version": 2
}
```

在落地节点开启接收 PROXY 协议并将 Realm 出口 IP 加入可信前置 IP 名单。开启后解析出的真实客户端地址进入来源拦截、在线 IP、设备限制及访问记录；原生 HY2/QUIC 的 UDP 入口和 WireGuard 不适用此 TCP 接收能力。
