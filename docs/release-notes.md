# YZAgent-Next v8.1.0

配套 YZboard Next v0.88.0。此版本包含 v7.2.0 之后的设备同步、节点协议和中转修复。

- 设备权限按账号同步。机器心跳合并核对节点的权限版本，漏收变更后会补查。离线设备许可不会超过面板确认的套餐到期时间。
- 普通节点支持双核心 VMess TCP Reality 和传统多用户 Shadowsocks AES-128-GCM、AES-256-GCM。Xray 支持 VMess 和 Trojan 的 XHTTP TLS，以及 mKCP 和 Hysteria 传输。sing-box 支持 V2Ray QUIC TLS。
- 修正 Hysteria 2 服务端带宽方向，服务端发送对应客户端下行，接收对应客户端上行。Xray 启用 Salamander 混淆时，密码至少需要 4 个 UTF-8 字节。
- 修复 Xray 前置读取 ECH 落地公开配置时的解码错误。TLS 中转使用面板为落地节点指定的指纹。

## 升级说明

从 v7.x 升级时，请在同一维护窗口同步更新面板与 Agent。已有 Hysteria 2 节点使用短于 4 字节的 Salamander 密码时，请更换密码或关闭混淆后刷新订阅。

安装包包含 Linux amd64 和 arm64 程序、安装脚本、SHA-256 校验清单和 Ed25519 签名。
