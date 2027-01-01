# YZAgent-Next

这里提供 Linux AMD64 和 ARM64 的[安装脚本和发行包](https://github.com/P0me1oo/YZAgent-Next-Releases/releases/latest)，配套 [YZboard Next](https://github.com/P0me1oo/YZboard-Next)。

## 安装

配套 [YZboard Next v0.1.1](https://github.com/P0me1oo/YZboard-Next/releases/tag/v0.1.1)。v0.0.4 及更早版本请保留原环境，使用独立空库全新安装面板并重新绑定节点。

- 本地显式中转入口按用户和探测身份的线路名单授权。缺省和空名单均无线路权限。升级前请为手工配置补齐获准线路，含入口直出。Rust 受管节点继续使用每条线路的独立身份。

- 防火墙归属记录只读写第 4 版。移除第 1 至 3 版读取、旧规则名称迁移和 UFW 旧注释识别。遇到不支持的记录时，启动和清理命令均报错，原文件和系统规则保持不变。

- XHTTP 只接受当前会话和复用参数，遇到旧参数名直接提示配置错误。

内嵌的 [YZ-tsubasa](https://github.com/P0me1oo/YZ-tsubasa) 适用 [PolyForm Noncommercial License 1.0.0](https://polyformproject.org/licenses/noncommercial/1.0.0/)，商业用途需另获授权。

Required Notice: Copyright 2026 AFK-in-RL (https://github.com/AFK-in-RL)
