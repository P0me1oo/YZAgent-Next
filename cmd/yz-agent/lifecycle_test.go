package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/P0me1oo/YZ-Agent/internal/config"
)

func TestSignalDuringReloadWaitTriggersShutdown(t *testing.T) {
	done := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM

	sig, shuttingDown := waitForReloadStop(done, signals)
	if !shuttingDown || sig != syscall.SIGTERM {
		t.Fatalf("waitForReloadStop() = (%v, %v), want SIGTERM and true", sig, shuttingDown)
	}

	close(done)
	if result := waitForShutdown(done, signals, time.Second); result != shutdownComplete {
		t.Fatalf("waitForShutdown() = %v, want shutdownComplete", result)
	}
}

func TestWaitForShutdownDetectsSecondSignalAndTimeout(t *testing.T) {
	t.Run("second signal", func(t *testing.T) {
		done := make(chan struct{})
		signals := make(chan os.Signal, 1)
		signals <- syscall.SIGTERM
		if result := waitForShutdown(done, signals, time.Second); result != shutdownSecondSignal {
			t.Fatalf("waitForShutdown() = %v, want shutdownSecondSignal", result)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		done := make(chan struct{})
		signals := make(chan os.Signal)
		if result := waitForShutdown(done, signals, time.Millisecond); result != shutdownTimedOut {
			t.Fatalf("waitForShutdown() = %v, want shutdownTimedOut", result)
		}
	})
}

func TestReloadReadsFinalFileAfterServicesDrain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	write := func(interval int) {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("panel:\n  url: https://panel.example.test\nmachine:\n  token: test\n  machine_id: 1\nnode:\n  pull_interval: %d\n", interval)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(10)
	a, err := config.LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	write(20)
	b, err := config.LoadRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	// A 正在排空时，B 被通知，文件又写成 C。
	write(30)
	latest := readFinalReloadConfig(path, b)
	if latest.Config.Node.PullInterval != 30 || latest == a || latest == b {
		t.Fatal("重载采用了提前读取的旧配置")
	}
	write(-1)
	if readFinalReloadConfig(path, b) != b {
		t.Fatal("无效最终状态没有保留最后有效配置")
	}
}
