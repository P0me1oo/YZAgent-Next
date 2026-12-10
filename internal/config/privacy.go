package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"gopkg.in/yaml.v3"
)

func privacyItems(root *RootConfig) []*Config {
	if len(root.Instances) == 0 {
		return []*Config{&root.Config}
	}
	items := make([]*Config, 0, len(root.Instances))
	for i := range root.Instances {
		items = append(items, &root.Instances[i])
	}
	return items
}

func bootstrapFor(c *Config, path string) privacy.Bootstrap {
	b := privacy.Bootstrap{
		URL:              c.Panel.URL,
		NodeID:           c.Panel.NodeID,
		TokenEnv:         c.Panel.TokenEnv,
		HTTPConfirmedURL: c.Panel.HTTPConfirmedURL,
		CredentialsFile:  filepath.Join(filepath.Dir(path), "credentials.env"),
	}
	token := c.Panel.Token
	if c.IsMachineMode() {
		b.MachineID, b.NodeID, b.TokenEnv = c.Machine.MachineID, 0, c.Machine.TokenEnv
		token = c.Machine.Token
	} else if c.Panel.MachineID > 0 {
		b.MachineID = c.Panel.MachineID
	}
	b.Token = token
	return b
}

func hasCipherConfig(data []byte) bool {
	if privacy.IsEncrypted(data) {
		return true
	}
	var root RootConfig
	if yaml.Unmarshal(data, &root) != nil {
		return false
	}
	for _, c := range privacyItems(&root) {
		if strings.HasPrefix(c.Protected, privacy.Magic) {
			return true
		}
	}
	return false
}

func (rc *RootConfig) openProtected(path string, strict bool) error {
	for _, c := range privacyItems(rc) {
		if c.Protected == "" {
			continue
		}
		if len(rc.Instances) > 0 {
			c.inheritFrom(&rc.Config)
		}
		bootstrap := bootstrapFor(c, path)
		plain, err := openInstance(path, []byte(c.Protected), &bootstrap)
		if err != nil {
			if strict {
				return err
			}
			c.PrivacyError = err
			continue
		}
		var value Config
		if err := yaml.Unmarshal(plain, &value); err != nil {
			if strict {
				return errors.New("加密配置内容无效")
			}
			c.PrivacyError = errors.New("加密配置内容无效")
			continue
		}
		if value.Protected != "" {
			if strict {
				return errors.New("加密配置实例结构无效")
			}
			c.PrivacyError = errors.New("加密配置实例结构无效")
			continue
		}
		bound := bootstrapFor(&value, path)
		expected := bootstrapFor(c, path)
		if privacy.NormalizePanelURL(bound.URL) == "" ||
			privacy.NormalizePanelURL(bound.URL) != privacy.NormalizePanelURL(expected.URL) ||
			bound.MachineID != expected.MachineID ||
			value.IsMachineMode() != c.IsMachineMode() {
			c.PrivacyError = errors.New("加密配置身份不匹配")
			if strict {
				return c.PrivacyError
			}
			continue
		}
		if c.InstanceID != "" {
			value.InstanceID = c.InstanceID
		}
		value.Panel.URL = c.Panel.URL
		value.Panel.HTTPConfirmedURL = c.Panel.HTTPConfirmedURL
		value.Panel.TokenEnv = c.Panel.TokenEnv
		value.Panel.Token = c.Panel.Token
		if c.Kernel.Type != "" {
			value.Kernel.Type = c.Kernel.Type
		}
		value.HealthPort = c.HealthPort
		if c.Runtime.GoMemLimit != "" {
			value.Runtime.GoMemLimit = c.Runtime.GoMemLimit
		}
		if c.Runtime.GoGCPercent != 0 {
			value.Runtime.GoGCPercent = c.Runtime.GoGCPercent
		}
		value.Forwarding = c.Forwarding
		if c.Machine != nil && value.Machine != nil {
			if c.Machine.MachineID != value.Machine.MachineID {
				if strict {
					return errors.New("加密配置机器身份不匹配")
				}
				c.PrivacyError = errors.New("加密配置机器身份不匹配")
				continue
			}
			value.Machine.TokenEnv = c.Machine.TokenEnv
			value.Machine.Token = c.Machine.Token
		}
		value.Protected = c.Protected
		*c = value
	}
	return nil
}

