# Agent 验证与发布

统一入口为 `.github/workflows/ci.yml`。主干、开发分支、拉取请求和正式标签使用同一套检查。纯 Markdown 文档和许可证变更不触发产品回归。

## 独立检查

- 常规模块竞态测试，排除单独验证的两个内核包。
- sing-box 与 Xray 分别运行竞态测试。
- 核心依赖、安装器脚本、Mihomo 客户端分别验证。
- UFW／firewalld 与 iptables／nftables 的四种原生防火墙组合分别验证。

各项检查失败时不取消其他任务。用 GitHub 的 **Re-run failed jobs** 重跑失败项和其后续任务；安装器失败不会导致已成功的 sing-box 回归重跑。手动填写旧流程的 `reuse_run_id` 不再需要。

## 复用边界

`.github/ci/checks.json` 定义各项检查的输入范围。指纹包含对应源码、锁定依赖、工作流、辅助脚本和运行器镜像版本。Go 共用代码可能影响两个内核，因此保守地使相关 Go 检查一起失效；独立安装器检查不受无关 Go 文件变化影响。

只复用本仓库当前 CI 工作流、受信任主干／开发分支或正式标签上的成功任务。PR、外部 fork、失败、跳过和未完成结果不能作为通过依据。输入相同的检查可以跨提交复用，并保留原始提交与执行编号；构建产物必须严格匹配完整提交、版本、架构和构建方式。

附件保留 14 天；过期、缺失、接口不可用或超过最近 1,000 个附件的查询范围时重新执行。同一提交的分支与标签触发排队，后执行的流程读取前一轮结果，减少重复测试和构建。

首次使用新流程会完整检查一次。每轮摘要显示执行或复用，以及原执行编号。需要主动重新验证时，在手动运行中开启 `force_checks`。

## 正式发布

主干按源码中的版本号构建 amd64、arm64 程序并验证实际编译来源。标签必须与源码版本一致；同一提交发布标签时复用原构建包。发布前再次核对源码提交、版本、架构、程序与元数据哈希，生成校验清单，发布不重新编译。

手动发布使用 `release_tag`，选定 ref 必须指向该标签的提交。Docker 镜像继续只有手动开启 `publish_docker` 才发布，需要单独授权。

辅助流程的验证命令：

```sh
node --test .github/ci/pipeline.test.cjs
python3 -m unittest discover -s .github/ci -p 'test_*.py'
actionlint .github/workflows/ci.yml
```

本地完整产品验证仍使用 `make test`。CI 直接执行独立检查命令，保留同样的安装、竞态、核心依赖、客户端和原生防火墙覆盖。

限速定时器的内存分配作为独立基准测量：使用与 `make test` 相同的构建标签，执行 `go test -run '^$' -bench '^BenchmarkWaitRatePooledTimer$' -benchmem ./internal/kernel/singbox`。性能测量不加 `-race`，竞态模式会主动丢弃对象池条目，不能据此要求每次分配数恒为零；限速行为继续由普通竞态测试验证。
