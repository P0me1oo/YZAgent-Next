package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func convergeProcessGOMAXPROCS() {
	convergeGOMAXPROCS(os.Getenv, runtime.NumCPU(), "/sys/fs/cgroup", "/proc/self/cgroup", runtime.GOMAXPROCS)
}

func convergeGOMAXPROCS(
	getenv func(string) string,
	hostCPUs int,
	cgroupRoot string,
	procCgroupPath string,
	maxProcs func(int) int,
) {
	if strings.TrimSpace(getenv("GOMAXPROCS")) != "" {
		return
	}
	cpus := detectEffectiveCPUsFromFS(hostCPUs, cgroupRoot, procCgroupPath)
	if cpus < 1 {
		return
	}
	if cur := maxProcs(0); cpus < cur {
		maxProcs(cpus)
	}
}

func detectEffectiveCPUsFromFS(hostCPUs int, cgroupRoot, procCgroupPath string) int {
	n := hostCPUs
	if n < 1 {
		n = 1
	}
	if c, ok := readCgroupCPUCountFromFS(cgroupRoot, procCgroupPath); ok && c < n {
		n = c
	}
	if n < 1 {
		return 1
	}
	return n
}

func readCgroupCPUCountFromFS(cgroupRoot, procCgroupPath string) (int, bool) {
	v2Rel, cpuRel, cpusetRel := readProcCgroupPaths(procCgroupPath)
	best := 0
	found := false
	takeMin := func(n int, ok bool) {
		if !ok || n < 1 {
			return
		}
		if !found || n < best {
			best = n
			found = true
		}
	}

	// cgroup v2: cpu.max 与 cpuset.cpus(.effective)
	for _, dir := range uniquePaths(
		joinCgroupSubpath(cgroupRoot, v2Rel),
		cgroupRoot,
	) {
		if raw, err := os.ReadFile(filepath.Join(dir, "cpu.max")); err == nil {
			takeMin(parseCPUMax(string(raw)))
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "cpuset.cpus.effective")); err == nil {
			if n, ok := parseCPUSet(string(raw)); ok {
				takeMin(n, true)
				continue
			}
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "cpuset.cpus")); err == nil {
			takeMin(parseCPUSet(string(raw)))
		}
	}

	// cgroup v1: cpu.cfs_quota_us / cpu.cfs_period_us
	for _, base := range []string{
		filepath.Join(cgroupRoot, "cpu"),
		filepath.Join(cgroupRoot, "cpu,cpuacct"),
	} {
		for _, dir := range uniquePaths(
			joinCgroupSubpath(base, cpuRel),
			base,
		) {
			quotaRaw, err := os.ReadFile(filepath.Join(dir, "cpu.cfs_quota_us"))
			if err != nil {
				continue
			}
			periodRaw, _ := os.ReadFile(filepath.Join(dir, "cpu.cfs_period_us"))
			takeMin(parseCFSQuota(string(quotaRaw), string(periodRaw)))
		}
	}

	// cgroup v1: cpuset.effective_cpus / cpuset.cpus
	cpusetBase := filepath.Join(cgroupRoot, "cpuset")
	for _, dir := range uniquePaths(
		joinCgroupSubpath(cpusetBase, cpusetRel),
		cpusetBase,
	) {
		if raw, err := os.ReadFile(filepath.Join(dir, "cpuset.effective_cpus")); err == nil {
			if n, ok := parseCPUSet(string(raw)); ok {
				takeMin(n, true)
				continue
			}
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "cpuset.cpus")); err == nil {
			takeMin(parseCPUSet(string(raw)))
		}
	}

	if !found || best < 1 {
		return 0, false
	}
	return best, true
}

func readProcCgroupPaths(procCgroupPath string) (v2Rel, cpuRel, cpusetRel string) {
	if procCgroupPath == "" {
		return "", "", ""
	}
	raw, err := os.ReadFile(procCgroupPath)
	if err != nil {
		return "", "", ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 {
			continue
		}
		rel := cleanRelCgroupPath(parts[2])
		if parts[0] == "0" && parts[1] == "" {
			v2Rel = rel
			continue
		}
		for _, ctrl := range strings.Split(parts[1], ",") {
			switch ctrl {
			case "cpu":
				cpuRel = rel
			case "cpuset":
				cpusetRel = rel
			}
		}
	}
	return v2Rel, cpuRel, cpusetRel
}

func cleanRelCgroupPath(raw string) string {
	trimmed := strings.TrimLeft(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}

func joinCgroupSubpath(base, rel string) string {
	if rel == "" {
		return ""
	}
	return filepath.Join(base, rel)
}

func uniquePaths(paths ...string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		dup := false
		for _, existing := range out {
			if existing == p {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, p)
		}
	}
	return out
}

func parseCPUMax(raw string) (int, bool) {
	fields := strings.Fields(raw)
	if len(fields) == 0 || strings.EqualFold(fields[0], "max") {
		return 0, false
	}
	quota, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || quota <= 0 {
		return 0, false
	}
	period := int64(100000)
	if len(fields) > 1 {
		if p, err := strconv.ParseInt(fields[1], 10, 64); err == nil && p > 0 {
			period = p
		}
	}
	return max(1, int((quota+period-1)/period)), true
}

func parseCFSQuota(quotaRaw, periodRaw string) (int, bool) {
	quota, err := strconv.ParseInt(strings.TrimSpace(quotaRaw), 10, 64)
	if err != nil || quota <= 0 {
		return 0, false
	}
	period := int64(100000)
	if p, err := strconv.ParseInt(strings.TrimSpace(periodRaw), 10, 64); err == nil && p > 0 {
		period = p
	}
	return max(1, int((quota+period-1)/period)), true
}

func parseCPUSet(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	n := 0
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if lo, hi, ok := strings.Cut(part, "-"); ok {
			a, err1 := strconv.Atoi(strings.TrimSpace(lo))
			b, err2 := strconv.Atoi(strings.TrimSpace(hi))
			if err1 != nil || err2 != nil || a < 0 || b < a {
				return 0, false
			}
			n += b - a + 1
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return 0, false
		}
		n++
	}
	if n < 1 {
		return 0, false
	}
	return n, true
}
