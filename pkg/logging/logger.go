package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/go-kratos/kratos/contrib/otel/v3/tracing"
	kratoslog "github.com/go-kratos/kratos/v3/log"
)

// 支持的日志输出格式。
const (
	FormatJSON    = "json"
	FormatConsole = "console"
)

// Options 描述应用日志初始化参数。
type Options struct {
	// ServiceID 通常取主机名，用于日志 tracing 定位。
	ServiceID string
	// ServiceName 是服务名。
	ServiceName string
	// ServiceVersion 是服务版本。
	ServiceVersion string
	// Level 是日志级别，默认 Info。
	Level slog.Leveler
	// Format 是输出格式：json（生产默认）/ console（本地调试），默认 json。
	Format string
	// AddSource 是否输出调用源文件与行号（建议仅本地调试开启）。
	AddSource bool
	// Output 是日志输出目标，默认 stdout。
	Output io.Writer
}

// ParseLevel 解析日志级别配置，非法值返回错误（启动 fail-fast）。
func ParseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid log.level %q: want debug/info/warn/error", raw)
	}
}

// ParseFormat 解析日志格式配置，非法值返回错误（启动 fail-fast）。
func ParseFormat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", FormatJSON:
		return FormatJSON, nil
	case FormatConsole, "text":
		return FormatConsole, nil
	default:
		return "", fmt.Errorf("invalid log.format %q: want json/console", raw)
	}
}

// New 创建带 trace 属性抽取、context 字段注入与服务元数据的 slog 日志器。
// 所有通过 *Context 方法输出的日志都会自动附带 context 上的 request_id 等字段。
func New(o Options) *slog.Logger {
	out := o.Output
	if out == nil {
		out = os.Stdout
	}
	level := o.Level
	if level == nil {
		level = slog.LevelInfo
	}
	format := kratoslog.FormatJSON
	if strings.EqualFold(strings.TrimSpace(o.Format), FormatConsole) {
		format = kratoslog.FormatText
	}
	handler := kratoslog.NewHandler(
		kratoslog.WithWriter(out),
		kratoslog.WithFormat(format),
		kratoslog.WithLevel(level),
		kratoslog.WithAddSource(o.AddSource),
		kratoslog.WithExtractor(tracing.TraceAttrs),
	)
	return slog.New(handler).With(
		slog.String("service.id", o.ServiceID),
		slog.String("service.name", o.ServiceName),
		slog.String("service.version", o.ServiceVersion),
	)
}

// Setup 创建日志器并设置为全局默认日志。
func Setup(o Options) *slog.Logger {
	logger := New(o)
	kratoslog.SetDefault(logger)
	return logger
}
