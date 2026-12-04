package privacy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Bootstrap struct {
	HTTPConfirmedURL string `json:"http_confirmed_url,omitempty"`
	URL              string `json:"url"`
	MachineID        int    `json:"machine_id,omitempty"`
	NodeID           int    `json:"node_id,omitempty"`
	TokenEnv         string `json:"token_env,omitempty"`
	Token            string `json:"token,omitempty"`
	CredentialsFile  string `json:"credentials_file,omitempty"`
}

var ErrPanelUnavailable = errors.New("暂时无法向面板领取文件密钥，稍后自动重试")

type authKey struct {
	url           string
	machine, node int
	credential    [32]byte
	httpConfirmed bool
}

var authenticatedStates sync.Map

func NormalizePanelURL(address string) string {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(address), "/"))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return ""
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	return u.String()
}

func (b Bootstrap) authenticationKey(token string) authKey {
	if override := os.Getenv("PANEL_URL"); override != "" {
		b.URL = override
	}
	return authKey{
		url: NormalizePanelURL(b.URL), machine: b.MachineID, node: b.NodeID,
		credential: sha256.Sum256([]byte(token)), httpConfirmed: b.confirmedHTTP(),
	}
}

func (b Bootstrap) confirmedHTTP() bool {
	address := NormalizePanelURL(b.URL)
	return strings.HasPrefix(address, "http://") && address == NormalizePanelURL(b.HTTPConfirmedURL)
}

func CachedAuthenticatedState(b Bootstrap, configPath string) *State {
	value, ok := authenticatedStates.Load(b.authenticationKey(b.Credential(configPath)))
	if !ok {
		return nil
	}
	return value.(*State)
}

func (b Bootstrap) Credential(configPath string) string {
	if b.MachineID > 0 && os.Getenv("MACHINE_TOKEN") != "" {
		return os.Getenv("MACHINE_TOKEN")
	}
	if b.Token != "" {
		return b.Token
	}
	if b.TokenEnv != "" {
		if value := os.Getenv(b.TokenEnv); value != "" {
			return value
		}
		paths := []string{filepath.Join(filepath.Dir(configPath), "credentials.env"), b.CredentialsFile}
		if before, _, ok := strings.Cut(filepath.ToSlash(configPath), "/backups/"); ok {
			paths = append(paths, filepath.Join(before, "credentials.env"))
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
				if ok && key == b.TokenEnv {
					return value
				}
			}
		}
	}
	return b.Token
}

// Fetch authenticates and retrieves current and recovery keys.
func Fetch(ctx context.Context, b Bootstrap, configPath string, client *http.Client) (*State, bool, error) {
	return exchange(ctx, b, configPath, client, false)
}

// Check sends only the known revision and status when keys have not changed.
func Check(ctx context.Context, b Bootstrap, configPath string) (bool, error) {
	before := CurrentPolicy(b, configPath)
	_, _, err := exchange(ctx, b, configPath, nil, true)
	return CurrentPolicy(b, configPath) != before, err
}

// Redirects are forbidden and errors never include credentials or response bodies.
func exchange(ctx context.Context, b Bootstrap, configPath string, client *http.Client, conditional bool) (*State, bool, error) {
	if override := os.Getenv("PANEL_URL"); override != "" {
		b.URL = override
	}
	b.URL = NormalizePanelURL(b.URL)
	u, err := url.Parse(b.URL)
	if err != nil || u.User != nil || u.Hostname() == "" {
		return nil, false, errors.New("文件保护的面板入口无效")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	secure := u.Scheme == "https" || u.Scheme == "http" && local
	// HTTP 授权仅对安装时确认的入口生效，不能解除 HTTPS 校验或授权环境变量中的其他入口。
	confirmedHTTP := b.confirmedHTTP()
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, false, errors.New("面板入口协议无效")
	}
	token := b.Credential(configPath)
	if token == "" {
		return nil, false, errors.New("无法取得文件保护所需的机器认证凭据")
	}
	if !secure && !confirmedHTTP {
		return nil, false, errors.New("文件保护需要 HTTPS，或在安装时手动确认当前 HTTP 面板入口")
	}
	authKey := b.authenticationKey(token)
	auth := map[string]any{}
	known := CurrentPolicy(b, configPath)
	if conditional {
		auth["privacy_revision"] = known.Revision
	}
	if report, ok := reports.Load(authKey); ok && report.(Report).Revision > 0 {
		auth["privacy_report"] = report
	}
	if b.MachineID <= 0 {
		return nil, false, errors.New("Next 文件保护需要机器编号")
	}
	endpoint := "/api/v2/server/machine/privacy"
	if b.NodeID > 0 {
		endpoint = "/api/v2/server/privacy"
	}
	body, _ := json.Marshal(auth)
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(b.URL, "/")+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false, errors.New("无法创建文件保护请求")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-YZ-Machine-ID", strconv.Itoa(b.MachineID))
	if b.NodeID > 0 {
		req.Header.Set("X-YZ-Node-ID", strconv.Itoa(b.NodeID))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copyClient.Do(req)
	if err != nil {
		return nil, false, ErrPanelUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return nil, false, ErrPanelUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		authenticatedStates.Delete(b.authenticationKey(token))
		policies.Delete(authKey)
		return nil, false, errors.New("面板未授权文件密钥请求，保留原文件")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
	if err != nil || len(data) > 64*1024 {
		return nil, false, errors.New("文件保护响应无效")
	}
	var result struct {
		Data struct {
			Policy
			Unchanged bool  `json:"unchanged"`
			Keys      []Key `json:"keys"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Data.Version == 0 {
		return nil, false, errors.New("文件保护响应无效")
	}
	if result.Data.Version != 1 || result.Data.Revision < 1 {
		return nil, false, errors.New("面板不支持所需的文件保护版本")
	}
	if result.Data.Unchanged {
		if !conditional || known.Revision == 0 || known != result.Data.Policy {
			return nil, false, errors.New("文件保护版本确认无效")
		}
		return CachedAuthenticatedState(b, configPath), known.Enabled, nil
	}
	if !result.Data.Enabled && len(result.Data.Keys) == 0 {
		policies.Store(authKey, result.Data.Policy)
		authenticatedStates.Delete(b.authenticationKey(token))
		return nil, false, nil
	}
	s, err := New(result.Data.Keys)
	if err == nil {
		policies.Store(authKey, result.Data.Policy)
		authenticatedStates.Store(b.authenticationKey(token), s)
	}
	return s, result.Data.Enabled, err
}
