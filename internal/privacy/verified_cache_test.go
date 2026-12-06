package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifiedCacheBoundAndDeletion(t *testing.T) {
	dir := t.TempDir()
	state, err := New([]Key{testKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	Bind(dir, state, nil, true)
	t.Cleanup(func() { Bind(dir, nil, nil, true) })
	for i := range maxVerifiedFiles + 128 {
		path := filepath.Join(dir, fmt.Sprintf("%d.json", i))
		if err := WriteFile(path, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		// Simulate files removed outside the protected storage API.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	registry.RLock()
	count, order := len(registry.verified), verifiedOrder.Len()
	registry.RUnlock()
	if count > maxVerifiedFiles || count != order {
		t.Fatalf("cache size=%d order=%d", count, order)
	}
	if err := RemoveTree(dir); err != nil {
		t.Fatal(err)
	}
	registry.RLock()
	defer registry.RUnlock()
	for path := range registry.verified {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			t.Fatal("removed directory remains cached")
		}
	}
}

func TestVerifiedCacheEvictionPreservesOwnership(t *testing.T) {
	dir := t.TempDir()
	state, err := New([]Key{testKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "secret.json")
	Bind(dir, state, nil, true)
	if err := WriteFile(path, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	registry.Lock()
	forgetVerifiedLocked(canonical(path))
	registry.Unlock()
	Bind(dir, nil, nil, true)
	if err := WriteFile(path, []byte("replacement"), 0600); err == nil {
		t.Fatal("eviction allowed an unbound encrypted file to be overwritten")
	}
	Bind(dir, state, nil, true)
	t.Cleanup(func() { Bind(dir, nil, nil, true) })
	if err := RemoveFile(path); err != nil {
		t.Fatal(err)
	}
	registry.RLock()
	_, cached := registry.verified[canonical(path)]
	registry.RUnlock()
	if cached {
		t.Fatal("deleted file remains cached")
	}
}
