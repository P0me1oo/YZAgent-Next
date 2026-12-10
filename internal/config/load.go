package config

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

func configBaseDir(configPath string) string {
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return "/etc/yz-agent"
	}
	return filepath.Dir(abs)
}

func LoadRoot(path string) (*RootConfig, error) {
	rc := &RootConfig{}

	data, err := privacy.ReadRegularFile(path, 96<<20)
	rc.sourceHash, rc.sourcePath = sha256.Sum256(data), path
	if err == nil {
		if err := yaml.Unmarshal(data, rc); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read config file: %w", err)
	}

	baseDir := configBaseDir(path)
	if rc.IsBindingIdle() {
		rc.Config.setDefaultsFrom(baseDir)
		rc.PrivacyReady = true
		return rc, nil
	}

	if err := rc.openProtected(path, false); err != nil {
		return nil, err
	}
	if len(rc.Instances) > 0 {
		for i := range rc.Instances {
			rc.Instances[i].inheritFrom(&rc.Config)
		}
	}

	rc.applyEnvOverrides()
	rc.resolveEnvRefs()
	for _, c := range privacyItems(rc) {
		if c.Protected != "" && c.PrivacyError == nil {
			b := bootstrapFor(c, path)
			if c.IsMachineMode() && c.Machine.Token == "" {
				c.Machine.Token = b.Credential(path)
			}
			if !c.IsMachineMode() && c.Panel.Token == "" {
				c.Panel.Token = b.Credential(path)
			}
		}
	}

	if err := rc.assignInstanceIDs(); err != nil {
		return nil, err
	}

	rc.setDefaultsFrom(baseDir)

	if err := rc.validateRoot(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return rc, nil
}

func LoadWritableRoot(path string) (*RootConfig, error) {
	data, err := privacy.ReadRegularFile(path, 96<<20)
	if err != nil {
		return nil, err
	}
	return loadWritableRootData(path, data)
}

// LoadBindingEnvelopes reads the local identity and process settings. Rebinding
// a machine does not require the retired panel's file encryption key.
func LoadBindingEnvelopes(path string) (*RootConfig, error) {
	data, err := privacy.ReadRegularFile(path, 96<<20)
	if err != nil {
		return nil, err
	}
	var root RootConfig
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, errors.New("配置格式无效")
	}
	root.sourceHash, root.sourcePath = sha256.Sum256(data), path
	root.bindingEnvelopes = true
	return &root, nil
}

func loadWritableRootData(path string, data []byte) (*RootConfig, error) {
	var root RootConfig
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, errors.New("配置格式无效")
	}
	root.sourceHash, root.sourcePath = sha256.Sum256(data), path
	if err := root.openProtected(path, true); err != nil {
		return nil, err
	}
	return &root, nil
}

// SaveRoot 持配置锁校验并发修改，按实例加密策略单次序列化并原子写盘。
func SaveRoot(path string, root *RootConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	unlock, err := privacy.ConfigLock(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()

	if root.sourcePath != "" {
		current, err := privacy.ReadRegularFile(root.sourcePath, 96<<20)
		if err != nil {
			return err
		}
		if root.sourceHash != sha256.Sum256(current) {
			return errors.New("配置已变化，拒绝覆盖其他修改")
		}
	}

	if root.IsBindingIdle() || root.bindingEnvelopes {
		prepared := sanitizeRootForSave(root)
		encoded, err := yaml.Marshal(&prepared)
		if err != nil {
			return err
		}
		if err := privacy.WriteRaw(path, encoded, 0o600); err != nil {
			return err
		}
		root.sourceHash, root.sourcePath = sha256.Sum256(encoded), path
		return nil
	}

	hasProtected := false
	for _, c := range privacyItems(root) {
		if c.Protected != "" || c.privateState != nil {
			hasProtected = true
			break
		}
	}
	if !hasProtected {
		prepared := sanitizeRootForSave(root)
		encoded, err := yaml.Marshal(&prepared)
		if err != nil {
			return err
		}
		if err := privacy.WriteFile(path, encoded, 0o600); err != nil {
			return err
		}
		root.sourceHash, root.sourcePath = sha256.Sum256(encoded), path
		return nil
	}

	working := *root
	if len(root.Instances) > 0 {
		working.Instances = append([]Config(nil), root.Instances...)
	}
	credentialPath := path
	if root.sourcePath != "" {
		credentialPath = root.sourcePath
	}
	states := resolvePrivacy(ctx, credentialPath, &working)
	for _, c := range privacyItems(&working) {
		if c.PrivacyError != nil {
			return c.PrivacyError
		}
	}
	// 清空旧密文使修改后的实例配置重新序列化并加密。
	for _, c := range privacyItems(&working) {
		c.Protected = ""
	}
	encoded, err := marshalProtectedRoot(&working, states)
	if err != nil {
		return err
	}
	if err := privacy.WriteRaw(path, encoded, 0o600); err != nil {
		return err
	}
	root.sourceHash, root.sourcePath = sha256.Sum256(encoded), path
	return nil
}

func sanitizeRootForSave(root *RootConfig) RootConfig {
	out := *root
	out.Config = sanitizeConfigForSave(root.Config)
	if len(root.Instances) > 0 {
		out.Instances = make([]Config, len(root.Instances))
		for i := range root.Instances {
			out.Instances[i] = sanitizeConfigForSave(root.Instances[i])
		}
	} else {
		out.Instances = nil
	}
	return out
}

func sanitizeConfigForSave(c Config) Config {
	if c.Panel.TokenEnv != "" {
		c.Panel.Token = ""
	}
	if c.Machine != nil {
		m := *c.Machine
		if m.TokenEnv != "" {
			m.Token = ""
		}
		c.Machine = &m
	}
	if len(c.Kernel.CustomOutbound) == 0 {
		c.Kernel.CustomOutbound = nil
	}
	if len(c.Kernel.CustomRoute) == 0 {
		c.Kernel.CustomRoute = nil
	}
	if len(c.Cert.DNSEnv) == 0 {
		c.Cert.DNSEnv = nil
	}
	if len(c.TimeSync.Servers) == 0 {
		c.TimeSync.Servers = nil
	}
	return c
}

func InitLogger(cfg LogConfig) {
	var minLevel slog.Level
	switch cfg.Level {
	case "debug":
		minLevel = slog.LevelDebug
	case "warn":
		minLevel = slog.LevelWarn
	case "error":
		minLevel = slog.LevelError
	default:
		minLevel = slog.LevelInfo
	}

	var w io.Writer
	useColor := false
	switch cfg.Output {
	case "stdout", "":
		w = os.Stdout
		useColor = term.IsTerminal(int(os.Stdout.Fd()))
	case "stderr":
		w = os.Stderr
		useColor = term.IsTerminal(int(os.Stderr.Fd()))
	default:
		dir := filepath.Dir(cfg.Output)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			if !nlog.LogsDisabled() {
				fmt.Fprintf(os.Stderr, "failed to create log dir, falling back to stdout: %v\n", err)
			}
			w = os.Stdout
			useColor = term.IsTerminal(int(os.Stdout.Fd()))
		} else {
			f, err := os.OpenFile(cfg.Output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				if !nlog.LogsDisabled() {
					fmt.Fprintf(os.Stderr, "failed to open log file, falling back to stdout: %v\n", err)
				}
				w = os.Stdout
				useColor = term.IsTerminal(int(os.Stdout.Fd()))
			} else {
				w = f
				useColor = false
			}
		}
	}

	nlog.Init(w, minLevel, useColor)
	slog.SetDefault(slog.New(slog.DiscardHandler))
}
