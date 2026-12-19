package admin

import (
	"strings"
	"sync"
	"time"
)

// 登录失败锁定默认参数（与 API 文档一致：连续 5 次密码错误锁定 15 分钟）。
const (
	DefaultMaxLoginFailures   = 5
	DefaultLoginLockDuration  = 15 * time.Minute
	DefaultLoginFailureWindow = 15 * time.Minute
	// DefaultIPMaxFailures 是单 IP 跨账号失败的辅助锁定阈值。
	DefaultIPMaxFailures   = 20
	DefaultIPFailureWindow = 15 * time.Minute
)

// LockoutPolicy 描述账号与 IP 维度的登录失败锁定策略。
type LockoutPolicy struct {
	MaxFailures     int
	LockDuration    time.Duration
	FailureWindow   time.Duration
	IPMaxFailures   int
	IPFailureWindow time.Duration
}

// DefaultLockoutPolicy 返回默认锁定策略。
func DefaultLockoutPolicy() LockoutPolicy {
	return LockoutPolicy{
		MaxFailures:     DefaultMaxLoginFailures,
		LockDuration:    DefaultLoginLockDuration,
		FailureWindow:   DefaultLoginFailureWindow,
		IPMaxFailures:   DefaultIPMaxFailures,
		IPFailureWindow: DefaultIPFailureWindow,
	}
}

type failureState struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

// LoginLockout 是并发安全、带过期的内存登录失败锁定器。
// 账号维度为主规则；IP 维度为跨账号暴力尝试的辅助规则。
type LoginLockout struct {
	mu       sync.Mutex
	policy   LockoutPolicy
	now      func() time.Time
	accounts map[string]*failureState
	ips      map[string]*failureState
}

// NewLoginLockout 创建登录锁定器；now 为空时使用 time.Now。
func NewLoginLockout(policy LockoutPolicy, now func() time.Time) *LoginLockout {
	if policy.MaxFailures <= 0 {
		policy.MaxFailures = DefaultMaxLoginFailures
	}
	if policy.LockDuration <= 0 {
		policy.LockDuration = DefaultLoginLockDuration
	}
	if policy.FailureWindow <= 0 {
		policy.FailureWindow = DefaultLoginFailureWindow
	}
	if policy.IPMaxFailures <= 0 {
		policy.IPMaxFailures = DefaultIPMaxFailures
	}
	if policy.IPFailureWindow <= 0 {
		policy.IPFailureWindow = DefaultIPFailureWindow
	}
	if now == nil {
		now = time.Now
	}
	return &LoginLockout{
		policy:   policy,
		now:      now,
		accounts: make(map[string]*failureState),
		ips:      make(map[string]*failureState),
	}
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// CheckAccount 判断账号当前是否处于锁定状态及剩余时间。
func (l *LoginLockout) CheckAccount(username string) (bool, time.Duration) {
	key := normalizeUsername(username)
	if key == "" {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.checkLocked(l.accounts, key, l.policy.FailureWindow)
}

// CheckIP 判断 IP 当前是否处于辅助锁定状态及剩余时间。
func (l *LoginLockout) CheckIP(ip string) (bool, time.Duration) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.checkLocked(l.ips, ip, l.policy.IPFailureWindow)
}

func (l *LoginLockout) checkLocked(store map[string]*failureState, key string, window time.Duration) (bool, time.Duration) {
	state, ok := store[key]
	if !ok {
		return false, 0
	}
	now := l.now()
	if state.lockedUntil.After(now) {
		return true, state.lockedUntil.Sub(now)
	}
	if !state.lockedUntil.IsZero() {
		// 锁定已过期，清零计数。
		delete(store, key)
		return false, 0
	}
	if !state.windowStart.IsZero() && now.Sub(state.windowStart) >= window {
		delete(store, key)
	}
	return false, 0
}

// RecordFailure 记录一次登录失败，返回账号/IP 是否被锁定及剩余锁定时间。
func (l *LoginLockout) RecordFailure(username, ip string) (accountLocked, ipLocked bool, remaining time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	key := normalizeUsername(username)
	if key != "" {
		state := l.getState(l.accounts, key, now, l.policy.FailureWindow)
		if state.lockedUntil.After(now) {
			accountLocked = true
			remaining = state.lockedUntil.Sub(now)
		} else {
			if state.failures == 0 {
				state.windowStart = now
			}
			state.failures++
			if state.failures >= l.policy.MaxFailures {
				state.lockedUntil = now.Add(l.policy.LockDuration)
				accountLocked = true
				remaining = l.policy.LockDuration
			}
		}
	}

	if ip = strings.TrimSpace(ip); ip != "" {
		state := l.getState(l.ips, ip, now, l.policy.IPFailureWindow)
		if state.lockedUntil.After(now) {
			ipLocked = true
			if remaining <= 0 || state.lockedUntil.Sub(now) > remaining {
				remaining = state.lockedUntil.Sub(now)
			}
		} else {
			if state.failures == 0 {
				state.windowStart = now
			}
			state.failures++
			if state.failures >= l.policy.IPMaxFailures {
				state.lockedUntil = now.Add(l.policy.LockDuration)
				ipLocked = true
				if remaining <= 0 {
					remaining = l.policy.LockDuration
				}
			}
		}
	}
	return accountLocked, ipLocked, remaining
}

// Reset 在登录成功后清零该账号与 IP 的失败计数。
func (l *LoginLockout) Reset(username, ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if key := normalizeUsername(username); key != "" {
		delete(l.accounts, key)
	}
	if ip = strings.TrimSpace(ip); ip != "" {
		delete(l.ips, ip)
	}
}

// getState 获取或创建失败状态，并处理窗口过期与容量清理。
func (l *LoginLockout) getState(store map[string]*failureState, key string, now time.Time, window time.Duration) *failureState {
	if state, ok := store[key]; ok {
		lockExpired := !state.lockedUntil.IsZero() && !state.lockedUntil.After(now)
		windowExpired := !state.lockedUntil.After(now) && !state.windowStart.IsZero() && now.Sub(state.windowStart) >= window
		if lockExpired || windowExpired {
			// 锁定或失败窗口已过期，重新计数。
			delete(store, key)
		} else {
			return state
		}
	}
	if len(store) > 2048 {
		l.pruneLocked(store, now)
	}
	state := &failureState{}
	store[key] = state
	return state
}

func (l *LoginLockout) pruneLocked(store map[string]*failureState, now time.Time) {
	for key, state := range store {
		if state.lockedUntil.After(now) {
			continue
		}
		if now.Sub(state.windowStart) >= l.policy.FailureWindow {
			delete(store, key)
		}
	}
}
