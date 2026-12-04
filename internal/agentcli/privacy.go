package agentcli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func runPrivacy(args []string) error {
	if len(args) == 0 || args[0] != "logs" {
		return errors.New("用法：yz-agent privacy logs [--config 配置路径] [--instance 实例] [--file 日志文件名]")
	}
	flags := flag.NewFlagSet("privacy logs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", defaultConfigPath, "配置路径")
	instance := flags.String("instance", "", "实例")
	file := flags.String("file", "runtime.log.enc", "日志文件名")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("存在未知参数")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return config.ReadPrivateLogs(ctx, *path, *instance, *file, os.Stdout)
}
