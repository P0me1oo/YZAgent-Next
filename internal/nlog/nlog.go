package nlog

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ANSI color codes
const (
	ColorReset  = "\033[0m"
	ColorGray   = "\033[90m" // 时间戳
	ColorWhite  = "\033[37m" // INFO
	ColorYellow = "\033[33m" // WARN
	ColorRed    = "\033[31m" // ERROR
	ColorCyan   = "\033[36m" // 节点前缀
	ColorGreen  = "\033[32m" // 调试信息
	ColorBlue   = "\033[34m" // core 前缀
)

// NodeLog provides structured logging with node context.
// Format: LEVEL [protocol:port] message
type NodeLog struct {
	prefix string // e.g., "shadowsocks:10005" or "trojan:10033"
	scope  string
	nodeID int
}

// Global logger state
var (
	mu          sync.RWMutex
	defaultNode string
	nodeLoggers = make(map[string]*NodeLog)

	logMu           sync.RWMutex
	logWriter       io.Writer = os.Stdout
	logMin                    = slog.LevelInfo
	logColor                  = true
	writerFailureMu sync.Mutex
	writerFailureAt time.Time
)

// Init configures process-wide log output (called from config.InitLogger).
// w must be non-nil. minLevel drops messages below that severity.
// color enables ANSI coloring when true (typically TTY + stdout/stderr).
func Init(w io.Writer, minLevel slog.Level, color bool) {
	if w == nil {
		w = os.Stdout
	}
	logMu.Lock()
	defer logMu.Unlock()
	if old, ok := logWriter.(*os.File); ok && old != os.Stdout && old != os.Stderr && old != w {
		_ = old.Close()
	}
	logWriter = w
	logMin = minLevel
	logColor = color
}

// RotateFile 在阻止日志写入期间关闭旧文件，并由调用方移动旧文件、打开新文件。
// 返回 false 表示当前日志输出不使用该路径。
func RotateFile(path string, rotate func() (*os.File, error)) (bool, error) {
	logMu.Lock()
	defer logMu.Unlock()
	old, ok := logWriter.(*os.File)
	if !ok || old == os.Stdout || old == os.Stderr {
		return false, nil
	}
	current, err := filepath.Abs(old.Name())
	if err != nil || current != path {
		return false, nil
	}
	_ = old.Close()
	next, err := rotate()
	if err != nil {
		// 轮转失败时恢复输出；原文件已经被移动时创建新文件继续记录。
		next, _ = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if next == nil {
			logWriter = os.Stderr
		} else {
			logWriter = next
		}
		return true, err
	}
	logWriter = next
	return true, nil
}

// formatMsg appends alternating key-value pairs like slog: ("k", v, "k2", v2).
func formatMsg(msg string, args []any) string {
	if len(args) == 0 {
		return msg
	}
	var b strings.Builder
	b.WriteString(msg)
	for i := 0; i < len(args); i += 2 {
		if i+1 < len(args) {
			fmt.Fprintf(&b, " %v=%v", args[i], args[i+1])
		} else {
			fmt.Fprintf(&b, " %v", args[i])
		}
	}
	return b.String()
}

// SetDefault sets the default node prefix for core-level logs.
func SetDefault(prefix string) {
	mu.Lock()
	defaultNode = prefix
	mu.Unlock()
}

