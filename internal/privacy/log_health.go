package privacy

import (
	"sync"
	"sync/atomic"
)

type logHealth struct {
	failures atomic.Uint64
	broken   atomic.Bool
}

var logHealthByKey sync.Map

func healthFor(s *State) *logHealth {
	if value, ok := logHealthByKey.Load(s.current); ok {
		return value.(*logHealth)
	}
	value, _ := logHealthByKey.LoadOrStore(s.current, &logHealth{})
	return value.(*logHealth)
}

func LogHealth(s *State) (uint64, bool) {
	health := healthFor(s)
	return health.failures.Load(), health.broken.Load()
}
