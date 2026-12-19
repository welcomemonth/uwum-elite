package server

import (
	"context"
	"log/slog"
	"time"

	lotterybiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	paymentbiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/scheduler"
)

const (
	orderExpiryJobName       = "order_expiry"
	orderExpiryBatchSize     = 100
	lotteryAutoDrawJobName   = "lottery_auto_draw"
	lotteryAutoDrawBatchSize = 100
)

// SchedulerServer 封装进程内调度器并注册系统任务，实现 Kratos transport.Server 生命周期。
type SchedulerServer struct {
	*scheduler.Scheduler
}

// NewSchedulerServer 根据配置创建调度器并注册订单超时回收任务：
//   - status_tick_seconds 控制轮询间隔（默认 60s）；
//   - task_timeout_seconds 控制单任务单轮超时（默认 30s）；
//   - 启动时立即执行一轮（RunOnStart）。
func NewSchedulerServer(
	c *conf.Scheduler,
	logger *slog.Logger,
	payment *paymentbiz.PaymentUsecase,
	lottery *lotterybiz.LotterySessionUsecase,
) (*SchedulerServer, error) {
	tick := scheduler.DefaultTick
	if c != nil && c.GetStatusTickSeconds() > 0 {
		tick = time.Duration(c.GetStatusTickSeconds()) * time.Second
	}
	timeout := scheduler.DefaultTimeout
	if c != nil && c.GetTaskTimeoutSeconds() > 0 {
		timeout = time.Duration(c.GetTaskTimeoutSeconds()) * time.Second
	}
	s := scheduler.New(scheduler.Options{
		Tick:       tick,
		Timeout:    timeout,
		RunOnStart: true,
		Logger:     logger,
	})
	if err := s.Register(orderExpiryJobName, func(ctx context.Context) error {
		_, err := payment.SweepExpiredOrders(ctx, time.Now().UTC(), orderExpiryBatchSize)
		return err
	}); err != nil {
		return nil, err
	}
	if err := s.Register(lotteryAutoDrawJobName, func(ctx context.Context) error {
		_, err := lottery.AutoDrawDueSessions(ctx, time.Now().UTC(), lotteryAutoDrawBatchSize)
		return err
	}); err != nil {
		return nil, err
	}
	return &SchedulerServer{Scheduler: s}, nil
}
