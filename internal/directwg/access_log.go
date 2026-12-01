package directwg

import "github.com/P0me1oo/YZ-Agent/internal/accesslog"

func (m *Managed) SetBlockLog(recorder *accesslog.Recorder) {
	if consumer, ok := m.Kernel.(interface{ SetBlockLog(*accesslog.Recorder) }); ok {
		consumer.SetBlockLog(recorder)
	}
}
