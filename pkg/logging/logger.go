package logging

import (
	"io"
	"log/slog"
	"os"

	"github.com/go-kratos/kratos/contrib/otel/v3/tracing"
	kratoslog "github.com/go-kratos/kratos/v3/log"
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
	// AddSource 是否输出调用源文件与行号。
	AddSource bool
	// Output 是日志输出目标，默认 stdout。
	Output io.Writer
}

// New 创建带 trace 属性抽取与服务元数据的 slog 日志器。
func New(o Options) *slog.Logger {
	out := o.Output
	if out == nil {
		out = os.Stdout
	}
	level := o.Level
	if level == nil {
		level = slog.LevelInfo
	}
	base := slog.NewTextHandler(out, &slog.HandlerOptions{
		AddSource: o.AddSource,
		Level:     level,
	})
	return kratoslog.NewLogger(base, kratoslog.WithExtractor(tracing.TraceAttrs)).With(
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
