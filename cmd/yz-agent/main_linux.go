//go:build linux

package main

import (
	"runtime"

	"golang.org/x/sys/unix"
)

func init() {
	// 进程级关闭透明大页并按容器配额收敛调度核数，不在此处输出日志以免污染子命令标准输出。
	_ = disableTransparentHugePages()
	convergeProcessGOMAXPROCS()
	// 初始线程留在宿主网络空间，供 /proc/net 等依赖进程主线程的接口使用。
	runtime.LockOSThread()
}

func disableTransparentHugePages() error {
	return unix.Prctl(unix.PR_SET_THP_DISABLE, 1, 0, 0, 0)
}

func transparentHugePagesDisabledFlag() (int, error) {
	return unix.PrctlRetInt(unix.PR_GET_THP_DISABLE, 0, 0, 0, 0)
}
