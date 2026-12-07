package agentcli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	serviceName             = "yz-agent"
	systemdServiceName      = serviceName + ".service"
	systemdServiceFilePath  = "/etc/systemd/system/" + systemdServiceName
	openRCServiceFilePath   = "/etc/init.d/" + serviceName
	openRCLogPath           = "/var/log/" + serviceName + ".log"
	systemdRuntimeDirectory = "/run/systemd/system"
)

type serviceManager string

const (
	serviceManagerSystemd serviceManager = "systemd"
	serviceManagerOpenRC  serviceManager = "openrc"
)

type serviceCommandSpec struct {
	name string
	args []string
}

func detectServiceManager() (serviceManager, error) {
	return detectServiceManagerWith(exec.LookPath, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	})
}

func detectServiceManagerWith(
	lookPath func(string) (string, error),
	isDir func(string) bool,
) (serviceManager, error) {
	if _, err := lookPath("systemctl"); err == nil && isDir(systemdRuntimeDirectory) {
		return serviceManagerSystemd, nil
	}
	for _, command := range []string{"openrc-run", "rc-service", "rc-update", "supervise-daemon"} {
		if _, err := lookPath(command); err != nil {
			return "", errors.New("a running systemd or OpenRC service manager is required")
		}
	}
	return serviceManagerOpenRC, nil
}

func serviceFilePathFor(manager serviceManager) (string, error) {
	switch manager {
	case serviceManagerSystemd:
		return systemdServiceFilePath, nil
	case serviceManagerOpenRC:
		return openRCServiceFilePath, nil
	default:
		return "", fmt.Errorf("unsupported service manager: %s", manager)
	}
}

func serviceCommandFor(manager serviceManager, action string, useSudo bool, rest []string) (serviceCommandSpec, error) {
	return serviceCommandForUnit(manager, serviceName, openRCLogPath, action, useSudo, rest)
}

func serviceCommandForUnit(manager serviceManager, unitBaseName, logPath, action string, useSudo bool, rest []string) (serviceCommandSpec, error) {
	var spec serviceCommandSpec
	unitFileName := unitBaseName + ".service"
	switch manager {
	case serviceManagerSystemd:
		switch action {
		case "status":
			spec = serviceCommandSpec{name: "systemctl", args: append([]string{"status", unitFileName, "--no-pager"}, rest...)}
		case "start", "stop", "restart", "enable", "disable":
			spec = serviceCommandSpec{name: "systemctl", args: append([]string{action, unitFileName}, rest...)}
		case "logs":
			if len(rest) == 0 {
				rest = []string{"-f"}
			}
			spec = serviceCommandSpec{name: "journalctl", args: append([]string{"-u", unitFileName}, rest...)}
		default:
			return serviceCommandSpec{}, fmt.Errorf("unknown service command: %s", action)
		}
	case serviceManagerOpenRC:
		switch action {
		case "status", "start", "stop", "restart":
			spec = serviceCommandSpec{name: "rc-service", args: append([]string{unitBaseName, action}, rest...)}
		case "enable":
			spec = serviceCommandSpec{name: "rc-update", args: []string{"add", unitBaseName, "default"}}
		case "disable":
			spec = serviceCommandSpec{name: "rc-update", args: []string{"del", unitBaseName, "default"}}
		case "logs":
			if len(rest) == 0 {
				rest = []string{"-f"}
			}
			spec = serviceCommandSpec{name: "tail", args: append(rest, logPath)}
		default:
			return serviceCommandSpec{}, fmt.Errorf("unknown service command: %s", action)
		}
	default:
		return serviceCommandSpec{}, fmt.Errorf("unsupported service manager: %s", manager)
	}

	if useSudo {
		spec.args = append([]string{spec.name}, spec.args...)
		spec.name = "sudo"
	}
	return spec, nil
}

func runManagedService(manager serviceManager, action string, useSudo bool, rest ...string) error {
	spec, err := serviceCommandFor(manager, action, useSudo, rest)
	if err != nil {
		return err
	}
	return runCommand(spec.name, spec.args...)
}

func runDetectedManagedService(action string, useSudo bool, rest ...string) error {
	manager, err := detectServiceManager()
	if err != nil {
		return err
	}
	return runManagedService(manager, action, useSudo, rest...)
}

func reloadServiceManager(manager serviceManager) error {
	if manager != serviceManagerSystemd {
		return nil
	}
	return runCommand("systemctl", "daemon-reload")
}

func resetFailedService(manager serviceManager, unitBaseName string) {
	if manager == serviceManagerSystemd {
		_ = exec.Command("systemctl", "reset-failed", unitBaseName+".service").Run()
	}
}

func serviceState() string {
	manager, err := detectServiceManager()
	if err != nil {
		return "unknown"
	}
	return serviceStateFor(manager)
}

func serviceStateFor(manager serviceManager) string {
	return serviceStateForUnit(manager, serviceName)
}

