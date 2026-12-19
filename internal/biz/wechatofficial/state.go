package wechatofficial

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// StateStore 是进程内一次性授权 state 存储，并发安全。
// 每个 state 仅在 TTL 内有效，校验后立即删除，防止重放。
type StateStore struct {
	mu     sync.Mutex
	ttl    time.Duration
	now    func() time.Time
	states map[string]time.Time
}

// NewStateStore 创建 state 存储；ttl<=0 时使用默认 10 分钟，now 为空时使用 time.Now。
func NewStateStore(ttl time.Duration, now func() time.Time) *StateStore {
	if ttl <= 0 {
		ttl = DefaultStateTTL
	}
	if now == nil {
		now = time.Now
	}
	return &StateStore{
		ttl:    ttl,
		now:    now,
		states: make(map[string]time.Time),
	}
}

// Create 生成 32 位 hex 随机 state 并记录过期时间。
func (s *StateStore) Create() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	state := hex.EncodeToString(raw)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	// 顺带清理已过期 state，避免内存持续增长。
	for k, exp := range s.states {
		if !now.Before(exp) {
			delete(s.states, k)
		}
	}
	s.states[state] = now.Add(s.ttl)
	return state, nil
}

// Consume 校验 state 是否存在且未过期；无论是否过期，命中后都立即删除，保证一次性。
func (s *StateStore) Consume(state string) bool {
	if state == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.states[state]
	if !ok {
		return false
	}
	delete(s.states, state)
	return s.now().Before(exp)
}
