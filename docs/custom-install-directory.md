# 自定义程序目录

`install.sh` 与 `yz-agent install` / `yz-agent upgrade` 支持 `--bin-dir` 指定自定义程序目录。

## 安装位置与目录记录

配置、凭据和实例数据固定位于 `/etc/yz-agent`，OpenRC 日志为 `/var/log/yz-agent.log`。目录记录文件为 `/etc/yz-agent/bin-dir`，内容是一行绝对路径。

无记录的新安装默认使用 `/usr/local/bin`。已有记录但内容无效时停止操作，不退回默认目录误改其他文件。状态查询、绑定变更后的服务文件生成、升级及卸载均读取 `/etc/yz-agent/bin-dir`；卸载仅清理 `yz-agent` 程序与 `/usr/bin/yz-agent` 符号链接，不递归删除用户指定的程序目录。

路径只支持字母、数字和 `/._-`，拒绝空格、控制字符、相对路径、根目录以及中间的重复斜线、`.` 和 `..`。程序分区必须允许执行并支持硬链接。systemd 使用 `RequiresMountsFor`，OpenRC 增加 `localmount` 依赖，保证重启后先挂载再启动。

## 原生迁移、升级与回滚

`yz-agent install` 与 `yz-agent upgrade` 共用安装根目录中的文件锁 `/etc/yz-agent/.install-lock`，在目标程序分区暂存并校验单二进制 `yz-agent-linux-{arch}`（校验 `SHA256SUMS` 与 Ed25519 签名 `SHA256SUMS.sig` 及版本信息）。

同目录升级使用硬链接保留旧程序；迁移到其他目录时，原二进制留在原位置，直到新服务重启并通过 `/healthz` 健康检查后才清理原目录中的旧二进制。大文件的最终替换均在目标分区内原子重命名，不依赖跨分区重命名。

替换前的错误不改变运行文件；替换、服务启动或健康检查失败会自动回滚程序、配置备份、目录记录、服务文件与 CLI 符号链接。进程被强制终止或断电中断后，应先核对遗留锁与临时文件，确认无并发操作后再重试。
