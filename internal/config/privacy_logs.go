package config

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/P0me1oo/YZ-Agent/internal/privacy"
)

var privateLogName = regexp.MustCompile(`^runtime\.log\.enc(?:\.[123]|\.partial-[0-9]+)?$`)

// ReadPrivateLogs decrypts only the selected instance's local runtime log.
// It neither changes protection nor writes a plaintext copy to disk.
func ReadPrivateLogs(ctx context.Context, path, instance, name string, out io.Writer) error {
	if !privateLogName.MatchString(name) {
		return errors.New("请选择 runtime.log.enc 或它的轮转、残留文件")
	}
	root, err := LoadRoot(path)
	if err != nil {
		return err
	}
	instances, err := root.NormalizeInstances()
	if err != nil {
		return err
	}
	var selected *Config
	for _, c := range instances {
		if instance == c.InstanceID || instance == "" && len(instances) == 1 {
			selected = c
			break
		}
	}
	if selected == nil {
		return errors.New("请通过 --instance 指定要查看的实例")
	}
	state, _, err := privacy.Fetch(ctx, bootstrapFor(selected, path), path, nil)
	if err != nil {
		return err
	}
	if state == nil {
		return errors.New("面板没有提供该实例的日志解密密钥")
	}
	dir, err := os.OpenRoot(selected.Kernel.ConfigDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 96<<20 {
		return errors.New("加密日志类型或大小无效")
	}
	file, err := dir.Open(filepath.Base(name))
	if err != nil {
		return err
	}
	defer file.Close()
	return state.ReadLog(out, io.LimitReader(file, 96<<20))
}
