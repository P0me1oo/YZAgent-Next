# 自定义出站

面板通过 `custom_outbounds` 下发出站。`tag`、`protocol`、`proxy_tag` 等外层字段通用，`settings` 按目标内核填写原生参数（直连出站通用支持蛇形 `send_through` 源地址绑定）。

## 直连配置示例

### sing-box 直连源地址绑定

```json
{
  "custom_outbounds": [
    {
      "tag": "direct",
      "protocol": "direct",
      "settings": {
        "send_through": "192.0.2.10"
      }
    }
  ]
}
```

### Xray 直连源地址绑定

```json
{
  "custom_outbounds": [
    {
      "tag": "direct",
      "protocol": "freedom",
      "settings": {
        "domainStrategy": "ForceIPv4",
        "send_through": "192.0.2.10"
      }
    }
  ]
}
```

出站标签与内置 `direct`、`block` 同名时，面板配置优先；其他标签可由路由引用。

## 字段与协议

| 字段 | 要求 | 含义 |
| --- | --- | --- |
| `tag` | 必填 | 路由引用的出站标签 |
| `protocol` | 必填 | 出站协议 |
| `settings` | 按协议填写 | 直连与拦截可以省略，其余协议需要连接参数 |
| `proxy_tag` | 可选 | 引用另一个出站标签作为代理链（不再接受驼峰旧别名 `proxyTag`） |
| `settings.send_through` | 可选 | 单一出口源地址（仅支持蛇形 `send_through`，不再接受 `sendThrough`） |

支持的协议矩阵：

| 协议 | Xray | sing-box |
| --- | --- | --- |
| direct / freedom | 支持 | 支持 |
| block / blackhole | 支持 | 支持 |
| vmess / vless / trojan / shadowsocks | 支持 | 支持 |
| socks / http / wireguard | 支持 | 支持 |
| tuic / hysteria2 / anytls / naive / mieru | 不支持 | 支持 |

## 直连 `send_through` 行为与校验

- 在 Xray 中，`settings.send_through` 会自动提升为出站顶层的 `sendThrough`。
- 在 sing-box 中，`settings.send_through` 会按地址族生成 `inet4_bind_address` 或 `inet6_bind_address` 与对应的 `ipv4_only` / `ipv6_only`，并通过包装出站强制约束 TCP、UDP 及域名解析地址族与公网目标防护，防止回退到另一地址族的默认出口。
- 废弃的驼峰字段别名（`proxyTag`、`serverPort`、`sendThrough`、`privateKey`，以及非 Xray 内核下的 `domainStrategy`、`secretKey`）会直接拒绝并报错。

## sing-box 原生双栈绑定示例

```json
{
  "tag": "direct",
  "protocol": "direct",
  "settings": {
    "inet4_bind_address": "192.0.2.10",
    "inet6_bind_address": "2001:db8::10",
    "domain_strategy": "prefer_ipv6",
    "fallback_delay": "300ms"
  }
}
```
