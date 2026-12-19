// Package scheduler 提供进程内轻量定时调度器：固定 tick 扫描、任务注册表、
// 单任务超时控制、panic 恢复、结构化任务日志与优雅退出。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 默认调度参数。
const (
	DefaultTick    = 60 * time.Second
	DefaultTimeout = 30 * time.Second
)

var (
	// ErrAlreadyStarted 表示调度器已启动，不可重复启动。
	ErrAlreadyStarted = errors.New("scheduler: already started")
	// ErrInvalidJob 表示任务名称或执行函数为空。
	ErrInvalidJob = errors.New("scheduler: invalid job")
	// ErrDuplicateJob 表示任务名称重复注册。
	ErrDuplicateJob = errors.New("scheduler: duplicate job name")
)

// JobFunc 是任务执行函数；ctx 带单任务超时，任务应尊重 ctx 取消。
type JobFunc func(context.Context) error

// Options 是调度器配置。
type Options struct {
	// Tick 是扫描周期，<=0 时使用 DefaultTick。
	Tick time.Duration
	// Timeout 是单任务单轮执行超时，<=0 时使用 DefaultTimeout。
	Timeout time.Duration
	// RunOnStart 为 true 时启动后立即执行一轮任务。
	RunOnStart bool
	// Logger 是结构化日志器，nil 时使用 slog.Default()。
	Logger *slog.Logger
}

type jobEntry struct {
	name string
	run  JobFunc
}

type jobResult struct {
	err   error
	stack string
}

// Scheduler 是并发安全的进程内调度器，实现 Kratos transport.Server 所需的 Start/Stop。
type Scheduler struct {
	tick       time.Duration
	timeout    time.Duration
	runOnStart bool
	logger     *slog.Logger

	mu    sync.RWMutex
	jobs  map[string]jobEntry
	order []string

	started  atomic.Bool
	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// New 创建调度器并填充默认参数。
func New(opts Options) *Scheduler {
	tick := opts.Tick
	if tick <= 0 {
		tick = DefaultTick
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		tick:       tick,
		timeout:    timeout,
		runOnStart: opts.RunOnStart,
		logger:     logger,
		jobs:       make(map[string]jobEntry),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
}

// Register 注册任务；名称必须唯一且非空，执行函数不能为空。
func (s *Scheduler) Register(name string, run JobFunc) error {
	name = strings.TrimSpace(name)
	if name == "" || run == nil {
		return ErrInvalidJob
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[name]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateJob, name)
	}
	s.jobs[name] = jobEntry{name: name, run: run}
	s.order = append(s.order, name)
	return nil
}

// JobNames 按注册顺序返回任务名称列表（便于测试与排查）。
func (s *Scheduler) JobNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.order...)
}

// Start 启动调度循环并阻塞直到 Stop 或 ctx 取消；启动时按 RunOnStart 决定是否先执行一轮。
func (s *Scheduler) Start(ctx context.Context) error {
	if !s.started.CompareAndSwap(false, true) {
		return ErrAlreadyStarted
	}
	defer close(s.doneCh)

	if s.runOnStart {
		s.runAll(ctx)
	}
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.stopCh:
			return nil
		case <-ticker.C:
			s.runAll(ctx)
		}
	}
}

// Stop 发出退出信号并等待当前任务与调度循环优雅结束；超过 ctx 截止时间返回 ctx.Err()。
func (s *Scheduler) Stop(ctx context.Context) error {
	s.stopOnce.Do(func() { close(s.stopCh) })
	if !s.started.Load() {
		return nil
	}
	select {
	case <-s.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Scheduler) snapshotJobs() []jobEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]jobEntry, 0, len(s.order))
	for _, name := range s.order {
		if job, ok := s.jobs[name]; ok {
			out = append(out, job)
		}
	}
	return out
}

// runAll 按注册顺序依次执行全部任务；每个任务独立超时、panic 恢复与日志。
func (s *Scheduler) runAll(ctx context.Context) {
	for _, job := range s.snapshotJobs() {
		if ctx.Err() != nil {
			return
		}
		s.runJob(ctx, job)
	}
}

func (s *Scheduler) runJob(ctx context.Context, job jobEntry) {
	start := time.Now()
	jobCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	resCh := make(chan jobResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				resCh <- jobResult{
					err:   fmt.Errorf("panic: %v", r),
					stack: string(debug.Stack()),
				}
			}
		}()
		resCh <- jobResult{err: job.run(jobCtx)}
	}()

	var res jobResult
	select {
	case res = <-resCh:
	case <-jobCtx.Done():
		res.err = jobCtx.Err()
		if res.err == nil {
			res.err = context.DeadlineExceeded
		}
	}
	elapsed := time.Since(start).Milliseconds()
	if res.err != nil {
		attrs := []any{
			slog.String("event", "job.failed"),
			slog.String("job", job.name),
			slog.String("error", res.err.Error()),
			slog.Int64("elapsed_ms", elapsed),
		}
		if res.stack != "" {
			attrs = append(attrs, slog.String("stack", res.stack))
		}
		s.logger.WarnContext(ctx, "job failed", attrs...)
		return
	}
	s.logger.DebugContext(ctx, "job completed",
		slog.String("event", "job.completed"),
		slog.String("job", job.name),
		slog.Int64("elapsed_ms", elapsed),
	)
}
