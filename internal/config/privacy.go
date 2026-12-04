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

	"github.com/P0me1oo/YZ-Agent/internal/binding"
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
	b := privacy.Bootstrap{URL: c.Panel.URL, NodeID: c.Panel.NodeID, TokenEnv: c.Panel.TokenEnv,
		HTTPConfirmedURL: c.Panel.HTTPConfirmedURL,
		CredentialsFile:  filepath.Join(filepath.Dir(path), "credentials.env")}
	if !c.IsMachineMode() && c.Panel.NodeID == 0 && len(c.Nodes) > 0 {
		b.NodeID = c.Nodes[0].NodeID
	}
	if c.PrivacyNodeID > 0 {
		b.NodeID = c.PrivacyNodeID
	}
	token := c.Panel.Token
	if c.IsMachineMode() {
		b.MachineID, b.NodeID, b.TokenEnv = c.Machine.MachineID, 0, c.Machine.TokenEnv
		token = c.Machine.Token
	} else if c.Panel.MachineID > 0 {
		b.MachineID = c.Panel.MachineID
	}
	// 仅供内存中的凭据更新使用；公开配置仍只保存环境变量引用。
	b.Token = token
	return b
}

// 兼容恢复用的整文件密文；日常配置按实例保存。
func ReadConfigData(path string) ([]byte, error) {
	data, err := privacy.ReadRegularFile(path, 96<<20)
	if err != nil || !privacy.IsEncrypted(data) {
		return data, err
	}
	header, err := privacy.BootstrapData(data)
	var b privacy.Bootstrap
	if err != nil || json.Unmarshal(header, &b) != nil || b.URL == "" {
		return nil, errors.New("加密配置缺少启动信息")
	}
	return openInstance(path, data, &b)
}

