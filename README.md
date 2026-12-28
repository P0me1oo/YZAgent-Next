# YZAgent-Next

这里提供 Linux AMD64 和 ARM64 的[安装脚本和签名发行包](https://github.com/P0me1oo/YZAgent-Next-Releases/releases/latest)，配套 [YZboard Next](https://github.com/P0me1oo/YZboard-Next)。

## 安装

在面板的服务器列表中打开管理绑定，生成安装凭据。复制在线安装命令，在目标服务器上执行，按提示输入凭据。已有 Agent 可选择追加绑定。

## 从 v0.0.1 升级

- 请配套使用 YZboard Next v0.0.2。升级前先结清待报流量并停止旧节点，再升级面板和 Agent。独立节点须先改为面板管理。
- 设备名额由心跳维持，配置按版本、重连和业务到期事件更新。减少重复写入，异常及恢复情况汇总到面板日志。
- 安装与升级改用新的公开下载仓库。v0.0.1 用户请下载下方脚本执行升级，保留现有配置及启动密钥。

```sh
curl -fL --proto '=https' --proto-redir '=https' https://github.com/P0me1oo/YZAgent-Next-Releases/releases/download/v0.0.2/install.sh -o install.sh &&
sudo bash install.sh upgrade --version v0.0.2
```
