package wechatofficial

import (
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestStateStore_ReplayAndExpiry(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	clock := newFakeClock(now)
	store := NewStateStore(10*time.Minute, clock.Now)

	state, err := store.Create()
	if err != nil {
		t.Fatalf("创建 state 失败: %v", err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(state) {
		t.Fatalf("state 应为 32 位 hex，实际=%q", state)
	}
	if !store.Consume(state) {
		t.Fatal("首次消费应成功")
	}
	if store.Consume(state) {
		t.Fatal("重复消费应失败（一次性）")
	}
	if store.Consume("") || store.Consume("not-exist") {
		t.Fatal("空或未知 state 应失败")
	}

	// 过期后不可消费
	expired, err := store.Create()
	if err != nil {
		t.Fatalf("创建 state 失败: %v", err)
	}
	clock.Advance(10 * time.Minute)
	if store.Consume(expired) {
		t.Fatal("过期 state 不应消费成功")
	}
	// 到期前可消费
	valid, err := store.Create()
	if err != nil {
		t.Fatalf("创建 state 失败: %v", err)
	}
	clock.Advance(9*time.Minute + 59*time.Second)
	if !store.Consume(valid) {
		t.Fatal("到期前 state 应可消费")
	}
}

func TestStateStore_UniqueAndConcurrentConsume(t *testing.T) {
	store := NewStateStore(time.Minute, nil)
	seen := make(map[string]struct{})
	for i := 0; i < 100; i++ {
		state, err := store.Create()
		if err != nil {
			t.Fatalf("创建 state 失败: %v", err)
		}
		if _, ok := seen[state]; ok {
			t.Fatalf("state 重复: %s", state)
		}
		seen[state] = struct{}{}
	}

	target, err := store.Create()
	if err != nil {
		t.Fatalf("创建 state 失败: %v", err)
	}
	var success int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if store.Consume(target) {
				atomic.AddInt32(&success, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if success != 1 {
		t.Fatalf("并发消费同一 state 应只有一次成功，实际=%d", success)
	}
}