// ForNode returns a NodeLog for the given protocol and port.
func ForNode(protocol string, port int) *NodeLog {
	key := fmt.Sprintf("%s:%d", normalizeProto(protocol), port)
	mu.RLock()
	if nl, ok := nodeLoggers[key]; ok {
		mu.RUnlock()
		return nl
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	// Double check
	if nl, ok := nodeLoggers[key]; ok {
		return nl
	}
	nl := &NodeLog{prefix: key}
	nodeLoggers[key] = nl
	return nl
}

// Core returns a NodeLog for core/system messages.
func Core() *NodeLog {
	mu.RLock()
	if nl, ok := nodeLoggers["core"]; ok {
		mu.RUnlock()
		return nl
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if nl, ok := nodeLoggers["core"]; ok {
		return nl
	}
	nl := &NodeLog{prefix: "core"}
	nodeLoggers["core"] = nl
	return nl
}

// normalizeProto returns the full protocol name for display.
func normalizeProto(p string) string {
	switch strings.ToLower(p) {
	case "shadowsocks", "ss":
		return "shadowsocks"
	case "vmess":
		return "vmess"
	case "vless":
		return "vless"
	case "trojan":
		return "trojan"
	case "hysteria2", "hysteria":
		return "hysteria2"
	case "tuic":
		return "tuic"
	case "anytls":
		return "anytls"
	case "naive":
		return "naive"
	case "http":
		return "http"
	case "socks":
		return "socks"
	default:
		return p
	}
}

// ─── Logging Methods ────────────────────────────────────────────────────────

func (nl *NodeLog) Debug(msg string, args ...any) {
	nl.log(slog.LevelDebug, msg, args)
}

func (nl *NodeLog) Info(msg string, args ...any) {
	nl.log(slog.LevelInfo, msg, args)
}

func (nl *NodeLog) Warn(msg string, args ...any) {
	nl.log(slog.LevelWarn, msg, args)
}

func (nl *NodeLog) Error(msg string, args ...any) {
	nl.log(slog.LevelError, msg, args)
}

func (nl *NodeLog) log(level slog.Level, msg string, args []any) {
	if !LogsReady(nl.scope) {
		return
	}
	nl.emit(level, msg, args)
	logScopedWithColor(nl.scope, level, nl.prefix, msg, args...)
}

// logWithColor writes one line to the configured writer (see Init).
// Format: HH:MM:SS.mmm LEVEL [prefix] message [key=value ...]
func logWithColor(level slog.Level, prefix, msg string, args ...any) {
	logScopedWithColor("", level, prefix, msg, args...)
}

func logScopedWithColor(scope string, level slog.Level, prefix, msg string, args ...any) {
	logMu.RLock()
	defer logMu.RUnlock()
	out := logWriter
	min := logMin
	color := logColor

	if level < min {
		return
	}
	scope = effectiveScope(scope)
	if private := privateWriterLocked(scope); private != nil {
		_, _ = fmt.Fprintf(private, "%s %s [%s] %s\n", time.Now().Format(time.RFC3339Nano), level.String(), prefix, formatMsg(msg, args))
		return
	}
	if !logsReadyLocked(scope) {
		return
	}

	now := time.Now().Format("15:04:05.000")
	fullMsg := formatMsg(msg, args)

	var levelStr string
	switch level {
	case slog.LevelDebug:
		levelStr = "DEBUG"
	case slog.LevelInfo:
		levelStr = "INFO "
	case slog.LevelWarn:
		levelStr = "WARN "
	case slog.LevelError:
		levelStr = "ERROR"
	default:
		levelStr = "?????"
	}

	if !color {
		_, err := fmt.Fprintf(out, "%s %s [%s] %s\n", now, strings.TrimSpace(levelStr), prefix, fullMsg)
		reportWriterFailure(err)
		return
	}

	var levelColor string
	switch level {
	case slog.LevelDebug:
		levelColor = ColorGreen
	case slog.LevelInfo:
		levelColor = ColorWhite
	case slog.LevelWarn:
		levelColor = ColorYellow
	case slog.LevelError:
		levelColor = ColorRed
	default:
		levelColor = ColorWhite
	}

	prefixColor := ColorCyan
	if prefix == "core" {
		prefixColor = ColorBlue
	}

	_, err := fmt.Fprintf(out, "%s%s%s %s%s%s %s[%s]%s %s\n",
		ColorGray, now, ColorReset,
		levelColor, levelStr, ColorReset,
		prefixColor, prefix, ColorReset,
		fullMsg,
	)
	reportWriterFailure(err)
}

// Called with logMu held: privacy cannot change between the failed write and
// this independent diagnostic. Do not include the record or failing file path.
func reportWriterFailure(err error) {
	writerFailureMu.Lock()
	defer writerFailureMu.Unlock()
	if err == nil {
		writerFailureAt = time.Time{}
		return
	}
	if time.Since(writerFailureAt) < time.Minute {
		return
	}
	writerFailureAt = time.Now()
	fmt.Fprintf(os.Stderr, "[logging] log output failed error_type=%T\n", err)
}

// ─── Helpers ────────────────────────────────────────────────────────────────

// ConfigUpdated logs a config update event.
func ConfigUpdated(nl *NodeLog, users int) {
	nl.Info(fmt.Sprintf("config updated, %d users", users))
}

// HotReload logs a hot-reload event (no restart).
func HotReload(nl *NodeLog, what string) {
	nl.Debug(fmt.Sprintf("hot-reload: %s", what))
}

// FullRestart logs a full kernel restart.
func FullRestart(nl *NodeLog, reason string) {
	nl.Info(fmt.Sprintf("kernel restart: %s", reason))
}

// ReportPushed logs a report push event.
func ReportPushed(users int) {
	Core().Info("traffic batch confirmed", "users", users)
}

// TrackerStats logs tracker statistics.
func TrackerStats(conns, users int) {
	Core().Debug(fmt.Sprintf("tracker: %d conns, %d users online", conns, users))
}