func serviceStateForUnit(manager serviceManager, unitBaseName string) string {
	switch manager {
	case serviceManagerSystemd:
		out, err := exec.Command("systemctl", "is-active", unitBaseName+".service").CombinedOutput()
		state := strings.TrimSpace(string(out))
		if state != "" {
			return state
		}
		if err != nil {
			return "unknown"
		}
		return state
	case serviceManagerOpenRC:
		out, err := exec.Command("rc-service", unitBaseName, "status").CombinedOutput()
		return normalizeOpenRCState(string(out), err)
	default:
		return "unknown"
	}
}

func normalizeOpenRCState(output string, err error) string {
	state := strings.ToLower(strings.TrimSpace(output))
	switch {
	case strings.Contains(state, "status: started"):
		return "active"
	case strings.Contains(state, "status: crashed") || strings.Contains(state, "status: unsupervised"):
		return "failed"
	case strings.Contains(state, "status: stopped") || strings.Contains(state, "status: inactive"):
		return "inactive"
	case err != nil:
		return "unknown"
	default:
		return "active"
	}
}

type serviceRenderSpec struct {
	unitBaseName    string
	serviceFilePath string
	installRoot     string
	configPath      string
	credentialsPath string
	openRCLogPath   string
	extraSystemd    []string
}

func defaultServiceRenderSpec(manager serviceManager) (serviceRenderSpec, error) {
	filePath, err := serviceFilePathFor(manager)
	if err != nil {
		return serviceRenderSpec{}, err
	}
	return serviceRenderSpec{
		unitBaseName:    serviceName,
		serviceFilePath: filePath,
		installRoot:     defaultInstallRoot,
		configPath:      defaultConfigPath,
		credentialsPath: defaultCredentialsPath,
		openRCLogPath:   openRCLogPath,
	}, nil
}

func serviceDefinitionFor(manager serviceManager) (string, []byte, os.FileMode, error) {
	paths, err := loadInstallPaths(defaultBinDirFile)
	if err != nil {
		return "", nil, 0, err
	}
	return serviceDefinitionForPaths(manager, paths)
}

func serviceDefinitionForPaths(manager serviceManager, paths installPaths) (string, []byte, os.FileMode, error) {
	spec, err := defaultServiceRenderSpec(manager)
	if err != nil {
		return "", nil, 0, err
	}
	return serviceDefinitionWithSpec(manager, paths, spec)
}

func serviceDefinitionWithSpec(manager serviceManager, paths installPaths, spec serviceRenderSpec) (string, []byte, os.FileMode, error) {
	switch manager {
	case serviceManagerSystemd:
		stdOut := "journal"
		stdErr := "journal"
		extraLines := ""
		for _, line := range spec.extraSystemd {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if val, ok := strings.CutPrefix(trimmed, "StandardOutput="); ok {
				stdOut = val
				continue
			}
			if val, ok := strings.CutPrefix(trimmed, "StandardError="); ok {
				stdErr = val
				continue
			}
			extraLines += trimmed + "\n"
		}
		unit := fmt.Sprintf(`[Unit]
Description=YZ-Agent
Documentation=https://github.com/P0me1oo/YZAgent-Next
After=network-online.target
Wants=network-online.target
RequiresMountsFor=%s

[Service]
Type=simple
WorkingDirectory=%s
EnvironmentFile=-%s
ExecStart=%s run -c %s
Restart=always
RestartSec=5
TimeoutStopSec=150s
LimitNOFILE=1048576
NoNewPrivileges=true
StandardOutput=%s
StandardError=%s
%s
[Install]
WantedBy=multi-user.target
`, paths.binDir, spec.installRoot, spec.credentialsPath, paths.binary(), spec.configPath, stdOut, stdErr, extraLines)
		return spec.serviceFilePath, []byte(unit), 0o644, nil
	case serviceManagerOpenRC:
		script := fmt.Sprintf(`#!/sbin/openrc-run

name="YZ-Agent"
description="YZ-Agent node backend"
supervisor=supervise-daemon
command="%s"
command_args="run -c %s"
directory="%s"
pidfile="/run/%s.pid"
output_log="%s"
error_log="%s"
respawn_delay=5
respawn_max=0
retry="TERM/150/KILL/5"
no_new_privs=true
rc_ulimit="-n 1048576"

depend() {
    need net localmount
}

start_pre() {
    local line key value
    if [ -r "%s" ]; then
        while IFS= read -r line || [ -n "$line" ]; do
            case "$line" in
                ""|\#*) continue ;;
            esac
            key=${line%%%%=*}
            if [ "$key" = "$line" ]; then
                eerror "Invalid credentials entry: missing '='"
                return 1
            fi
            case "$key" in
                ""|[0-9]*|*[!A-Za-z0-9_]*)
                    eerror "Invalid credentials key: $key"
                    return 1
                    ;;
            esac
            value=${line#*=}
            export "${key}=${value}"
        done < "%s"
    fi
    checkpath -f -m 0640 -o root:root "%s"
}
`, paths.binary(), spec.configPath, spec.installRoot, spec.unitBaseName, spec.openRCLogPath, spec.openRCLogPath,
			spec.credentialsPath, spec.credentialsPath, spec.openRCLogPath)
		return spec.serviceFilePath, []byte(script), 0o755, nil
	default:
		return "", nil, 0, fmt.Errorf("unsupported service manager: %s", manager)
	}
}
