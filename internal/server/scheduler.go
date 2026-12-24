package server

import (
	"context"
	"log/slog"
	"time"

	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	lotterybiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	paymentbiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/scheduler"
)

const (
	commissionSettlementJobName   = "commission_settlement"
	eventAutoTransitionJobName    = "event_auto_transition"
	eventAutoTransitionBatchSize  = 100
	orderExpiryJobName            = "order_expiry"
	orderExpiryBatchSize          = 100
	lotteryAutoDrawJobName        = "lottery_auto_draw"
	lotteryAutoDrawBatchSize      = 100
	refundWatchdogJobName         = "refund_watchdog"
	refundWatchdogBatchSize       = 100
	defaultRefundWatchdogMinute   = 10
	materialCleanupJobName        = "material_cleanup"
	materialCleanupBatchSize      = 100
	defaultMaterialCleanupDelayHr = 72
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
	refund *refundbiz.RefundTicketUsecase,
	material *materialbiz.MaterialCleanupUsecase,
	eventAuto *eventbiz.EventAutoTransitionUsecase,
	commission *institutionbiz.CommissionUsecase,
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
	if err := s.Register(eventAutoTransitionJobName, func(ctx context.Context) error {
		_, err := eventAuto.RunEventAutoTransition(ctx, time.Now().UTC(), eventAutoTransitionBatchSize)
		return err
	}); err != nil {
		return nil, err
	}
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
	watchdogMinutes := defaultRefundWatchdogMinute
	if c != nil && c.GetRefundWatchdogMinutes() > 0 {
		watchdogMinutes = int(c.GetRefundWatchdogMinutes())
	}
	watchdogStaleAfter := time.Duration(watchdogMinutes) * time.Minute
	if err := s.Register(refundWatchdogJobName, func(ctx context.Context) error {
		_, err := refund.RunRefundWatchdog(ctx, time.Now().UTC(), watchdogStaleAfter, refundWatchdogBatchSize)
		return err
	}); err != nil {
		return nil, err
	}
	cleanupDelayHours := defaultMaterialCleanupDelayHr
	if c != nil && c.GetMaterialCleanupDelayHours() > 0 {
		cleanupDelayHours = int(c.GetMaterialCleanupDelayHours())
	}
	cleanupDelay := time.Duration(cleanupDelayHours) * time.Hour
	if err := s.Register(materialCleanupJobName, func(ctx context.Context) error {
		_, err := material.RunMaterialCleanup(ctx, time.Now().UTC(), cleanupDelay, materialCleanupBatchSize)
		return err
	}); err != nil {
		return nil, err
	}
	// 结算已结束赛事的待结算佣金（默认窗口 0 立即生效；启动时也会执行一轮用于结清历史 pending）
	if commission != nil {
		if err := s.Register(commissionSettlementJobName, func(ctx context.Context) error {
			_, err := commission.SettleEligibleCommissions(ctx, nil, nil)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return &SchedulerServer{Scheduler: s}, nil
}
