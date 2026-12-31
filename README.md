# YZAgent-Next

这里提供 Linux AMD64 和 ARM64 的[安装脚本和发行包](https://github.com/P0me1oo/YZAgent-Next-Releases/releases/latest)，配套 [YZboard Next](https://github.com/P0me1oo/YZboard-Next)。

## 安装

配套 [YZboard Next v0.1.0](https://github.com/P0me1oo/YZboard-Next/releases/tag/v0.1.0)。v0.0.4 及更早版本请保留原环境，使用独立空库全新安装面板并重新绑定节点。

- 安装和升级通过 SHA256SUMS 核对文件摘要，不再校验发行签名。

- 新增 Tsubasa 受管节点，支持名单热更新、链路检查和隧道流量计费。
- 支持分页同步名单、批量下载缺失块和独立撤权。采集流量失败时优先收紧准入。
- 上报四种内嵌核心的实际能力和运行状态，支持维护结果补交及 REALITY 握手目标限制。
- 在新面板的服务器列表中生成安装凭据，复制在线安装命令，在新节点上执行。

内嵌的 [YZ-tsubasa](https://github.com/P0me1oo/YZ-tsubasa) 适用 [PolyForm Noncommercial License 1.0.0](https://polyformproject.org/licenses/noncommercial/1.0.0/)，商业用途需另获授权。

Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
