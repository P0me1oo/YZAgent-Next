//go:build linux

package machinetraffic

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

const interfaceCacheTTL = 30 * time.Second

var cachedBootID = sync.OnceValues(func() (string, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(boot))
	if id == "" {
		return "", errors.New("empty boot_id")
	}
	return id, nil
})

type cachedInterfaceKey struct {
	dev    uint64
	ino    uint64
	config string
}

type cachedInterfaceEntry struct {
	names     []string
	ifindices map[string]uint64
	expiresAt time.Time
}

var (
	ifaceCacheMu sync.Mutex
	ifaceCache   = map[cachedInterfaceKey]cachedInterfaceEntry{}
)

func currentInterfaceCacheKey(names []string) (cachedInterfaceKey, bool) {
	var st unix.Stat_t
	if err := unix.Stat("/proc/self/ns/net", &st); err != nil {
		return cachedInterfaceKey{}, false
	}
	return cachedInterfaceKey{
		dev:    uint64(st.Dev),
		ino:    uint64(st.Ino),
		config: strings.Join(names, "\x00"),
	}, true
}

// 默认路由只用来选择计费网卡；不发探测流量，也不修改系统路由。
func defaultInterfaces() ([]string, error) {
	names := map[string]bool{}
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		routes, err := netlink.RouteList(nil, family)
		if err != nil {
			return nil, err
		}
		for _, index := range defaultRouteLinkIndices(routes) {
			link, err := netlink.LinkByIndex(index)
			if err != nil {
				return nil, err
			}
			names[link.Attrs().Name] = true
		}
	}
	result := []string{}
	for name := range names {
		result = append(result, name)
	}
	if len(result) == 0 {
		return nil, errors.New("no default external interface")
	}
	return result, nil
}

// 统计硬件出口或容器自身的外网 veth；bond/VLAN 的父子接口只计一次。
func billingInterfaces(root string, names []string, linkByName func(string) (netlink.Link, error)) ([]string, error) {
	return selectInterfaces(names, func(name string) (interfaceInfo, error) {
		base := filepath.Join(root, name)
		target, err := filepath.EvalSymlinks(base)
		if err != nil {
			return interfaceInfo{}, err
		}
		lowers, err := filepath.Glob(filepath.Join(base, "lower_*"))
		if err != nil {
			return interfaceInfo{}, err
		}
		info := interfaceInfo{}
		for _, lower := range lowers {
			info.lower = append(info.lower, strings.TrimPrefix(filepath.Base(lower), "lower_"))
		}
		_, bridgeErr := os.Stat(filepath.Join(base, "bridge"))
		info.bridge = bridgeErr == nil
		typeBytes, err := os.ReadFile(filepath.Join(base, "type"))
		if err != nil {
			return interfaceInfo{}, err
		}
		if strings.TrimSpace(string(typeBytes)) != "1" {
			return interfaceInfo{}, errors.New("billing interface is not Ethernet")
		}
		info.billable = !strings.Contains(filepath.ToSlash(target), "/virtual/")
		if !info.billable {
			link, err := linkByName(name)
			if err != nil {
				return interfaceInfo{}, err
			}
			switch link.Type() {
			case "veth":
				// LXC 出口的对端位于其他网络空间。宿主机桥接端口和本地
				// veth 对不能作为出口计量，避免累计容器内部或重复流量。
				attrs := link.Attrs()
				info.billable = attrs.NetNsID >= 0 && attrs.MasterIndex == 0
			case "bond", "vlan", "bridge":
				// 仅这些聚合接口可以继续解析底层网卡；隧道不能借此通过。
			default:
				return interfaceInfo{}, errors.New("unsupported virtual billing interface")
			}
		}
		return info, nil
	})
}

func readSysfsUint(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

func readInterfaceCounters(boot string, resolved []string, expectedIfindex map[string]uint64) (Reading, map[string]uint64, error) {
	r := Reading{Boot: boot, Counters: make(map[string]Counter, len(resolved))}
	ifindices := make(map[string]uint64, len(resolved))
	for _, name := range resolved {
		base := filepath.Join("/sys/class/net", name)
		index, err := readSysfsUint(filepath.Join(base, "ifindex"))
		if err != nil {
			return Reading{}, nil, err
		}
		if expectedIfindex != nil {
			if want, ok := expectedIfindex[name]; ok && want != index {
				return Reading{}, nil, errors.New("billing interface index changed")
			}
		}
		rx, err := readSysfsUint(filepath.Join(base, "statistics/rx_bytes"))
		if err != nil {
			return Reading{}, nil, err
		}
		tx, err := readSysfsUint(filepath.Join(base, "statistics/tx_bytes"))
		if err != nil {
			return Reading{}, nil, err
		}
		ifindices[name] = index
		r.Counters[name] = Counter{Identity: fmt.Sprint(index), RX: rx, TX: tx}
	}
	return r, ifindices, nil
}

func Read(names []string) (Reading, error) {
	boot, err := cachedBootID()
	if err != nil {
		return Reading{}, err
	}
	now := time.Now()
	cacheKey, cacheable := currentInterfaceCacheKey(names)
	if cacheable {
		ifaceCacheMu.Lock()
		entry, ok := ifaceCache[cacheKey]
		if ok && now.Before(entry.expiresAt) {
			cachedNames := append([]string(nil), entry.names...)
			cachedIdx := entry.ifindices
			ifaceCacheMu.Unlock()
			if reading, _, readErr := readInterfaceCounters(boot, cachedNames, cachedIdx); readErr == nil {
				return reading, nil
			}
			ifaceCacheMu.Lock()
			delete(ifaceCache, cacheKey)
			ifaceCacheMu.Unlock()
		} else {
			ifaceCacheMu.Unlock()
		}
	}

	selected := names
	if len(selected) == 0 {
		selected, err = defaultInterfaces()
		if err != nil {
			return Reading{}, err
		}
	}
	resolved, err := billingInterfaces("/sys/class/net", selected, netlink.LinkByName)
	if err != nil {
		return Reading{}, err
	}
	reading, ifindices, err := readInterfaceCounters(boot, resolved, nil)
	if err != nil {
		return Reading{}, err
	}
	if cacheable {
		ifaceCacheMu.Lock()
		if len(ifaceCache) > 64 {
			clear(ifaceCache)
		}
		ifaceCache[cacheKey] = cachedInterfaceEntry{
			names:     append([]string(nil), resolved...),
			ifindices: ifindices,
			expiresAt: now.Add(interfaceCacheTTL),
		}
		ifaceCacheMu.Unlock()
	}
	return reading, nil
}