func openInstance(path string, data []byte, owner *privacy.Bootstrap) ([]byte, error) {
	if !privacy.IsEncrypted(data) {
		return nil, errors.New("实例保护内容不是加密配置")
	}
	var b privacy.Bootstrap
	if owner != nil {
		b = *owner
	} else {
		header, err := privacy.BootstrapData(data)
		if err != nil || json.Unmarshal(header, &b) != nil {
			return nil, errors.New("加密配置启动信息无效")
		}
	}
	if b.URL == "" {
		return nil, errors.New("加密配置启动信息无效")
	}
	if state := privacy.CachedAuthenticatedState(b, path); state != nil {
		if plain, err := state.Open(data); err == nil {
			return plain, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	state, _, err := privacy.Fetch(ctx, b, path, nil)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, errors.New("面板不再提供该配置的解密密钥")
	}
	return state.Open(data)
}

type privateInstance struct {
	state     *privacy.State
	bootstrap privacy.Bootstrap
	enabled   bool
}

func resolvePrivacy(ctx context.Context, path string, root *RootConfig) map[int]privateInstance {
	result := map[int]privateInstance{}
	for i, c := range privacyItems(root) {
		if c.IsStandalone() || c.PrivacyError != nil {
			continue
		}
		b := bootstrapFor(c, path)
		state, enabled, err := privacy.Fetch(ctx, b, path, nil)
		if errors.Is(err, privacy.ErrPanelUnavailable) && c.Protected != "" {
			if cached := privacy.CachedAuthenticatedState(b, path); cached != nil {
				if plain, openErr := cached.Open([]byte(c.Protected)); openErr == nil {
					clear(plain)
					state, enabled, err = cached, true, nil
				}
			}
		}
		if err != nil {
			c.PrivacyError = err
			continue
		}
		policy := privacy.CurrentPolicy(b, path)
		privacy.RecordReport(b, path, privacy.Report{Revision: policy.Revision, Phase: "applying"})
		c.logState = state
		c.logPrivate = enabled
		c.logPolicyKnown = true
		if enabled {
			c.RegisterRuntimeLogs()
		}
		if !enabled {
			if state == nil && c.Protected != "" {
				c.PrivacyError = errors.New("面板没有提供已有加密数据的密钥")
			}
			if state == nil || (c.Protected == "" && c.privateState == nil) {
				continue
			}
		}
		result[i] = privateInstance{state, b, enabled}
		if enabled {
			c.privateState, c.privateOwner = state, path
		}
	}
	items := privacyItems(root)
	for i, a := range result {
		for j := range items {
			b, protected := result[j]
			if i == j || (protected && privacy.StateKey(a.state) == privacy.StateKey(b.state)) {
				continue
			}
			for _, left := range privateScopes(items[i]) {
				for _, right := range privateScopes(items[j]) {
					if left != "" && right != "" && (within(left, right) || within(right, left)) {
						items[i].PrivacyError = errors.New("不同机器不能共用同一个加密数据目录")
						items[j].PrivacyError = items[i].PrivacyError
					}
				}
			}
		}
	}
	for i := range result {
		if items[i].PrivacyError == nil {
			if result[i].enabled {
				privacy.EnableProtection(result[i].state)
				BindPrivacy(items[i])
			} else {
				items[i].PrivacyError = privacy.RestoreScopes(ctx, privateScopes(items[i]), result[i].state)
				if items[i].PrivacyError == nil {
					items[i].privateState = nil
				}
			}
		}
	}
	return result
}

func privateScopes(c *Config) []string {
	return []string{c.Kernel.ConfigDir, c.Cert.CertDir}
}

func BindPrivacy(c *Config) {
	if c.privateState == nil || c.PrivacyError != nil {
		return
	}
	if c.Kernel.ConfigDir != "" {
		if err := privacy.BindOwner(c.privateOwner, c.Kernel.ConfigDir, c.privateState, nil, true); err != nil {
			c.PrivacyError = err
		}
	}
	if c.Cert.CertDir != "" {
		if err := privacy.BindOwner(c.privateOwner, c.Cert.CertDir, c.privateState, nil, true); err != nil {
			c.PrivacyError = err
		}
	}
	if c.PrivacyError == nil {
		c.PrivacyError = migrateInstance(c, c.privateState)
	}
}

func within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func sealInstanceConfig(diskCfg, resolvedCfg *Config, state *privacy.State) (Config, error) {
	var sealed string
	if diskCfg.Protected != "" && privacy.CurrentKey(diskCfg.Protected) == privacy.StateKey(state) {
		plain, err := state.Open([]byte(diskCfg.Protected))
		if err != nil {
			return Config{}, err
		}
		clear(plain)
		sealed = diskCfg.Protected
	} else {
		plainCfg := sanitizeConfigForSave(*diskCfg)
		plainCfg.Protected = ""
		plainBytes, err := yaml.Marshal(&plainCfg)
		if err != nil {
			return Config{}, err
		}
		sealedBytes, err := state.Seal(plainBytes, nil)
		if err != nil {
			return Config{}, err
		}
		sealed = string(sealedBytes)
	}

	instanceID := diskCfg.InstanceID
	if instanceID == "" && resolvedCfg != nil {
		instanceID = resolvedCfg.InstanceID
	}
	if instanceID == "" {
		instanceID, _ = diskCfg.AutoInstanceID()
	}
	kernelType := diskCfg.Kernel.Type
	if kernelType == "" && resolvedCfg != nil {
		kernelType = resolvedCfg.Kernel.Type
	}
	configDir := diskCfg.Kernel.ConfigDir
	if configDir == "" && resolvedCfg != nil {
		configDir = resolvedCfg.Kernel.ConfigDir
	}

	outer := Config{
		InstanceID: instanceID,
		Protected:  sealed,
		Panel: PanelConfig{
			URL:              diskCfg.Panel.URL,
			HTTPConfirmedURL: diskCfg.Panel.HTTPConfirmedURL,
			TokenEnv:         diskCfg.Panel.TokenEnv,
		},
		Kernel: KernelConfig{
			Type:      kernelType,
			ConfigDir: configDir,
		},
		HealthPort: diskCfg.HealthPort,
		Firewall:   diskCfg.Firewall,
		Forwarding: diskCfg.Forwarding,
		TimeSync:   diskCfg.TimeSync,
		Runtime:    diskCfg.Runtime,
		Log:        diskCfg.Log,
	}
	if outer.Panel.TokenEnv == "" && !diskCfg.IsMachineMode() {
		outer.Panel.Token = diskCfg.Panel.Token
	}
	if diskCfg.IsMachineMode() {
		m := &MachineConfig{
			MachineID: diskCfg.Machine.MachineID,
			TokenEnv:  diskCfg.Machine.TokenEnv,
		}
		if m.TokenEnv == "" {
			m.Token = diskCfg.Machine.Token
		}
		outer.Machine = m
	}
	return sanitizeConfigForSave(outer), nil
}

func sharedRootDefaults(root *RootConfig) Config {
	if len(root.Instances) == 0 {
		return Config{}
	}
	if root.Config.Panel.URL != "" || root.Config.Machine != nil || root.Config.IsStandalone() {
		return Config{
			HealthPort: root.HealthPort,
			Runtime:    root.Runtime,
			TimeSync:   root.TimeSync,
			Firewall:   root.Firewall,
			Forwarding: root.Forwarding,
		}
	}
	return sanitizeConfigForSave(root.Config)
}

func marshalProtectedRoot(root *RootConfig, states map[int]privateInstance) ([]byte, error) {
	items := privacyItems(root)
	out := RootConfig{
		Config:    sharedRootDefaults(root),
		Instances: make([]Config, len(items)),
	}
	for i, item := range items {
		cfg := *item
		if len(root.Instances) > 0 {
			cfg.inheritFrom(&root.Config)
		}
		st, ok := states[i]
		if !ok || item.PrivacyError != nil {
			out.Instances[i] = sanitizeConfigForSave(cfg)
			continue
		}
		if st.enabled {
			sealed, err := sealInstanceConfig(&cfg, item, st.state)
			if err != nil {
				return nil, err
			}
			out.Instances[i] = sealed
			continue
		}
		cfg.Protected = ""
		out.Instances[i] = sanitizeConfigForSave(cfg)
	}
	return yaml.Marshal(&out)
}

func encodeDiskRootWithPrivacy(raw []byte, credentialPath string, resolved *RootConfig, states map[int]privateInstance) ([]byte, error) {
	if len(states) == 0 {
		return raw, nil
	}
	var diskRoot RootConfig
	if err := yaml.Unmarshal(raw, &diskRoot); err != nil {
		return nil, err
	}
	_ = diskRoot.openProtected(credentialPath, false)
	diskItems := privacyItems(&diskRoot)
	resolvedItems := privacyItems(resolved)
	if len(diskItems) != len(resolvedItems) {
		return nil, errors.New("配置实例数量变化，请重新加载")
	}
	out := RootConfig{Config: sharedRootDefaults(&diskRoot), Instances: make([]Config, len(diskItems))}
	for i, diskCfg := range diskItems {
		cfg := *diskCfg
		if len(diskRoot.Instances) > 0 {
			cfg.inheritFrom(&diskRoot.Config)
		}
		st, ok := states[i]
		if !ok || resolvedItems[i].PrivacyError != nil {
			out.Instances[i] = sanitizeConfigForSave(cfg)
			continue
		}
		if st.enabled {
			sealed, err := sealInstanceConfig(&cfg, resolvedItems[i], st.state)
			if err != nil {
				return nil, err
			}
			out.Instances[i] = sealed
			continue
		}
		if diskCfg.PrivacyError != nil {
			return nil, diskCfg.PrivacyError
		}
		cfg.Protected = ""
		out.Instances[i] = sanitizeConfigForSave(cfg)
	}
	return yaml.Marshal(&out)
}

func PreparePrivacy(ctx context.Context, path string, root *RootConfig) (prepareErr error) {
	var unlock func()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	defer func() {
		for _, c := range privacyItems(root) {
			if c.IsStandalone() {
				continue
			}
			b := bootstrapFor(c, path)
			policy := privacy.CurrentPolicy(b, path)
			report := privacy.Report{Revision: policy.Revision, Phase: "disabled"}
			if policy.Enabled {
				report.Phase = "protected"
			}
			if state := c.RuntimeLogState(); state != nil {
				report.KeyID = privacy.StateKey(state)
				report.LogFailures, _ = privacy.LogHealth(state)
			}
			if prepareErr != nil || c.PrivacyError != nil {
				report.Phase, report.Error = "error", "migration_failed"
			} else if c.logPrivate != policy.Enabled {
				report.Phase, report.Error = "error", "policy_unavailable"
			} else {
				c.RegisterRuntimeLogs()
			}
			privacy.RecordReport(b, path, report)
		}
	}()
	if root.IsBindingIdle() {
		root.PrivacyReady = true
		return nil
	}
	var err error
	unlock, err = privacy.ConfigLock(ctx, path)
	if err != nil {
		return err
	}
	before, err := privacy.ReadRegularFile(path, 96<<20)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if root.sourcePath == path && root.sourceHash != sha256.Sum256(before) {
		return errors.New("配置已变化，请重新加载")
	}
	credentialPath := path
	if root.sourcePath != "" {
		credentialPath = root.sourcePath
	}
	states := resolvePrivacy(ctx, credentialPath, root)
	if len(states) == 0 {
		root.PrivacyReady = true
		var firstErr error
		for _, c := range privacyItems(root) {
			if c.PrivacyError == nil {
				return nil
			}
			if firstErr == nil {
				firstErr = c.PrivacyError
			}
		}
		return firstErr
	}
	for i, state := range states {
		if !state.enabled && privacyItems(root)[i].PrivacyError == nil {
			if err := migrateBackups(filepath.Join(filepath.Dir(path), "backups"), state); err != nil {
				privacyItems(root)[i].PrivacyError = errors.New("历史备份恢复未完成，保留原文件，稍后重试")
			}
		}
	}
	encoded, err := encodeDiskRootWithPrivacy(before, credentialPath, root, states)
	if err != nil {
		return err
	}
	items := privacyItems(root)
	if current, err := privacy.ReadRegularFile(path, 96<<20); err != nil || !bytes.Equal(current, before) {
		return errors.New("配置已变化，稍后重新保护")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !bytes.Equal(encoded, before) {
		if err := privacy.WriteRaw(path, encoded, 0o600); err != nil {
			return err
		}
	}
	root.sourceHash, root.sourcePath, root.PrivacyReady = sha256.Sum256(encoded), path, true
	for i, state := range states {
		if !state.enabled && items[i].PrivacyError == nil {
			items[i].Protected = ""
		}
	}
	if err := MinimizeInstallMeta(filepath.Join(filepath.Dir(path), "install-meta.json")); err != nil {
		return err
	}
	for index, state := range states {
		if !state.enabled {
			continue
		}
		if err := migrateBackups(filepath.Join(filepath.Dir(path), "backups"), state); err != nil {
			items[index].PrivacyError = errors.New("历史备份保护未完成，保留原文件，稍后重试")
		}
	}
	return nil
}

func migrateInstance(c *Config, state *privacy.State) error {
	for _, dir := range []string{c.Kernel.ConfigDir, c.Cert.CertDir} {
		if dir == "" {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if managedPrivateFile(c, path) {
				return privacy.MigrateFile(path, state)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func migrateBackups(dir string, state privateInstance) error {
	return filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || entry.Name() != "config.yml" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || privacy.IsEncrypted(data) {
			return err
		}
		if !state.enabled && !hasCipherConfig(data) {
			return nil
		}
		var root RootConfig
		if yaml.Unmarshal(data, &root) != nil {
			return nil
		}
		matched := map[int]privateInstance{}
		for i, c := range privacyItems(&root) {
			c.inheritFrom(&root.Config)
			b := bootstrapFor(c, path)
			if b.URL == state.bootstrap.URL && b.MachineID == state.bootstrap.MachineID && b.Credential(path) != "" {
				matched[i] = privateInstance{state.state, b, state.enabled}
			}
		}
		if len(matched) == 0 {
			return nil
		}
		encoded, err := encodeDiskRootWithPrivacy(data, path, &root, matched)
		if err != nil {
			return err
		}
		if bytes.Equal(encoded, data) {
			return nil
		}
		return privacy.WriteRaw(path, encoded, 0o600)
	})
}

func MinimizeInstallMeta(path string) error {
	data, err := privacy.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var metadata map[string]any
	if err := json.Unmarshal(data, &metadata); err != nil {
		return errors.New("安装记录无效，保留原文件")
	}
	delete(metadata, "panel_url")
	if items, ok := metadata["instances"].([]any); ok {
		for _, item := range items {
			if row, ok := item.(map[string]any); ok {
				delete(row, "panel_url")
			}
		}
	}
	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if bytes.Equal(data, encoded) {
		return nil
	}
	return privacy.WriteRaw(path, encoded, 0o600)
}

func (root *RootConfig) CanRetryMachinePrivacy() bool {
	if !root.PrivacyReady {
		return false
	}
	for _, c := range privacyItems(root) {
		if c.IsMachineMode() && c.PrivacyError != nil {
			return true
		}
	}
	return false
}

func WatchPrivacy(ctx context.Context, path string, initial *RootConfig, check BindingDeletionFunc, ready func(*RootConfig)) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	lastScan := time.Now()
	current := initial
	failed := map[int]bool{}
	failedMachines := []privacy.Bootstrap{}
	for i, c := range privacyItems(initial) {
		failed[i] = c.PrivacyError != nil
		if failed[i] && c.IsMachineMode() {
			failedMachines = append(failedMachines, bootstrapFor(c, path))
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-privacy.Wake():
		}
		if len(failedMachines) > 0 && check != nil {
			changed, _ := pruneDeletedMachines(ctx, path, func(panel string, id int, token string) bool {
				for _, b := range failedMachines {
					if b.URL == panel && b.MachineID == id && b.Credential(path) == token {
						deleted, _ := check(ctx, panel, id, token)
						return deleted
					}
				}
				return false
			})
			if changed {
				if root, err := LoadRoot(path); err == nil {
					ready(root)
					return
				}
			}
		}
		scan := time.Since(lastScan) >= 10*time.Minute
		for _, c := range privacyItems(current) {
			if c.IsStandalone() {
				continue
			}
			b := bootstrapFor(c, path)
			if state := c.RuntimeLogState(); state != nil {
				failures, broken := privacy.LogHealth(state)
				privacy.UpdateLogReport(b, path, failures, broken)
			}
			changed, err := privacy.Check(ctx, b, path)
			scan = scan || changed || err != nil || c.PrivacyError != nil || privacy.NeedsApply(b, path)
		}
		if !scan {
			continue
		}
		root, err := LoadRoot(path)
		if err != nil || ctx.Err() != nil {
			continue
		}
		if err := PreparePrivacy(ctx, path, root); err != nil {
			continue
		}
		current = root
		lastScan = time.Now()
		for i, c := range privacyItems(root) {
			if failed[i] && c.PrivacyError == nil {
				ready(root)
				return
			}
		}
	}
}
