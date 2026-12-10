package config

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/P0me1oo/YZ-Agent/internal/model"
	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

const (
	DefaultRealityMinClientVer    = model.DefaultRealityMinClientVer
	DefaultTimeSyncInterval       = 600
	DefaultTimeSyncTimeout        = 3
	DefaultTimeSyncWarnOffset     = 5
	DefaultTimeSyncErrorOffset    = 15
	DefaultTimeSyncCriticalOffset = 25
)

var DefaultTimeSyncServers = []string{
	"time.cloudflare.com",
	"time.google.com",
	"pool.ntp.org",
}

type RootConfig struct {
	BindingIdle      bool     `yaml:"binding_idle,omitempty"`
	PrivacyReady     bool     `yaml:"-"`
	sourceHash       [32]byte `yaml:"-"`
	sourcePath       string   `yaml:"-"`
	deletedBindings  []deletedBinding
	bindingEnvelopes bool
	Instances        []Config `yaml:"instances,omitempty"`
	Config           `yaml:",inline"`
}

func (rc *RootConfig) EffectiveHealthPort() int {
	if rc.HealthPort == 0 && len(rc.Instances) != 0 {
		return rc.Instances[0].HealthPort
	}
	return rc.HealthPort
}

// IsBindingIdle 仅在显式标记为空闲绑定且不含任何实例定义时进入待机模式。
func (rc *RootConfig) IsBindingIdle() bool {
	return rc.BindingIdle &&
		len(rc.Instances) == 0 &&
		rc.Panel.URL == "" &&
		rc.Machine == nil &&
		rc.Standalone == nil &&
		rc.Protected == ""
}

type Config struct {
	privateOwner   string
	privateState   *privacy.State
	logState       *privacy.State
	logPolicyKnown bool
	logPrivate     bool

	InstanceID   string            `yaml:"id,omitempty"`
	Protected    string            `yaml:"protected,omitempty"`
	PrivacyError error             `yaml:"-"`
	Panel        PanelConfig       `yaml:"panel,omitempty"`
	Machine      *MachineConfig    `yaml:"machine,omitempty"`
	Node         NodeConfig        `yaml:"node,omitempty"`
	Kernel       KernelConfig      `yaml:"kernel,omitempty"`
	Cert         CertConfig        `yaml:"cert,omitempty"`
	Log          LogConfig         `yaml:"log,omitempty"`
	Runtime      RuntimeConfig     `yaml:"runtime,omitempty"`
	WS           WSConfig          `yaml:"ws,omitempty"`
	TimeSync     TimeSyncConfig    `yaml:"time_sync,omitempty"`
	Firewall     FirewallConfig    `yaml:"firewall,omitempty"`
	Forwarding   ForwardingConfig  `yaml:"forwarding,omitempty"`
	Standalone   *StandaloneConfig `yaml:"standalone,omitempty"`
	HealthPort   int               `yaml:"health_port,omitempty"`
}

type MachineConfig struct {
	MachineID int    `yaml:"machine_id"`
	Token     string `yaml:"token,omitempty"`
	TokenEnv  string `yaml:"token_env,omitempty"`
}

type PanelConfig struct {
	HTTPConfirmedURL string `yaml:"http_confirmed_url,omitempty"`
	URL              string `yaml:"url,omitempty"`
	Token            string `yaml:"token,omitempty"`
	TokenEnv         string `yaml:"token_env,omitempty"`
	NodeID           int    `yaml:"-"`
	NodeType         string `yaml:"-"`
	MachineID        int    `yaml:"-"`
}

type NodeConfig struct {
	PushInterval  int `yaml:"push_interval,omitempty"`
	PullInterval  int `yaml:"pull_interval,omitempty"`
	TrackInterval int `yaml:"track_interval,omitempty"`
}

type WSConfig struct {
	HandshakeTimeout  int `yaml:"handshake_timeout,omitempty"`
	BackoffInitial    int `yaml:"backoff_initial,omitempty"`
	BackoffMax        int `yaml:"backoff_max,omitempty"`
	DiscoveryInterval int `yaml:"discovery_interval,omitempty"`
}

type RuntimeConfig struct {
	GoMemLimit  string `yaml:"gomemlimit,omitempty"`
	GoGCPercent int    `yaml:"gogc,omitempty"`
}

