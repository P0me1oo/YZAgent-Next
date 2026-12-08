// Package buildinfo 提供 Agent 构建和内嵌内核的可审计版本信息。
package buildinfo

import (
	"fmt"
	"runtime/debug"
)

const (
	// Xray 上游和 YZ fork 的发布标识必须指向固定引用，不能使用移动分支。
	XrayUpstreamTag    = "v26.11.9"
	XrayUpstreamCommit = "676eaf66f8f05d4d558ee7a74b4736623d3feeb9"
	XrayForkVersion    = "v26.13.0"
	XrayForkCommit     = "750a943fa0d3db1d092f7e642a4beb41841a82ef"

	// sing-box 的 require 版本和 replace 后实际使用的版本需要同时记录。
	SingBoxRequestedVersion = "v1.14.8"
	SingBoxResolvedVersion  = "v1.16.2-0.20261208175556-7e7780a1370b"
	SingBoxUpstreamCommit   = "b5576563db0e9cd475f2140d40c269e99dab0085"
	SingBoxForkCommit       = "7e7780a1370b299130ae6f601a66b700847a6d1b"
)

// ModuleVersion 返回构建产物中嵌入的模块版本。
// 对于 replace 模块，同时返回替换路径和版本，便于在版本输出中确认实际 fork 提交。
func ModuleVersion(path string) string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unavailable"
	}
	for _, dep := range info.Deps {
		if dep.Path != path {
			continue
		}
		if dep.Replace != nil {
			if dep.Replace.Version == "" {
				return dep.Replace.Path
			}
			return fmt.Sprintf("%s@%s", dep.Replace.Path, dep.Replace.Version)
		}
		return fmt.Sprintf("%s@%s", dep.Path, dep.Version)
	}
	return "not-linked"
}

// Report 生成命令行程序共用的版本信息输出。
func Report(binary, version, buildTime, commit string) string {
	return fmt.Sprintf(
		"%s %s (built %s, commit %s)\n"+
			"xray-core: fork %s (upstream %s @ %s; fork commit %s; module %s)\n"+
			"sing-box: requested %s, resolved %s (upstream commit %s; fork commit %s; module %s)\n"+
			"sing-anytls: module %s",
		binary,
		version,
		buildTime,
		commit,
		XrayForkVersion,
		XrayUpstreamTag,
		XrayUpstreamCommit,
		XrayForkCommit,
		ModuleVersion("github.com/xtls/xray-core"),
		SingBoxRequestedVersion,
		SingBoxResolvedVersion,
		SingBoxUpstreamCommit,
		SingBoxForkCommit,
		ModuleVersion("github.com/sagernet/sing-box"),
		ModuleVersion("github.com/sagernet/sing-anytls"),
	)
}
