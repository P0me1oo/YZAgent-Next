package agentcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/panel"
)

type remoteChecks struct {
	platform     string
	uid          int
	service      func() (serviceManager, error)
	executor     func(serviceManager) bool
	owned        func(serviceManager) bool
	installation func() bool
	upgrade      func(serviceManager) bool
}

func RemoteCapabilities() panel.ManagementCapabilities {
	return inspectRemote(remoteChecks{
		platform: runtime.GOOS, uid: os.Geteuid(),
		service: detectServiceManager,
		executor: func(manager serviceManager) bool {
			name := "setsid"
			if manager == serviceManagerSystemd {
				name = "systemd-run"
			}
			_, err := exec.LookPath(name)
			return err == nil
		},
		owned: func(manager serviceManager) bool {
			if manager != serviceManagerSystemd {
				return openRCManagedProcess(serviceName)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=MainPID", "--value", systemdServiceName).Output()
			return err == nil && strings.TrimSpace(string(out)) == strconv.Itoa(os.Getpid())
		},
		installation: func() bool {
			paths, err := loadInstallPaths(defaultBinDirFile)
			if err != nil {
				return false
			}
			executable, err := os.Executable()
			if err != nil {
				return false
			}
			// The old running image can still restart the registered service after replacement.
			return filepath.Clean(executable) == filepath.Clean(paths.installedBinary())
		},
		upgrade: func(manager serviceManager) bool {
			info, err := os.Stat(defaultConfigPath)
			return err == nil && info.Mode().IsRegular() && validateInstalledServices(manager) == nil
		},
	})
}

func inspectRemote(check remoteChecks) panel.ManagementCapabilities {
	result := panel.ManagementCapabilities{Version: 1}
	unavailable := func(reason string) panel.ManagementCapabilities {
		result.Restart.Reason, result.Upgrade.Reason = reason, reason
		return result
	}
	if check.platform != "linux" {
		return unavailable("unsupported_os")
	}
	if check.uid != 0 {
		return unavailable("root_required")
	}
	manager, err := check.service()
	if err != nil {
		return unavailable("service_manager_missing")
	}
	if !check.owned(manager) {
		return unavailable("service_unrecognized")
	}
	if !check.executor(manager) {
		return unavailable("executor_missing")
	}
	if !check.installation() {
		return unavailable("installation_invalid")
	}
	result.Restart.Supported = true
	result.Upgrade.Supported = check.upgrade(manager)
	if !result.Upgrade.Supported {
		result.Upgrade.Reason = "installation_invalid"
	}
	return result
}
