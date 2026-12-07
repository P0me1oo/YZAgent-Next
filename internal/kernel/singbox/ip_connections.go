package singbox

import "context"

// 使用连接引用数，保留完整 IPv6 地址；设备数的 /64 合并不参与连接统计。
func (s *SingBox) GetIPConnectionSnapshot(context.Context) (map[int]map[string]int, error) {
	ct := s.connTrackerSafe()
	if ct == nil {
		return nil, nil
	}
	return ct.sessions.IPConnectionSnapshot(), nil
}
