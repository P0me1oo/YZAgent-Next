# 主机监控

YZ-Agent 与 Next 通过每 5 秒的机器控制心跳（`machine.control`）协商主机监控。回执声明 `host_metrics_version: 1` 后，Agent 约每 10 秒采集一次主机负载、内存、磁盘、网卡流量与 TCP 拥塞控制算法（`CollectHostSample` + `TCPCongestion`）随控制心跳上报，每台机器共用一份采样；未启用时零采样开销。

机器运行心跳（`machine.state`）仅发送轻量空载荷维持会话在线；节点状态上报中的 `metrics` 仅在配置了中转故障转移调度探针时携带 `scheduling_probes`。在面板声明的遥测短租约内，节点按需省略管理端未使用的设备明细。
