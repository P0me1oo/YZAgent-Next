package directwg

import "github.com/P0me1oo/YZ-Agent/internal/accesslog"

func (m *Managed) SetBlockLog(recorder *accesslog.Recorder) {
	m.ProxyKernel.SetBlockLog(recorder)
}
