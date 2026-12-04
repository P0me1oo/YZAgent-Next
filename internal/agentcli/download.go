package agentcli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var checksumLinePattern = regexp.MustCompile(`(?m)^[a-fA-F0-9]{64}[ \t]+\*?[^\r\n]+\r?$`)
var signatureTextPattern = regexp.MustCompile(`^[A-Za-z0-9+/=\s]+$`)
var githubProxyCharacters = regexp.MustCompile(`^https://(\[[0-9A-Fa-f:]+\]|[A-Za-z0-9._~-]+)(:[0-9]{1,5})?(/[A-Za-z0-9/._~-]*)?$`)

type releaseDownloader struct {
	client *http.Client
	proxy  string
}

type releaseHTTPError int

func (e releaseHTTPError) Error() string { return fmt.Sprintf("HTTP %d", e) }

func normalizeGitHubProxy(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	raw = strings.TrimRight(raw, "/")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || !githubProxyCharacters.MatchString(raw) {
		return "", errors.New("GitHub 代理地址无效，仅支持 HTTPS 地址（https://），可包含路径前缀")
	}
	if u.Scheme != "https" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("GitHub 代理地址必须包含 HTTPS 协议和主机")
	}
	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		if err != nil || len(u.Port()) > 5 || port < 1 || port > 65535 {
			return "", errors.New("GitHub 代理地址端口无效")
		}
	}
	return raw, nil
}

func newReleaseDownloader(proxy string) *releaseDownloader {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &releaseDownloader{client: &http.Client{Transport: transport, Timeout: 120 * time.Second}, proxy: proxy}
}

func (d *releaseDownloader) source() string {
	if d.proxy != "" {
		return "GitHub 代理：" + d.proxy
	}
	return "GitHub 直连"
}

func (d *releaseDownloader) url(raw string) string {
	if d.proxy != "" {
		return d.proxy + "/" + raw
	}
	return raw
}

func (d *releaseDownloader) failure(stage string, err error) error {
	var localError *os.PathError
	if errors.As(err, &localError) {
		return fmt.Errorf("%s失败：本地文件操作失败，请检查目录权限和剩余空间：%w", stage, err)
	}
	reason := "请求失败或连接中断"
	var dnsError *net.DNSError
	var certificateError *tls.CertificateVerificationError
	var httpError releaseHTTPError
	switch {
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		reason = "连接或下载超时"
	case errors.As(err, &dnsError):
		reason = "域名解析失败"
	case errors.As(err, &certificateError):
		reason = "TLS 证书校验失败"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		reason = "无法建立连接"
	case errors.As(err, &httpError):
		reason = "服务器返回 HTTP 错误"
	}
	hint := "请检查服务器到 GitHub 的连接，或通过 --github-proxy 指定代理后重试"
	if d.proxy != "" {
		hint = "请检查指定的 GitHub 代理地址及服务器网络后重试"
	}
	return fmt.Errorf("%s失败（%s）：%s；%s：%w", stage, d.source(), reason, hint, err)
}

func writeReleaseData(dest string, data []byte) error {
	defer os.Remove(dest + ".part")
	if err := os.WriteFile(dest+".part", data, 0o600); err != nil {
		return err
	}
	return os.Rename(dest+".part", dest)
}

func (d *releaseDownloader) downloadChecksums(rawURL, dest string) error {
	resp, err := d.client.Get(d.url(rawURL))
	if err != nil {
		return d.failure("下载校验清单", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return d.failure("下载校验清单", releaseHTTPError(resp.StatusCode))
	}
	const maxChecksums = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksums+1))
	if err != nil {
		return d.failure("读取校验清单", err)
	}
	if len(data) > maxChecksums || !checksumLinePattern.Match(data) {
		return fmt.Errorf("下载校验清单失败（%s）：未返回有效的发布校验清单", d.source())
	}
	if err := writeReleaseData(dest, data); err != nil {
		return d.failure("保存校验清单", err)
	}
	return nil
}

func (d *releaseDownloader) downloadSignature(rawURL, dest string) error {
	resp, err := d.client.Get(d.url(rawURL))
	if err != nil {
		return d.failure("下载发布签名", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return d.failure("下载发布签名", releaseHTTPError(resp.StatusCode))
	}
	const maxSignature = 4 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSignature+1))
	if err != nil {
		return d.failure("读取发布签名", err)
	}
	if len(data) == 0 || len(data) > maxSignature || !signatureTextPattern.Match(data) {
		return fmt.Errorf("下载发布签名失败（%s）：未返回有效的签名文件", d.source())
	}
	if err := writeReleaseData(dest, data); err != nil {
		return d.failure("保存发布签名", err)
	}
	return nil
}

func (d *releaseDownloader) latestStableRelease(ctx context.Context) (string, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target, err := queryLatestRelease(queryCtx, d.client, d.url(downloadBase+"/latest"))
	if err != nil {
		return "", d.failure("查询最新正式版", err)
	}
	return target, nil
}

func (d *releaseDownloader) download(rawURL, dest string) error {
	if strings.HasSuffix(rawURL, "/SHA256SUMS") {
		return d.downloadChecksums(rawURL, dest)
	}
	if strings.HasSuffix(rawURL, "/SHA256SUMS.sig") {
		return d.downloadSignature(rawURL, dest)
	}
	if err := downloadFileWithClient(d.client, d.url(rawURL), dest); err != nil {
		return d.failure("下载程序", err)
	}
	return nil
}
