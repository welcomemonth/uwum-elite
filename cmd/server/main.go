package main

import (
	"errors"
	"flag"
	"log/slog"
	"os"

	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/server"
	"github.com/welcomemonth/uwum-elite/pkg/logging"

	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/config"
	"github.com/go-kratos/kratos/v3/config/env"
	"github.com/go-kratos/kratos/v3/config/file"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"
	"github.com/joho/godotenv"

	_ "go.uber.org/automaxprocs"
)

// go build -ldflags "-X main.Version=x.y.z"
var (
	// Name is the name of the compiled software.
	Name string
	// Version is the version of the compiled software.
	Version string
	// flagconf is the config flag.
	flagconf string

	id, _ = os.Hostname()
)

func init() {
	flag.StringVar(&flagconf, "conf", "../../configs", "config path, eg: -conf config.yaml")
}

func newApp(logger *slog.Logger, gs *grpc.Server, hs *http.Server, scheduler *server.SchedulerServer) *kratos.App {
	return kratos.New(
		kratos.ID(id),
		kratos.Name(Name),
		kratos.Version(Version),
		kratos.Metadata(map[string]string{}),
		kratos.Logger(logger),
		kratos.Server(
			gs,
			hs,
			scheduler,
		),
	)
}

func main() {
	flag.Parse()
	// 加载工作目录下的 .env（若存在）：仅填充未设置的变量，进程环境优先；
	// 需在配置加载和 Wire 装配前执行，确保各数据源能读到环境变量。
	if err := godotenv.Load(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		panic(err)
	}
	c := config.New(
		config.WithSource(
			file.NewSource(flagconf),
			env.NewSource("KRATOS"),
		),
	)
	defer c.Close()

	if err := c.Load(); err != nil {
		panic(err)
	}

	var bc conf.Bootstrap
	if err := c.Scan(&bc); err != nil {
		panic(err)
	}

	level, err := logging.ParseLevel(bc.GetLog().GetLevel())
	if err != nil {
		panic(err)
	}
	format, err := logging.ParseFormat(bc.GetLog().GetFormat())
	if err != nil {
		panic(err)
	}
	// 日志只写 stdout/stderr：生产用 json，本地调试用 console（附带 caller）
	logger := logging.Setup(logging.Options{
		ServiceID:      id,
		ServiceName:    Name,
		ServiceVersion: Version,
		Level:          level,
		Format:         format,
		AddSource:      format == logging.FormatConsole,
	})

	app, cleanup, err := wireApp(bc.GetServer(), bc.GetData(), bc.GetScheduler(), bc.GetApp(), bc.GetWechatPay(), bc.GetWechatOfficial(), bc.GetWechatMiniapp(), bc.GetSms(), bc.GetRateLimit(), logger)
	if err != nil {
		panic(err)
	}
	defer cleanup()

	// start and wait for stop signal
	if err := app.Run(); err != nil {
		panic(err)
	}
}
