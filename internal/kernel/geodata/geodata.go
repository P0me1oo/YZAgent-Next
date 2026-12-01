package geodata

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/nlog"
)

const (
	xrayGeoIPURL   = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat"
	xrayGeoSiteURL = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat"
)

const downloadTimeout = 45 * time.Second
const maxDownloadBytes = 128 << 20

var httpClient = &http.Client{Timeout: downloadTimeout}
var downloads = downloadLocks{files: make(map[string]*fileLock)}

type fileLock struct {
	slot chan struct{}
	refs int
}

type downloadLocks struct {
	mu    sync.Mutex
	files map[string]*fileLock
}

func (d *downloadLocks) lock(ctx context.Context, path string) (func(), error) {
	d.mu.Lock()
	entry := d.files[path]
	if entry == nil {
		entry = &fileLock{slot: make(chan struct{}, 1)}
		d.files[path] = entry
	}
	entry.refs++
	d.mu.Unlock()
	unref := func() {
		d.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(d.files, path)
		}
		d.mu.Unlock()
	}
	select {
	case entry.slot <- struct{}{}:
		return func() { <-entry.slot; unref() }, nil
	case <-ctx.Done():
		unref()
		return nil, ctx.Err()
	}
}

// 同一目标文件串行发布；已有缓存或其他目录不等待正在进行的网络请求。
func EnsureContext(ctx context.Context, dir string, needGeoIP, needGeoSite bool) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create geo_data_dir %q: %w", dir, err)
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}

	type entry struct {
		name string
		url  string
	}

	var files []entry
	// 两种核心共用 dat 数据，sing-box 在配置阶段转换为内联规则集。
	if needGeoIP {
		files = append(files, entry{"geoip.dat", xrayGeoIPURL})
	}
	if needGeoSite {
		files = append(files, entry{"geosite.dat", xrayGeoSiteURL})
	}

	var firstErr error
	for _, f := range files {
		if err := ensureFile(ctx, dir, f.name, f.url); err != nil {
			nlog.Core().Warn("geo database auto-download failed", "file", f.name, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	return firstErr
}

func ensureFile(ctx context.Context, dir, name, url string) error {
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	unlock, err := downloads.lock(ctx, dst)
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// 先到的准备任务可能已经发布文件。
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	nlog.Core().Info("geo database missing, downloading automatically", "file", name, "url", url)
	if err := atomicDownload(ctx, dst, url); err != nil {
		return err
	}
	if fi, err := os.Stat(dst); err == nil {
		nlog.Core().Info("geo database ready", "file", name, "size_kb", fi.Size()/1024)
	}
	return nil
}

func atomicDownload(ctx context.Context, dst, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("http get %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status from %s: %s", url, resp.Status)
	}

	f, err := os.CreateTemp(filepath.Dir(dst), ".geodata-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp)

	count, err := io.Copy(f, io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		f.Close()
		return fmt.Errorf("write geo database: %w", err)
	}
	if count == 0 || count > maxDownloadBytes {
		f.Close()
		return fmt.Errorf("geo database size is invalid")
	}
	if err := ctx.Err(); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return fmt.Errorf("rename to destination: %w", err)
	}
	return nil
}