func (rc *RootConfig) openProtected(path string, strict bool) error {
	for _, c := range privacyItems(rc) {
		if c.Protected != "" {
			bootstrap := bootstrapFor(c, path)
			plain, err := openInstance(path, []byte(c.Protected), &bootstrap)
			if err != nil && !c.IsMachineMode() {
				for _, node := range c.Nodes {
					candidate := bootstrap
					candidate.NodeID = node.NodeID
					if recovered, recoverErr := openInstance(path, []byte(c.Protected), &candidate); recoverErr == nil {
						plain, err = recovered, nil
						c.PrivacyNodeID = node.NodeID
						break
					}
				}
			}
			if err != nil {
				if strict {
					return err
				}
				c.PrivacyError = err
				continue
			}
			var inner RootConfig
			if err := yaml.Unmarshal(plain, &inner); err != nil {
				if strict {
					return errors.New("加密配置内容无效")
				}
				c.PrivacyError = errors.New("加密配置内容无效")
				continue
			}
			value := inner.Config
			if len(inner.Instances) == 1 {
				value = inner.Instances[0]
				value.inheritFrom(&inner.Config)
			}
			if len(inner.Instances) > 1 || value.Protected != "" {
				if strict {
					return errors.New("加密配置实例结构无效")
				}
				c.PrivacyError = errors.New("加密配置实例结构无效")
				continue
			}
			value.PrivacyNodeID = c.PrivacyNodeID
			bound := bootstrapFor(&value, path)
			expected := bootstrapFor(c, path)
			if privacy.NormalizePanelURL(bound.URL) == "" || privacy.NormalizePanelURL(bound.URL) != privacy.NormalizePanelURL(expected.URL) ||
				bound.MachineID != expected.MachineID || bound.NodeID != expected.NodeID || value.IsMachineMode() != c.IsMachineMode() ||
				value.Panel.NodeID != c.Panel.NodeID {
				c.PrivacyError = errors.New("加密配置身份不匹配")
				if strict {
					return c.PrivacyError
				}
				continue
			}
			value.Panel.URL = c.Panel.URL
			value.Panel.HTTPConfirmedURL = c.Panel.HTTPConfirmedURL
			value.Panel.TokenEnv = c.Panel.TokenEnv
			value.Panel.Token = c.Panel.Token
			// Forwarding exceptions are local policy. The readable local override
			// must win over an older encrypted copy, including an explicit removal.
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
			value.Protected, value.privateSource = c.Protected, plain
			*c = value
		}
		if c.PrivacyDefaults != nil {
			if c.PrivacyDefaults.PrivacyDefaults != nil {
				return errors.New("配置默认值不能递归嵌套")
			}
			c.inheritFrom(c.PrivacyDefaults)
		}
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

func LoadWritableRoot(path string) (*RootConfig, error) {
	data, err := ReadConfigData(path)
	if err != nil {
		return nil, err
	}
	return loadWritableRootData(path, data)
}

func loadWritableRootData(path string, data []byte) (*RootConfig, error) {
	var root RootConfig
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, errors.New("配置格式无效")
	}
	root.sourceHash, root.sourcePath = sha256.Sum256(data), path
	if raw, err := privacy.ReadRegularFile(path, 96<<20); err == nil {
		root.wrapped = privacy.IsEncrypted(raw)
	}
	if err := root.openProtected(path, true); err != nil {
		return nil, err
	}
	return &root, nil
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
		state, enabled, b, err := fetchInstancePrivacy(ctx, c, path, b)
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
		// Block plaintext logging before migration; ordinary output resumes only after success.
		if enabled {
			c.RegisterRuntimeLogs()
		}
		if !enabled {
			if state == nil && (c.Protected != "" || root.wrapped) {
				c.PrivacyError = errors.New("面板没有提供已有加密数据的密钥")
			}
			if state == nil || c.Protected == "" && c.privateState == nil && !root.wrapped {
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
			if i == j || protected && privacy.StateKey(a.state) == privacy.StateKey(b.state) {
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
	paths := []string{c.Kernel.ConfigDir, c.Cert.CertDir}
	if len(c.Nodes) > 0 {
		for _, node := range c.ExpandNodes() {
			paths = append(paths, node.Kernel.ConfigDir, node.Cert.CertDir)
		}
	}
	return paths
}

func fetchInstancePrivacy(ctx context.Context, c *Config, path string, b privacy.Bootstrap) (*privacy.State, bool, privacy.Bootstrap, error) {
	candidates := []privacy.Bootstrap{b}
	if !c.IsMachineMode() {
		for _, node := range c.Nodes {
			if node.NodeID != b.NodeID {
				next := b
				next.NodeID = node.NodeID
				candidates = append(candidates, next)
			}
		}
	}
	var last error
	answered := false
	var recovery *privacy.State
	recoveryOwner := b
	for _, candidate := range candidates {
		state, enabled, err := privacy.Fetch(ctx, candidate, path, nil)
		if err != nil {
			last = err
			continue
		}
		answered = true
		if state != nil {
			recovery, recoveryOwner = state, candidate
		}
		if enabled {
			if len(c.Nodes) > 0 {
				c.PrivacyNodeID = candidate.NodeID
			}
			return state, true, candidate, nil
		}
	}
	if answered {
		return recovery, false, recoveryOwner, nil
	}
	return nil, false, b, last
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
	if len(c.Nodes) > 0 {
		for _, node := range c.ExpandNodes() {
			BindPrivacy(node)
			if node.PrivacyError != nil {
				c.PrivacyError = node.PrivacyError
			}
		}
	}
}

func within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func publicInstance(c *Config) map[string]any {
	panel := map[string]any{"url": c.Panel.URL}
	if c.Panel.HTTPConfirmedURL != "" {
		panel["http_confirmed_url"] = c.Panel.HTTPConfirmedURL
	}
	if c.Panel.TokenEnv != "" {
		panel["token_env"] = c.Panel.TokenEnv
	} else if !c.IsMachineMode() {
		panel["token"] = c.Panel.Token
	}
	if c.Panel.NodeID > 0 {
		panel["node_id"] = c.Panel.NodeID
	}
	if c.Panel.NodeType != "" {
		panel["node_type"] = c.Panel.NodeType
	}
	out := map[string]any{"id": c.InstanceID, "privacy_node_id": c.PrivacyNodeID, "panel": panel, "kernel": map[string]any{"type": c.Kernel.Type, "config_dir": c.Kernel.ConfigDir},
		"health_port": c.HealthPort, "firewall": c.Firewall, "forwarding": c.Forwarding, "time_sync": c.TimeSync, "runtime": c.Runtime, "log": c.Log}
	if c.IsMachineMode() {
		machine := map[string]any{"machine_id": c.Machine.MachineID}
		if c.Machine.TokenEnv != "" {
			machine["token_env"] = c.Machine.TokenEnv
		} else {
			machine["token"] = c.Machine.Token
		}
		out["machine"] = machine
	}
	if len(c.Nodes) > 0 {
		nodes := make([]map[string]any, 0, len(c.Nodes))
		for _, node := range c.Nodes {
			nodes = append(nodes, map[string]any{"node_id": node.NodeID, "node_type": node.NodeType})
		}
		out["nodes"] = nodes
	}
	return out
}

// 原始全局默认值及扩展字段随实例保存，不丢弃未识别的配置。
func encodePrivateRoot(data []byte, root *RootConfig, states map[int]privateInstance) ([]byte, error) {
	if len(states) == 0 {
		return data, nil
	}
	var original map[string]any
	if err := yaml.Unmarshal(data, &original); err != nil {
		return nil, err
	}
	var entries []any
	if values, ok := original["instances"].([]any); ok {
		entries = values
		delete(original, "instances")
	} else {
		entries = []any{original}
		original = map[string]any{}
	}
	items := privacyItems(root)
	if len(items) != len(entries) {
		return nil, errors.New("配置实例数量变化，请重新加载")
	}
	for i, value := range entries {
		entry, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("配置实例格式无效")
		}
		state, enabled := states[i]
		if !enabled || items[i].PrivacyError != nil {
			if len(original) > 0 {
				entry["privacy_defaults"] = original
			}
			continue
		}
		if !state.enabled {
			restored, err := restorePrivateEntry(entry, items[i], state.state)
			if err != nil {
				return nil, err
			}
			entries[i] = mergeFields(original, restored)
			continue
		}
		inner := map[string]any{}
		for key, value := range original {
			inner[key] = value
		}
		inner["instances"] = []any{entry}
		if len(items[i].privateSource) > 0 && items[i].Protected == "" {
			var saved map[string]any
			if err := yaml.Unmarshal(items[i].privateSource, &saved); err != nil {
				return nil, errors.New("原加密配置内容无效")
			}
			previous := saved
			if values, ok := saved["instances"].([]any); ok && len(values) == 1 {
				previous, _ = values[0].(map[string]any)
			}
			delete(previous, "protected")
			delete(previous, "privacy_defaults")
			saved["instances"] = []any{mergeFields(previous, entry)}
			inner = mergeFields(saved, inner)
			inner["instances"] = saved["instances"]
		}
		plain, err := yaml.Marshal(inner)
		if err != nil {
			return nil, err
		}
		existing, _ := entry["protected"].(string)
		if existing != "" {
			plain, err = state.state.Open([]byte(existing))
			if err != nil {
				return nil, err
			}
		}
		sealed, err := state.state.Seal(plain, nil)
		if err != nil {
			return nil, err
		}
		if existing != "" && privacy.CurrentKey(existing) == privacy.StateKey(state.state) {
			sealed = []byte(existing)
		}
		outer := publicInstance(items[i])
		if id, ok := entry["id"].(string); ok && id != "" {
			outer["id"] = id
		}
		outer["protected"] = string(sealed)
		entries[i] = outer
	}
	return yaml.Marshal(map[string]any{"instances": entries})
}

// 把单个实例的密文及其默认值还原，保留扩展字段和公开启动信息。
func restorePrivateEntry(entry map[string]any, c *Config, state *privacy.State) (map[string]any, error) {
	plain := c.privateSource
	if encrypted, _ := entry["protected"].(string); encrypted != "" {
		var err error
		plain, err = state.Open([]byte(encrypted))
		if err != nil {
			return nil, err
		}
	}
	if len(plain) == 0 {
		return entry, nil
	}
	var saved map[string]any
	if err := yaml.Unmarshal(plain, &saved); err != nil {
		return nil, errors.New("原加密配置内容无效")
	}
	previous := saved
	if values, ok := saved["instances"].([]any); ok && len(values) == 1 {
		previous, _ = values[0].(map[string]any)
		delete(saved, "instances")
		previous = mergeFields(saved, previous)
	}
	outer := mergeFields(nil, entry)
	delete(outer, "protected")
	delete(outer, "privacy_defaults")
	previous = mergeFields(previous, outer)
	delete(previous, "protected")
	if defaults, ok := previous["privacy_defaults"].(map[string]any); ok {
		delete(previous, "privacy_defaults")
		previous = mergeFields(defaults, previous)
	}
	// 本地撤回的 HTTP 授权不能在关闭文件加密时被旧密文恢复。
	if panel, ok := previous["panel"].(map[string]any); ok {
		delete(panel, "http_confirmed_url")
		if c.Panel.HTTPConfirmedURL != "" {
			panel["http_confirmed_url"] = c.Panel.HTTPConfirmedURL
		}
	}
	return previous, nil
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
	data, err := ReadConfigData(path)
	if err != nil {
		return err
	}
	if root.sourcePath == path && root.sourceHash != sha256.Sum256(data) {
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
	encoded, err := encodePrivateRoot(data, root, states)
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
			items[i].Protected, items[i].privateSource, items[i].PrivacyDefaults = "", nil, nil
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
			if c.PrivacyDefaults != nil {
				c.inheritFrom(c.PrivacyDefaults)
			}
			c.inheritFrom(&root.Config)
			b := bootstrapFor(c, path)
			if b.URL == state.bootstrap.URL && b.MachineID == state.bootstrap.MachineID && b.NodeID == state.bootstrap.NodeID && b.Credential(path) != "" {
				matched[i] = privateInstance{state.state, b, state.enabled}
			}
		}
		// 不改写无法确认所属身份、无法自动恢复的历史备份。
		if len(matched) == 0 {
			return nil
		}
		encoded, err := encodePrivateRoot(data, &root, matched)
		if err != nil {
			return err
		}
		if bytes.Equal(encoded, data) {
			return nil
		}
		return privacy.WriteRaw(path, encoded, 0o600)
	})
}

// 安装记录保留版本和实例摘要，不重复保存连接入口。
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

func WriteRootData(path string, data []byte, root *RootConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	unlock, err := privacy.ConfigLock(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	if root.sourcePath != "" {
		current, err := ReadConfigData(root.sourcePath)
		if err != nil {
			return err
		}
		if root.sourceHash != sha256.Sum256(current) {
			return errors.New("配置已变化，拒绝覆盖其他修改")
		}
		data, err = preserveConfigFields(current, data)
		if err != nil {
			return err
		}
	}
	if root.ExportLegacy || root.IsBindingIdle() {
		return privacy.WriteRaw(path, data, 0o600)
	}
	protected := root.wrapped
	for _, c := range privacyItems(root) {
		protected = protected || c.Protected != ""
	}
	if !protected {
		return privacy.WriteFile(path, data, 0o600)
	}
	credentialPath := path
	if root.sourcePath != "" {
		credentialPath = root.sourcePath
	}
	states := resolvePrivacy(ctx, credentialPath, root)
	for _, c := range privacyItems(root) {
		if c.PrivacyError != nil {
			return c.PrivacyError
		}
	}
	copyRoot := *root
	copyRoot.Instances = append([]Config(nil), root.Instances...)
	copyRoot.Config.Protected = ""
	for i := range copyRoot.Instances {
		copyRoot.Instances[i].Protected = ""
	}
	encoded, err := encodePrivateRoot(data, &copyRoot, states)
	if err != nil {
		return err
	}
	if err := privacy.WriteRaw(path, encoded, 0o600); err != nil {
		return err
	}
	root.sourceHash, root.sourcePath = sha256.Sum256(encoded), path
	return nil
}

func preserveConfigFields(before, after []byte) ([]byte, error) {
	var original, updated map[string]any
	if err := yaml.Unmarshal(before, &original); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(after, &updated); err != nil {
		return nil, err
	}
	oldEntries, multi := original["instances"].([]any)
	if !multi {
		oldEntries = []any{original}
	}
	keyOf := func(entry map[string]any) string {
		data, err := yaml.Marshal(entry)
		if err != nil {
			return ""
		}
		var cfg Config
		if yaml.Unmarshal(data, &cfg) != nil {
			return ""
		}
		if cfg.Panel.URL == "" && !cfg.IsStandalone() {
			return ""
		}
		id, _ := cfg.AutoInstanceID()
		return id
	}
	retained := make(map[string]map[string]any)
	for _, value := range oldEntries {
		entry, _ := value.(map[string]any)
		if id := keyOf(entry); id != "" && entry["protected"] == nil {
			retained[id] = entry
		}
	}
	if entries, ok := updated["instances"].([]any); ok {
		for i, value := range entries {
			entry, _ := value.(map[string]any)
			merged := mergeFields(retained[keyOf(entry)], entry)
			for _, key := range []string{"panel", "machine"} {
				if fields, ok := merged[key].(map[string]any); ok && fields["token_env"] != nil {
					delete(fields, "token")
				}
			}
			entries[i] = merged
		}
	}
	defaults := mergeFields(nil, original)
	for _, key := range []string{"instances", "binding_idle", "id", "panel", "machine", "nodes", "standalone", "protected", "privacy_defaults", "privacy_node_id"} {
		delete(defaults, key)
	}
	if !multi && keyOf(original) != "" {
		// A single instance's fields are carried into its matching entry above.
		// Only process-wide fields remain defaults when converting the layout.
		for key := range defaults {
			switch key {
			case "health_port", "runtime", "time_sync", "firewall":
			default:
				delete(defaults, key)
			}
		}
	}
	return yaml.Marshal(mergeFields(defaults, updated))
}

// An unavailable machine can still confirm deletion using its public identity.
// File/lock failures and node-only startup errors retain their normal handling.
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

// 策略变化或面板恢复后自动重试；已运行的实例不因一次领取失败被停止。
func WatchPrivacy(ctx context.Context, path string, initial *RootConfig, ready func(*RootConfig)) {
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
		if len(failedMachines) > 0 {
			// These instances have no runtime control heartbeat until protection recovers.
			changed, _ := pruneDeletedMachines(ctx, path, func(panel string, id int, token string) bool {
				for _, b := range failedMachines {
					if b.URL == panel && b.MachineID == id && b.Credential(path) == token {
						deleted, _ := binding.Deleted(ctx, panel, id, token)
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
