package privacy

import (
	"os"
	"path/filepath"
	"strings"
)

type StateKind string

const (
	PendingState        StateKind = "pending-"
	MachineTrafficState StateKind = "machine-traffic-"
	AutoSpeedState      StateKind = "auto-speed-"
	RenewalState        StateKind = "renewal-"
)

var stateKinds = []StateKind{PendingState, MachineTrafficState, AutoSpeedState, RenewalState}

func StatePath(dir string, kind StateKind, name string) string {
	return filepath.Join(dir, string(kind)+name)
}

func ManagedStateFile(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	for _, component := range strings.Split(rel, string(os.PathSeparator)) {
		for _, kind := range stateKinds {
			if strings.HasPrefix(component, string(kind)) {
				return true
			}
		}
	}
	return false
}
