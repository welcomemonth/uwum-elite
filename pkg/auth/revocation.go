package auth

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// RevocationStore 维护管理员 token 的吊销状态（内存实现，进程内有效）。
// 管理员停用时按其账号吊销已签发 token；登出时按 jti 精确吊销当前 token。
// 用户 token 与机构 token 不走此存储，避免互相误伤。
type RevocationStore interface {
	// RegisterToken 记录签发出去的 token，便于按账号批量吊销。
	RegisterToken(jti string, adminID uuid.UUID, expiresAt time.Time)
	// RevokeAdminTokens 吊销指定管理员当前进程内已签发的全部 token。
	RevokeAdminTokens(adminID uuid.UUID)
	// RevokeToken 按 jti 吊销单个 token（登出黑名单）。
	RevokeToken(jti string, expiresAt time.Time)
	// IsTokenRevoked 判断 token 是否已被吊销（过期项自动失效）。
	IsTokenRevoked(jti string) bool
}

type issuedToken struct {
	adminID   uuid.UUID
	expiresAt time.Time
}

// MemoryRevocationStore 是并发安全、带过期清理的内存吊销存储。
type MemoryRevocationStore struct {
	mu      sync.Mutex
	now     func() time.Time
	tokens  map[string]issuedToken
	revoked map[string]time.Time
}

// NewMemoryRevocationStore 创建进程内吊销存储。
func NewMemoryRevocationStore() *MemoryRevocationStore {
	return &MemoryRevocationStore{
		now:     time.Now,
		tokens:  make(map[string]issuedToken),
		revoked: make(map[string]time.Time),
	}
}

// NewMemoryRevocationStoreWithClock 创建可注入时钟的吊销存储（供测试使用）。
func NewMemoryRevocationStoreWithClock(now func() time.Time) *MemoryRevocationStore {
	s := NewMemoryRevocationStore()
	if now != nil {
		s.now = now
	}
	return s
}

// RegisterToken 登记已签发 token 与所属管理员。
func (s *MemoryRevocationStore) RegisterToken(jti string, adminID uuid.UUID, expiresAt time.Time) {
	if jti == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.cleanupLocked(now)
	s.tokens[jti] = issuedToken{adminID: adminID, expiresAt: expiresAt}
}

// RevokeAdminTokens 将该管理员已登记的全部 token 加入吊销集合。
func (s *MemoryRevocationStore) RevokeAdminTokens(adminID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.cleanupLocked(now)
	for jti, tok := range s.tokens {
		if tok.adminID == adminID {
			s.revoked[jti] = tok.expiresAt
			delete(s.tokens, jti)
		}
	}
}

// RevokeToken 将单个 token 加入吊销集合。
func (s *MemoryRevocationStore) RevokeToken(jti string, expiresAt time.Time) {
	if jti == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.cleanupLocked(now)
	if expiresAt.IsZero() || expiresAt.Before(now) {
		// 无有效期的 token 默认按 24 小时保留黑名单，避免永不过期。
		expiresAt = now.Add(24 * time.Hour)
	}
	s.revoked[jti] = expiresAt
	delete(s.tokens, jti)
}

// IsTokenRevoked 判断 token 是否在吊销集合中；过期记录会被清理并视为未吊销。
func (s *MemoryRevocationStore) IsTokenRevoked(jti string) bool {
	if jti == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if exp, ok := s.revoked[jti]; ok {
		if now.After(exp) {
			delete(s.revoked, jti)
			return false
		}
		return true
	}
	return false
}

// cleanupLocked 清理已过期的签发记录与吊销记录，调用方需持有锁。
func (s *MemoryRevocationStore) cleanupLocked(now time.Time) {
	for jti, tok := range s.tokens {
		if !tok.expiresAt.IsZero() && now.After(tok.expiresAt) {
			delete(s.tokens, jti)
		}
	}
	for jti, exp := range s.revoked {
		if now.After(exp) {
			delete(s.revoked, jti)
		}
	}
}

var (
	defaultRevocationMu    sync.RWMutex
	defaultRevocationStore RevocationStore = NewMemoryRevocationStore()
)

// DefaultRevocationStore 返回中间件与业务层共用的默认吊销存储。
func DefaultRevocationStore() RevocationStore {
	defaultRevocationMu.RLock()
	defer defaultRevocationMu.RUnlock()
	return defaultRevocationStore
}

// SetDefaultRevocationStore 注入自定义吊销存储（供测试或宿主定制）。
func SetDefaultRevocationStore(store RevocationStore) {
	defaultRevocationMu.Lock()
	defer defaultRevocationMu.Unlock()
	if store == nil {
		store = NewMemoryRevocationStore()
	}
	defaultRevocationStore = store
}
