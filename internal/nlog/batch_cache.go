package nlog

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

const (
	defaultMaxEncryptedCacheBytes = 24 << 20
	defaultMaxPlainCacheBytes     = 16 << 20
)

// NewBatchID 生成 16 字节随机幂等批次标识。
func NewBatchID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// ValidBatchID 校验 32 位小写十六进制批次标识。
func ValidBatchID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// BatchCacheOptions 描述一次日志批次缓存落盘或恢复的参数。
type BatchCacheOptions struct {
	Path              string
	Scope             string
	Key               *privacy.State
	MaxEncryptedBytes int64
	MaxPlainBytes     int
	TempPattern       string
	RemoveWhenEmpty   bool
}

func (o BatchCacheOptions) maxEncryptedBytes() int64 {
	if o.MaxEncryptedBytes > 0 {
		return o.MaxEncryptedBytes
	}
	return defaultMaxEncryptedCacheBytes
}

func (o BatchCacheOptions) maxPlainBytes() int {
	if o.MaxPlainBytes > 0 {
		return o.MaxPlainBytes
	}
	return defaultMaxPlainCacheBytes
}

func (o BatchCacheOptions) tempPattern() string {
	if o.TempPattern != "" {
		return o.TempPattern
	}
	return ".log-cache-*"
}

// BatchCache 为运行日志与路由拦截日志提供统一的隐私加密、大小限制、未变更跳过及原子落盘恢复。
type BatchCache struct {
	saveMu          sync.Mutex
	savedPath       string
	savedRevision   atomic.Uint64
	savedProtection string
	savedInfo       os.FileInfo
}

func (c *BatchCache) SavedRevision() uint64 { return c.savedRevision.Load() }

// Save 在文件未变化时跳过序列化和磁盘写入，变更时经同目录临时文件同步原子替换。
func (c *BatchCache) Save(
	opts BatchCacheOptions,
	snapshot func(canSkip bool, savedRevision uint64) (revision uint64, skip bool, empty bool, state any),
) error {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	var private bool
	if opts.Scope != "" {
		var unlockPolicy func()
		private, unlockPolicy = LockLogPolicy(opts.Scope)
		defer unlockPolicy()
	}
	path := opts.Path
	release := privacy.LockFileWrite(path)
	defer release()
	if path == "" {
		return nil
	}

	protection := privacy.ProtectionKey(path)
	if private && opts.Key != nil && !privacy.ProtectionEnabled(opts.Key) {
		private = false
	}
	if private {
		if opts.Key == nil {
			return errors.New("运行日志密钥尚未取得")
		}
		protection = privacy.StateKey(opts.Key)
	}

	info, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil && (!info.Mode().IsRegular() || info.Size() > opts.maxEncryptedBytes()) {
		return errors.New("日志缓存类型或大小无效")
	}

	fileUnchanged := c.savedPath == path && protection == c.savedProtection &&
		((info == nil && c.savedInfo == nil && opts.RemoveWhenEmpty) || sameCacheFile(info, c.savedInfo))
	revision, skip, empty, state := snapshot(fileUnchanged, c.savedRevision.Load())
	if skip {
		return nil
	}

	if opts.RemoveWhenEmpty && empty {
		if info != nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		c.savedPath, c.savedProtection, c.savedInfo = path, protection, nil
		c.savedRevision.Store(revision)
		return nil
	}

	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if private {
		// 本进程已校验并保存的原文件无需重复解密；外部变化仍必须验证归属。
		if c.savedPath != path || !sameCacheFile(info, c.savedInfo) {
			old, readErr := os.ReadFile(path)
			if readErr != nil && !os.IsNotExist(readErr) {
				return readErr
			}
			if privacy.IsEncrypted(old) {
				plain, openErr := opts.Key.Open(old)
				clear(plain)
				if openErr != nil {
					return openErr
				}
			}
		}
		data, err = opts.Key.Seal(data, nil)
	} else {
		data, err = privacy.Protect(path, data)
	}
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, opts.tempPattern())
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err = temp.Chmod(0o600); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	var savedInfo os.FileInfo
	if err == nil {
		savedInfo, err = temp.Stat()
	}
	closeErr := temp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	c.savedPath, c.savedProtection, c.savedInfo = path, protection, savedInfo
	c.savedRevision.Store(revision)
	return nil
}

// Restore 读取并按路径或显式状态密钥解密缓存快照；文件不存在时返回 found=false, err=nil。
func (c *BatchCache) Restore(opts BatchCacheOptions, dst any) (bool, error) {
	path := opts.Path
	if path == "" {
		return false, nil
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > opts.maxEncryptedBytes() {
		return false, errors.New("日志缓存大小无效")
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if privacy.IsEncrypted(data) {
		if opts.Key != nil {
			data, err = opts.Key.Open(data)
		} else {
			data, err = privacy.OpenFor(path, data)
		}
		if err != nil {
			return false, err
		}
	}
	if len(data) > opts.maxPlainBytes() {
		return false, errors.New("日志缓存大小无效")
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return false, err
	}
	return true, nil
}

func sameCacheFile(current, saved os.FileInfo) bool {
	if current == nil || saved == nil {
		return false
	}
	return os.SameFile(current, saved) && current.Size() == saved.Size() &&
		current.Mode() == saved.Mode() && current.ModTime().Equal(saved.ModTime())
}
