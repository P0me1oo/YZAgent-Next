package agentcli

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

const (
	defaultBinDir   = "/usr/local/bin"
	installLockName = ".install-lock"
)

var defaultBinDirFile = defaultInstallRoot + "/bin-dir"

type installPaths struct {
	binDir   string
	recorded bool
}

func (p installPaths) binary() string {
	return path.Join(p.binDir, "yz-agent")
}

// The default directory does not establish ownership of another installation.
func (p installPaths) removeMovedBinary(target installPaths, cliPath string) error {
	if !p.recorded || p.binDir == target.binDir || p.binary() == cliPath {
		return nil
	}
	err := os.Remove(p.binary())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// 程序目录会写入 shell 和 systemd 服务文件，只接受无需额外转义的绝对路径。
func validateBinDir(dir string) (string, error) {
	if !strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, "//") {
		return "", errors.New("binary directory must be an absolute Linux path")
	}
	for _, c := range dir {
		if c != '/' && c != '.' && c != '_' && c != '-' &&
			(c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return "", errors.New("binary directory supports only letters, numbers, /, ., _, and -")
		}
	}
	clean := path.Clean(dir)
	if clean == "/" || clean != strings.TrimRight(dir, "/") {
		return "", errors.New("binary directory must not be / or contain repeated slashes, . or .. components")
	}
	return clean, nil
}

func resolveCanonicalBinDir(raw string) (string, error) {
	clean, err := validateBinDir(raw)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(clean); err == nil && info.IsDir() {
		if resolved, evalErr := filepath.EvalSymlinks(clean); evalErr == nil {
			return validateBinDir(resolved)
		}
	}
	return clean, nil
}

func loadInstallPaths(file string) (installPaths, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return installPaths{binDir: defaultBinDir}, nil
	}
	if err != nil {
		return installPaths{}, fmt.Errorf("read binary directory: %w", err)
	}
	dir, err := validateBinDir(strings.TrimSuffix(string(data), "\n"))
	if err != nil {
		return installPaths{}, fmt.Errorf("invalid %s: %w", file, err)
	}
	return installPaths{binDir: dir, recorded: true}, nil
}

func writeBinDirRecord(file, binDir string) error {
	clean, err := validateBinDir(binDir)
	if err != nil {
		return err
	}
	return writeFileAtomic(file, []byte(clean+"\n"), 0o644)
}

func runConfigBinDir(args []string) error {
	file := defaultBinDirFile
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--path-file" {
			return errors.New("usage: yz-agent config bin-dir [--path-file PATH]")
		}
		file = args[1]
	}
	paths, err := loadInstallPaths(file)
	if err != nil {
		return err
	}
	fmt.Println(paths.binDir)
	return nil
}

// 统一在安装数据目录持有安装锁，避免并发安装、升级或重启过程互相覆盖。
func lockInstallation(root string) (func(), error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	lock := filepath.Join(root, installLockName)
	if err := os.Mkdir(lock, 0o700); err != nil {
		return nil, fmt.Errorf("cannot lock installation at %s; check for another installer or an interrupted operation: %w", lock, err)
	}
	info, err := os.Stat(lock)
	if err != nil {
		_ = os.Remove(lock)
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if current, err := os.Stat(lock); err == nil && os.SameFile(info, current) {
				_ = os.Remove(lock)
			}
		})
	}, nil
}
