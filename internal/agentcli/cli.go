package agentcli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/buildinfo"
	"github.com/P0me1oo/YZ-Agent/internal/config"
)

var (
	defaultInstallRoot     = config.InstallRootPath()
	defaultConfigPath      = defaultInstallRoot + "/config.yml"
	defaultMetaPath        = defaultInstallRoot + "/install-meta.json"
	defaultCredentialsPath = defaultInstallRoot + "/credentials.env"
	defaultSymlinkPath     = "/usr/bin/yz-agent"
	downloadBase           = "https://github.com/P0me1oo/YZAgent-Next/releases"
)

var (
	version   = "v1.20.0"
	buildTime = "unknown"
	commit    = "unknown"
)

// Run 执行管理子命令，由统一入口传入构建版本。
func Run(args []string, buildVersion, builtAt, revision string) error {
	version, buildTime, commit = buildVersion, builtAt, revision
	return run(args)
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}
	switch args[0] {
	case "install":
		return runInstall(args[1:])
	case "upgrade":
		return runUpgrade(args[1:])
	case "uninstall":
		return runUninstall(args[1:])
	case "privacy":
		return runPrivacy(args[1:])
	case "internal-machine-operation":
		return runRemote(args[1:])
	case "status":
		return runStatus()
	case "list":
		return runList(args[1:])
	case "instance":
		return runInstance(args[1:])
	case "service":
		return runService(args[1:])
	case "logs", "log":
		return runService([]string{"logs"})
	case "health":
		return runHealth()
	case "doctor":
		return runDoctor(args[1:])
	case "bind":
		return runBind(args[1:])
	case "bind-machine":
		return runBind(append([]string{"add-machine"}, args[1:]...))
	case "unbind-machine":
		return runBind(append([]string{"remove-machine"}, args[1:]...))
	case "start", "stop", "restart", "enable", "disable":
		return runService(args)
	case "version", "-v", "--version":
		fmt.Println(buildinfo.Report("yz-agent", version, buildTime, commit))
		return nil
	case "config":
		return runConfig(args[1:])
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown command: %s", args[0])
	}
}

func printUsage() {
	fmt.Println(`yz-agent commands:
  yz-agent help
  yz-agent run [-c PATH]
  yz-agent install --panel URL --token TOKEN --machine-id ID [--replace-instance ID] [flags]
  yz-agent upgrade [--version VERSION] [--github-proxy URL] [--binary PATH] [--bin-dir DIR]
  yz-agent uninstall [--purge] [--yes]
  yz-agent status
  yz-agent list [--output text|json]
  yz-agent instance list [--output text|json]
  yz-agent instance get <id> [--output text|json]
  yz-agent config init --mode machine --panel-url URL --token TOKEN --machine-id ID [flags]
  yz-agent config health-port [--config PATH]
  yz-agent config bin-dir [--path-file PATH]
  yz-agent config kernel <xray|singbox> [--instance ID] [--config PATH] [--force]
  yz-agent privacy logs [--config 路径] [--instance 实例] [--file 文件名]
  yz-agent service status|start|stop|restart|enable|disable|logs
  yz-agent health
  yz-agent doctor time [--config PATH] [--output text|json]
  yz-agent bind add-machine --panel-url URL --token TOKEN --machine-id ID [--kernel singbox|xray]
  yz-agent bind remove <instance-id>
  yz-agent bind remove-machine --panel URL --machine-id ID
  yz-agent version

shortcuts:
  yz-agent start|stop|restart        = yz-agent service start|stop|restart
  yz-agent log|logs                  = yz-agent service logs
  yz-agent bind-machine ...          = yz-agent bind add-machine ...
  yz-agent unbind-machine ...        = yz-agent bind remove-machine ...`)
}

func ensureRoot(cmd string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("%s requires root privileges; run with sudo", cmd)
	}
	return nil
}

func resolveDownloadURL(artifact, version string) string {
	if version == "latest" {
		return downloadBase + "/latest/download/" + artifact
	}
	return downloadBase + "/download/" + version + "/" + artifact
}

func downloadFileWithClient(client *http.Client, url, dest string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w from %s", releaseHTTPError(resp.StatusCode), url)
	}
	f, err := os.Create(dest + ".part")
	if err != nil {
		return err
	}
	defer os.Remove(dest + ".part")
	const maxReleaseArtifact = 512 << 20
	written, err := io.Copy(f, io.LimitReader(resp.Body, maxReleaseArtifact+1))
	if err != nil {
		_ = f.Close()
		return err
	}
	if written > maxReleaseArtifact {
		_ = f.Close()
		return errors.New("发布附件超过大小限制")
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(dest+".part", dest)
}

func verifyReleaseChecksum(path, artifact string, checksums []byte) error {
	var expected string
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == artifact {
			expected = fields[0]
			break
		}
	}
	if len(expected) != 64 {
		return fmt.Errorf("checksum for %s is missing or invalid", artifact)
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s for checksum: %w", artifact, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("checksum %s: %w", artifact, err)
	}
	actual := fmt.Sprintf("%x", h.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("checksum mismatch for %s", artifact)
	}
	return nil
}

func installedVersion(_ string, report []byte) string {
	fields := strings.Fields(string(report))
	if len(fields) >= 2 && fields[0] == "yz-agent" && releaseVersionPattern.MatchString(fields[1]) {
		return fields[1]
	}
	return "unknown"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func lstatExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".yz-agent-tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".yz-agent-copy-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, srcFile); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

func runCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
