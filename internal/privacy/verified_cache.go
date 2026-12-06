package privacy

import (
	"container/list"
	"os"
	"path/filepath"
	"strings"
)

const maxVerifiedFiles = 4096

// FIFO bounds metadata for externally removed files without adding a write lock
// to cache hits. Eviction only causes the next access to recheck the real file.
var verifiedOrder list.List // guarded by registry

func rememberVerifiedLocked(path string, value verifiedFile) {
	if previous, ok := registry.verified[path]; ok {
		value.position = previous.position
	} else {
		if len(registry.verified) >= maxVerifiedFiles {
			forgetVerifiedLocked(verifiedOrder.Front().Value.(string))
		}
		value.position = verifiedOrder.PushBack(path)
	}
	registry.verified[path] = value
}

func forgetVerifiedLocked(path string) {
	if value, ok := registry.verified[path]; ok {
		verifiedOrder.Remove(value.position)
		delete(registry.verified, path)
	}
}

func forgetTreeLocked(path string) {
	for candidate := range registry.verified {
		if candidate == path || strings.HasPrefix(candidate, path+string(filepath.Separator)) {
			forgetVerifiedLocked(candidate)
		}
	}
}

// RemoveFile and RemoveTree invalidate cached metadata even after a partial
// deletion. The caller serializes deletion with its own writes, as with os.Remove.
func RemoveFile(path string) error {
	err := os.Remove(path)
	registry.Lock()
	forgetVerifiedLocked(canonical(path))
	registry.Unlock()
	return err
}

func RemoveTree(path string) error {
	err := os.RemoveAll(path)
	registry.Lock()
	forgetTreeLocked(canonical(path))
	registry.Unlock()
	return err
}
