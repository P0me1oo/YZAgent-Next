package agentcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/config"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
	"gopkg.in/yaml.v3"
)

func TestConfigRewritePreservesBindingFieldsAndIsolatesNewBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	credential := rand.Text()
	input := fmt.Sprintf(`id: old-custom-id
panel:
  url: https://old.example
machine:
  machine_id: 12
  token: %q
cert:
  cert_mode: file
  cert_file: /local/node.pem
  key_file: /local/node.key
kernel:
  custom_config: /local/node.json
`, credential)
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := config.LoadWritableRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	instances := promoteRootToInstances(root)
	oldID, err := instances[0].AutoInstanceID()
	if err != nil {
		t.Fatal(err)
	}
	instances[0].InstanceID = oldID
	instances = append(instances, config.Config{
		Panel:   config.PanelConfig{URL: "https://new.example"},
		Machine: &config.MachineConfig{MachineID: 12},
	})
	root.Instances = instances
	if err := config.SaveRoot(path, root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved config.RootConfig
	if err := yaml.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Instances) != 2 ||
		saved.Instances[0].Machine.Token != credential ||
		saved.Instances[0].Cert.CertFile == "" ||
		saved.Instances[0].Kernel.CustomConfig == "" ||
		saved.Instances[1].Machine.Token != "" ||
		saved.Cert.CertFile != "" ||
		saved.Kernel.CustomConfig != "" {
		t.Fatal("绑定转换没有保留或隔离旧实例的凭据、证书及核心设置")
	}
}

func TestPrivateInstallPreservesEncryptedSettings(t *testing.T) {
	dir := t.TempDir()
	token, secret := rand.Text(), rand.Text()
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	sum := sha256.Sum256(raw)
	key := privacy.Key{ID: hex.EncodeToString(sum[:16]), Value: base64.StdEncoding.EncodeToString(raw)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": 1, "revision": 1, "enabled": true, "keys": []privacy.Key{key}}})
	}))
	defer server.Close()
	path := filepath.Join(dir, "config.yml")
	cfgDir := filepath.ToSlash(filepath.Join(dir, "instances", "test"))
	input := fmt.Sprintf("panel:\n  url: %q\nmachine:\n  machine_id: 7\n  token_env: PRIVATE_INSTALL_AUTH\nkernel:\n  type: singbox\n  config_dir: %q\ncert:\n  cert_mode: selfsigned\n  dns_env:\n    PRIVATE_SETTING: %q\n", server.URL, cfgDir, secret)
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.env"), []byte("PRIVATE_INSTALL_AUTH="+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PRIVATE_INSTALL_AUTH", token)
	root, err := config.LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.PreparePrivacy(context.Background(), path, root); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "stage", "config.yml")
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runConfigInit([]string{
		"--mode", "machine", "--panel-url", server.URL, "--machine-id", "7",
		"--token", token, "--config", path, "--output", output,
		"--credentials-in", filepath.Join(dir, "credentials.env"),
		"--credentials-out", filepath.Join(filepath.Dir(output), "credentials.env"),
	}); err != nil {
		t.Fatal(err)
	}
	staged, _ := os.ReadFile(output)
	if bytes.Contains(staged, []byte(secret)) || !bytes.Contains(staged, []byte("protected:")) {
		t.Fatal("升级产生明文私密配置")
	}
	updated, err := config.LoadWritableRoot(output)
	if err != nil || updated.Instances[0].Cert.DNSEnv["PRIVATE_SETTING"] != secret {
		t.Fatalf("升级丢失证书设置: %v", err)
	}
}
