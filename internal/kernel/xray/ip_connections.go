package xray

import "context"

func (d *LimitDispatcher) IPConnectionSnapshot() map[int]map[string]int {
	return d.sessions.IPConnectionSnapshot()
}

// 热重载后仍计入排空中的旧连接，按真实入口统计一次。
func (x *Xray) GetIPConnectionSnapshot(context.Context) (map[int]map[string]int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	counts := make(map[int]map[string]int)
	merge := func(d *LimitDispatcher) {
		if d == nil {
			return
		}
		for uid, ips := range d.IPConnectionSnapshot() {
			if counts[uid] == nil {
				counts[uid] = make(map[string]int)
			}
			for ip, n := range ips {
				counts[uid][ip] += n
			}
		}
	}
	merge(x.limitDispatcher)
	for _, previous := range x.retired {
		merge(previous.dispatcher)
	}
	return counts, nil
}
