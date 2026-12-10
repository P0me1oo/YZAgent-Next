package agentcli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

// Only the current installer owns this directory. The old service is stopped
// before the request is armed, including on a reinstall of the same binding.
func installHeartbeatPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), installLockName, "heartbeat")
}

func heartbeatIdentity(panelURL string, machineID int, token string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00%s", privacy.NormalizePanelURL(panelURL), machineID, token)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ConfirmInstallHeartbeat records an accepted report for this installer and
// credential. Normal service starts have no pending confirmation.
func ConfirmInstallHeartbeat(configPath string, instance *config.Config) error {
	path := installHeartbeatPath(configPath)
	target, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || string(target) != heartbeatIdentity(instance.Panel.URL, instance.Machine.MachineID, instance.Machine.Token) {
		return err
	}
	return os.Rename(path, path+".confirmed")
}
