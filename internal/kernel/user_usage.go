package kernel

import (
	"sort"

	"github.com/P0me1oo/YZ-Agent/internal/deviceip"
	"github.com/P0me1oo/YZ-Agent/internal/model"
)

type UsageSample struct {
	Traffic     model.TrafficCounters
	OnlineUsers int
	Connections int
	Users       map[int]*UserConnections
}

type UserConnections struct {
	Count     int
	addresses map[string]int
	overflow  bool
}

func NewUsageSample(ids []int) UsageSample {
	var sample UsageSample
	if len(ids) != 0 {
		sample.Users = make(map[int]*UserConnections, len(ids))
		for _, id := range ids {
			sample.Users[id] = &UserConnections{}
		}
	}
	return sample
}

func (u *UserConnections) AddAddress(source string) {
	u.AddConnections(source, 0)
}

// A very large user's list must not exhaust the shared control frame or look complete.
func (u *UserConnections) AddConnections(source string, count int) {
	if u.overflow || count < 0 {
		return
	}
	ip := deviceip.PublicAddress(source)
	if ip == "" {
		return
	}
	if u.addresses == nil {
		u.addresses = make(map[string]int)
	}
	u.addresses[ip] += count
	if len(u.addresses) > 256 {
		u.overflow = true
		u.addresses = nil
	}
}

func (u *UserConnections) Addresses() []string {
	if u.overflow {
		return nil
	}
	ips := make([]string, 0, len(u.addresses))
	for ip := range u.addresses {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	return ips
}

func (u *UserConnections) IPConnections() map[string]int {
	if u.overflow {
		return nil
	}
	counts := make(map[string]int, len(u.addresses))
	for ip, n := range u.addresses {
		counts[ip] = n
	}
	return counts
}
