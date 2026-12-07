package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const DefaultInstallRoot = "/etc/yz-agent"

func InstallRootPath() string {
	return DefaultInstallRoot
}

func ResolveInstallRoot() (string, error) {
	return resolveInstallRoot(DefaultInstallRoot)
}

func resolveInstallRoot(root string) (string, error) {
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return root, nil
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("installation path is not a directory: %s", root)
	}
	return root, nil
}

func CanonicalConfigPath(name string) string {
	return filepath.Clean(name)
}