type TimeSyncConfig struct {
	Enabled        *bool    `yaml:"enabled,omitempty"`
	Servers        []string `yaml:"servers,omitempty"`
	Interval       int      `yaml:"interval,omitempty"`
	Timeout        int      `yaml:"timeout,omitempty"`
	WarnOffset     int      `yaml:"warn_offset,omitempty"`
	ErrorOffset    int      `yaml:"error_offset,omitempty"`
	CriticalOffset int      `yaml:"critical_offset,omitempty"`
}

func (c TimeSyncConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

func (c TimeSyncConfig) Equal(other TimeSyncConfig) bool {
	if c.IsEnabled() != other.IsEnabled() ||
		c.Interval != other.Interval ||
		c.Timeout != other.Timeout ||
		c.WarnOffset != other.WarnOffset ||
		c.ErrorOffset != other.ErrorOffset ||
		c.CriticalOffset != other.CriticalOffset ||
		len(c.Servers) != len(other.Servers) {
		return false
	}
	for i := range c.Servers {
		if strings.TrimSpace(c.Servers[i]) != strings.TrimSpace(other.Servers[i]) {
			return false
		}
	}
	return true
}

type KernelConfig = model.KernelConfig

type CertConfig = model.CertConfig

type LogConfig struct {
	Level  string `yaml:"level,omitempty"`
	Output string `yaml:"output,omitempty"`
}

func (c *Config) IsMachineMode() bool {
	return c.Machine != nil && c.Machine.MachineID > 0
}

func (c *Config) AutoInstanceID() (string, error) {
	mode := "machine"
	target := "0"
	baseURL := strings.TrimSpace(c.Panel.URL)
	if c.IsStandalone() {
		mode = "standalone"
		target = "local"
		baseURL = "standalone"
	} else if c.IsMachineMode() {
		target = strconv.Itoa(c.Machine.MachineID)
	} else {
		mode = "node"
		target = strconv.Itoa(c.Panel.NodeID)
	}
	normalized, slug, err := normalizeBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	key := normalized + "|" + mode + "|" + target
	if c.IsStandalone() {
		if dir := strings.TrimSpace(c.Kernel.ConfigDir); dir != "" {
			resolved, err := filepath.Abs(dir)
			if err != nil {
				return "", err
			}
			key += "|dir=" + filepath.Clean(resolved)
		} else {
			key += fmt.Sprintf("|%s|%s|%d", c.Standalone.Node.Protocol, c.Standalone.Node.ListenIP, c.Standalone.Node.ServerPort)
		}
	}
	sum := sha1.Sum([]byte(key))
	short := hex.EncodeToString(sum[:])[:6]
	return fmt.Sprintf("%s-%s-%s-%s", slug, mode, target, short), nil
}

func normalizeBaseURL(raw string) (string, string, error) {
	if raw == "standalone" {
		return raw, raw, nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", fmt.Errorf("invalid panel.url %q: %w", raw, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", "", fmt.Errorf("invalid panel.url %q", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.RawQuery = ""
	u.Fragment = ""
	pathPart := strings.TrimSuffix(u.EscapedPath(), "/")
	normalized := u.Scheme + "://" + u.Host
	if pathPart != "" && pathPart != "/" {
		normalized += pathPart
	}
	slugBase := u.Host
	if pathPart != "" && pathPart != "/" {
		slugBase += "-" + strings.Trim(pathPart, "/")
	}
	slugBase = strings.ToLower(slugBase)
	var b strings.Builder
	lastDash := false
	for _, r := range slugBase {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "panel"
	}
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	return normalized, slug, nil
}

func (c *Config) ExpandMachineNode(nodeID int, nodeType string) *Config {
	nodeCfg := *c
	nodeCfg.Panel.NodeID = nodeID
	nodeCfg.Panel.NodeType = nodeType
	nodeCfg.Panel.Token = c.Machine.Token
	nodeCfg.Panel.MachineID = c.Machine.MachineID

	nodeCfg.Kernel.ConfigDir = fmt.Sprintf("%s/node-%d", c.Kernel.ConfigDir, nodeID)
	if nodeCfg.Kernel.GeoDataDir == c.Kernel.ConfigDir {
		nodeCfg.Kernel.GeoDataDir = c.Kernel.GeoDataDir
	}
	nodeCfg.Cert.CertDir = filepath.Join(nodeCfg.Kernel.ConfigDir, "certs")

	return &nodeCfg
}
