package scheduler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// syncBuffer 是并发安全的日志缓冲，避免测试读取与调度协程写入产生竞态。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", desc)
}

func TestRegisterValidationAndDuplicate(t *testing.T) {
	s := New(Options{})
	if err := s.Register("", func(context.Context) error { return nil }); !errors.Is(err, ErrInvalidJob) {
		t.Fatalf("空任务名应返回 ErrInvalidJob，实际=%v", err)
	}
	if err := s.Register("job", nil); !errors.Is(err, ErrInvalidJob) {
		t.Fatalf("空执行函数应返回 ErrInvalidJob，实际=%v", err)
	}
	if err := s.Register("job-a", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Register("job-b", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Register("job-a", func(context.Context) error { return nil }); !errors.Is(err, ErrDuplicateJob) {
		t.Fatalf("重复任务名应返回 ErrDuplicateJob，实际=%v", err)
	}
	names := s.JobNames()
	if len(names) != 2 || names[0] != "job-a" || names[1] != "job-b" {
		t.Fatalf("任务注册表顺序异常: %v", names)
	}
}

func TestStartRunsOnStartAndTicksAndStopsGracefully(t *testing.T) {
	var buf syncBuffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := New(Options{Tick: 20 * time.Millisecond, Timeout: time.Second, RunOnStart: true, Logger: logger})
	var first, second atomic.Int64
	if err := s.Register("first", func(context.Context) error {
		first.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Register("second", func(context.Context) error {
		second.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startErr := make(chan error, 1)
	go func() { startErr <- s.Start(ctx) }()

	waitFor(t, time.Second, func() bool { return first.Load() >= 1 && second.Load() >= 1 }, "RunOnStart 首轮执行")
	waitFor(t, time.Second, func() bool { return first.Load() >= 2 && second.Load() >= 2 }, "tick 周期执行")

	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err := s.Stop(stopCtx); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}
	select {
	case err := <-startErr:
		if err != nil {
			t.Fatalf("Start 应优雅返回 nil，实际=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Start 未随 Stop 退出")
	}
	// 再次 Stop 幂等；重复 Start 返回 ErrAlreadyStarted
	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("重复 Stop 应幂等: %v", err)
	}
	if err := s.Start(context.Background()); !errors.Is(err, ErrAlreadyStarted) {
		t.Fatalf("重复 Start 应返回 ErrAlreadyStarted，实际=%v", err)
	}
	out := buf.String()
	for _, want := range []string{`event=job.completed`, `job=first`, `job=second`, `elapsed_ms=`} {
		if !strings.Contains(out, want) {
			t.Fatalf("任务完成日志缺少 %q: %s", want, out)
		}
	}
}

func TestJobTimeoutPanicRecoveryAndFailureLogs(t *testing.T) {
	var buf syncBuffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := New(Options{Tick: 15 * time.Millisecond, Timeout: 40 * time.Millisecond, Logger: logger})
	var okCount atomic.Int64
	if err := s.Register("panic_job", func(context.Context) error {
		panic("boom")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Register("slow_job", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Register("ok_job", func(context.Context) error {
		okCount.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startErr := make(chan error, 1)
	go func() { startErr <- s.Start(ctx) }()

	waitFor(t, 2*time.Second, func() bool {
		out := buf.String()
		return okCount.Load() >= 2 &&
			strings.Contains(out, "job=panic_job") &&
			strings.Contains(out, "panic: boom") &&
			strings.Contains(out, "job=slow_job") &&
			strings.Contains(out, "context deadline exceeded") &&
			strings.Contains(out, "job=ok_job")
	}, "超时/panic 日志与后续任务继续执行")

	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err := s.Stop(stopCtx); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}
	select {
	case err := <-startErr:
		if err != nil {
			t.Fatalf("Start 返回异常: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Start 未退出")
	}
	out := buf.String()
	if !strings.Contains(out, `event=job.failed`) || !strings.Contains(out, "elapsed_ms=") {
		t.Fatalf("失败日志缺少结构化字段: %s", out)
	}
	if !strings.Contains(out, "stack=") {
		t.Fatalf("panic 日志应包含堆栈: %s", out)
	}
}

func TestStopWaitsForRunningJob(t *testing.T) {
	s := New(Options{Tick: 10 * time.Millisecond, Timeout: 2 * time.Second, RunOnStart: true})
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	if err := s.Register("blocking", func(ctx context.Context) error {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	startErr := make(chan error, 1)
	go func() { startErr <- s.Start(ctx) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("任务未启动")
	}

	stopDone := make(chan error, 1)
	go func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		stopDone <- s.Stop(stopCtx)
	}()
	select {
	case err := <-stopDone:
		t.Fatalf("Stop 不应在运行中任务结束前返回: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Stop 失败: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop 未在任务结束后返回")
	}
	select {
	case err := <-startErr:
		if err != nil {
			t.Fatalf("Start 返回异常: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Start 未退出")
	}
}

func TestStopTimeoutAndStopBeforeStart(t *testing.T) {
	// Stop 超时返回 ctx.Err()
	s := New(Options{Tick: 10 * time.Millisecond, Timeout: 5 * time.Second, RunOnStart: true})
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	if err := s.Register("stuck", func(ctx context.Context) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Start(context.Background()) }()
	<-started
	stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := s.Stop(stopCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop 超时应返回 DeadlineExceeded，实际=%v", err)
	}

	// 未 Start 时 Stop 直接返回
	s2 := New(Options{})
	if err := s2.Stop(context.Background()); err != nil {
		t.Fatalf("未启动 Stop 应返回 nil: %v", err)
	}
}
