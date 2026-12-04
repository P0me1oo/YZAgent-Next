package config

import (
	"path/filepath"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

var privateCertificateExtensions = map[string]bool{".pem": true, ".key": true, ".crt": true}

func managedPrivateFile(c *Config, path string) bool {
	if path == c.Kernel.CustomConfig && within(c.Kernel.ConfigDir, path) {
		return true
	}
	if privateCertificateExtensions[filepath.Ext(path)] {
		return true
	}
	if within(c.Cert.CertDir, path) && filepath.Ext(path) == ".json" {
		return true
	}
	return privacy.ManagedStateFile(c.Kernel.ConfigDir, path)
}
