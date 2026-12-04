package agentcli

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type downloadRoundTrip func(*http.Request) (*http.Response, error)

func (f downloadRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := f(req)
	if resp != nil && resp.Request == nil {
		resp.Request = req
	}
	return resp, err
}
func downloadTestResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func testReleaseChecksums() string {
	return fmt.Sprintf("%x  yz-agent-linux-amd64\n", sha256.Sum256([]byte("complete")))
}

type interruptedDownload struct{ sent bool }

func (r *interruptedDownload) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "partial"), nil
	}
	return 0, context.DeadlineExceeded
}

func TestNormalizeGitHubProxy(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		invalid   bool
	}{
		{"", "", false}, {" https://proxy.example/gh/// ", "https://proxy.example/gh", false},
		{"http://proxy.example:8080", "", true},
		{"https://[::1]:8443/gh", "https://[::1]:8443/gh", false},
		{"///", "", true}, {"https://proxy.example/path:extra", "", true}, {"proxy.example", "", true}, {"socks5://proxy.example", "", true},
		{"https://user:secret@proxy.example", "", true}, {"https://proxy.example?token=secret", "", true},
		{"https://proxy.example#frag", "", true}, {"https://proxy.example:65536", "", true},
		{"https://proxy.example:0", "", true}, {"https://proxy.example:", "", true},
		{"https://proxy.example/$(touch-sentinel)", "", true}, {"https://proxy.example\n/path", "", true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := normalizeGitHubProxy(tc.raw)
			if got != tc.want || (err != nil) != tc.invalid {
				t.Fatalf("got %q, %v; want %q, invalid=%v", got, err, tc.want, tc.invalid)
			}
		})
	}
}

func TestReleaseDownloadUsesOnlySelectedSource(t *testing.T) {
	for _, proxy := range []string{"", "https://proxy.example/prefix"} {
		t.Run(proxy, func(t *testing.T) {
			requested := []string{}
			d := &releaseDownloader{proxy: proxy, client: &http.Client{Transport: downloadRoundTrip(func(req *http.Request) (*http.Response, error) {
				requested = append(requested, req.URL.String())
				if strings.HasSuffix(req.URL.Path, "/latest") {
					resp := downloadTestResponse("")
					resp.Request = req.Clone(req.Context())
					parsed := *req.URL
					parsed.Path = strings.TrimSuffix(parsed.Path, "/latest") + "/tag/v3.0.0"
					resp.Request.URL = &parsed
					return resp, nil
				}
				if strings.HasSuffix(req.URL.Path, "/SHA256SUMS") {
					return downloadTestResponse(testReleaseChecksums()), nil
				}
				return downloadTestResponse("complete"), nil
			})}}
			if tag, err := d.latestStableRelease(t.Context()); err != nil || tag != "v3.0.0" {
				t.Fatalf("version: %s %v", tag, err)
			}
			dir := t.TempDir()
			checksumURL := resolveDownloadURL("SHA256SUMS", "v3.0.0")
			programURL := resolveDownloadURL("yz-agent-linux-amd64", "v3.0.0")
			if err := d.download(checksumURL, filepath.Join(dir, "sums")); err != nil {
				t.Fatal(err)
			}
			if err := d.download(programURL, filepath.Join(dir, "agent")); err != nil {
				t.Fatal(err)
			}
			if len(requested) != 3 {
				t.Fatalf("extra requests: %v", requested)
			}
			for i, raw := range []string{downloadBase + "/latest", checksumURL, programURL} {
				want := raw
				if proxy != "" {
					want = proxy + "/" + raw
				}
				if requested[i] != want {
					t.Fatalf("request: %q want %q", requested[i], want)
				}
			}
			sums, _ := os.ReadFile(filepath.Join(dir, "sums"))
			if err := verifyReleaseChecksum(filepath.Join(dir, "agent"), "yz-agent-linux-amd64", sums); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDownloadFailureDoesNotSwitchSource(t *testing.T) {
	for _, proxy := range []string{"", "https://proxy.example"} {
		for _, failure := range []string{"timeout", "dns", "connect", "http", "partial"} {
			t.Run(proxy+"/"+failure, func(t *testing.T) {
				requests := 0
				d := &releaseDownloader{proxy: proxy, client: &http.Client{Transport: downloadRoundTrip(func(req *http.Request) (*http.Response, error) {
					requests++
					switch failure {
					case "timeout":
						return nil, context.DeadlineExceeded
					case "dns":
						return nil, &net.DNSError{Err: "no such host", Name: req.URL.Host, IsNotFound: true}
					case "connect":
						return nil, syscall.ECONNREFUSED
					case "http":
						resp := downloadTestResponse("")
						resp.StatusCode = 403
						return resp, nil
					default:
						resp := downloadTestResponse("")
						resp.Body = io.NopCloser(&interruptedDownload{})
						return resp, nil
					}
				})}}
				dest := filepath.Join(t.TempDir(), "agent")
				err := d.download(resolveDownloadURL("yz-agent-linux-amd64", "v3.0.0"), dest)
				if err == nil || requests != 1 {
					t.Fatalf("failure: %v requests=%d", err, requests)
				}
				if !strings.Contains(err.Error(), d.source()) {
					t.Fatalf("missing source: %v", err)
				}
				wantReason := map[string]string{"timeout": "连接或下载超时", "partial": "连接或下载超时", "dns": "域名解析失败", "connect": "无法建立连接", "http": "HTTP 错误"}[failure]
				if !strings.Contains(err.Error(), wantReason) {
					t.Fatalf("missing reason %q: %v", wantReason, err)
				}
				for _, file := range []string{dest, dest + ".part"} {
					if _, err := os.Stat(file); !os.IsNotExist(err) {
						t.Fatalf("partial file retained: %s", file)
					}
				}
			})
		}
	}
}

func TestChecksumsAndSignatureDownloadFailures(t *testing.T) {
	for _, kind := range []string{"http", "invalid", "oversize", "network", "write", "sig-http", "sig-invalid", "sig-oversize"} {
		t.Run(kind, func(t *testing.T) {
			requests := 0
			d := &releaseDownloader{client: &http.Client{Transport: downloadRoundTrip(func(*http.Request) (*http.Response, error) {
				requests++
				switch kind {
				case "network":
					return nil, context.DeadlineExceeded
				case "http", "sig-http":
					resp := downloadTestResponse("")
					resp.StatusCode = 404
					return resp, nil
				case "invalid", "sig-invalid":
					return downloadTestResponse("<html>Unavailable</html>"), nil
				case "oversize":
					return downloadTestResponse(strings.Repeat("x", (1<<20)+1)), nil
				case "sig-oversize":
					return downloadTestResponse(strings.Repeat("A", (4<<10)+1)), nil
				default:
					return downloadTestResponse(testReleaseChecksums()), nil
				}
			})}}
			dest := filepath.Join(t.TempDir(), "sums")
			if kind == "write" {
				dest = filepath.Join(dest, "missing", "sums")
			}
			var err error
			if strings.HasPrefix(kind, "sig-") {
				err = d.downloadSignature(resolveDownloadURL("SHA256SUMS.sig", "v3.0.0"), dest)
			} else {
				err = d.downloadChecksums(resolveDownloadURL("SHA256SUMS", "v3.0.0"), dest)
			}
			if err == nil || requests != 1 {
				t.Fatalf("result: %v requests=%d", err, requests)
			}
		})
	}
}
