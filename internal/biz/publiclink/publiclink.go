package publiclink

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"math/big"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// 链接类型枚举。
const (
	KindLottery     = "lottery"
	KindAudioReview = "audio_review"
)

// 授权策略枚举。
const (
	AuthPolicyNone        = "none"
	AuthPolicyWechatOAuth = "wechat_oauth"
)

// 链接状态枚举。
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// token 生成参数：20 位字母数字（满足文档 16 位以上要求）。
const (
	tokenLength     = 20
	tokenAlphabet   = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	maxTokenAttempt = 5
)

// PublicLink 是公共访问链接领域模型。
type PublicLink struct {
	ID               uuid.UUID
	Token            string
	Kind             string
	Title            *string
	AuthPolicy       string
	Status           string
	StartAt          *time.Time
	EndAt            *time.Time
	ShareDesc        *string
	ShareImage       *string
	Config           *string
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// PublicLinkRepo 是公共链接的持久化接口，由 data 层实现。
type PublicLinkRepo interface {
	FindByID(context.Context, uuid.UUID) (*PublicLink, error)
	FindByToken(context.Context, string) (*PublicLink, error)
	ListPublicLinks(context.Context, ...biz.ListOption) ([]*PublicLink, error)
	CreatePublicLink(context.Context, *PublicLink) (*PublicLink, error)
	UpdatePublicLink(context.Context, *PublicLink) (*PublicLink, error)
}

// PublicLinkUsecase 负责公共链接的业务规则。
type PublicLinkUsecase struct {
	repo PublicLinkRepo
}

// NewPublicLinkUsecase 创建公共链接用例。
func NewPublicLinkUsecase(repo PublicLinkRepo) *PublicLinkUsecase {
	return &PublicLinkUsecase{repo: repo}
}

// ListPublicLinks 按给定的过滤、排序、分页条件查询公共链接列表。
func (uc *PublicLinkUsecase) ListPublicLinks(ctx context.Context, opts ...biz.ListOption) ([]*PublicLink, error) {
	return uc.repo.ListPublicLinks(ctx, opts...)
}

// GetPublicLink 按 ID 查询公共链接。
func (uc *PublicLinkUsecase) GetPublicLink(ctx context.Context, id uuid.UUID) (*PublicLink, error) {
	return uc.repo.FindByID(ctx, id)
}

// ResolvePublicLink 按 token 解析可用链接：须为 active 且当前时间在有效期内。
func (uc *PublicLinkUsecase) ResolvePublicLink(ctx context.Context, token string) (*PublicLink, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrPublicLinkNotFound
	}
	link, err := uc.repo.FindByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	if link.Status != StatusActive {
		return nil, ErrPublicLinkDisabled
	}
	now := time.Now().UTC()
	if link.StartAt != nil && now.Before(*link.StartAt) {
		return nil, ErrPublicLinkExpired
	}
	if link.EndAt != nil && now.After(*link.EndAt) {
		return nil, ErrPublicLinkExpired
	}
	return link, nil
}

// CreatePublicLink 创建公共链接：按 kind 校验/补全授权策略，生成唯一 token。
func (uc *PublicLinkUsecase) CreatePublicLink(ctx context.Context, l *PublicLink) (*PublicLink, error) {
	if l == nil {
		return nil, invalidPublicLinkParam("公共链接信息不能为空")
	}
	switch l.Kind {
	case KindLottery, KindAudioReview:
	default:
		return nil, invalidPublicLinkParam("链接类型必须是 lottery、audio_review 之一")
	}
	defaultPolicy := AuthPolicyNone
	if l.Kind == KindLottery {
		defaultPolicy = AuthPolicyWechatOAuth
	}
	if l.AuthPolicy == "" {
		l.AuthPolicy = defaultPolicy
	}
	if l.AuthPolicy != defaultPolicy {
		return nil, invalidPublicLinkParam("链接类型 %s 的授权策略必须为 %s", l.Kind, defaultPolicy)
	}
	if err := normalizeAndValidateLink(l); err != nil {
		return nil, err
	}
	l.Status = StatusActive

	for i := 0; i < maxTokenAttempt; i++ {
		token, err := generateToken()
		if err != nil {
			return nil, err
		}
		l.Token = token
		created, err := uc.repo.CreatePublicLink(ctx, l)
		if err == nil {
			return created, nil
		}
		if errors.Is(err, ErrPublicLinkTokenConflict) {
			continue
		}
		return nil, err
	}
	return nil, ErrPublicLinkTokenConflict
}

// UpdatePublicLink 更新可编辑字段；kind、授权策略、状态、token 不可通过更新接口修改。
func (uc *PublicLinkUsecase) UpdatePublicLink(ctx context.Context, l *PublicLink) (*PublicLink, error) {
	current, err := uc.repo.FindByID(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	// 保护字段从当前记录继承
	l.Token = current.Token
	l.Kind = current.Kind
	l.AuthPolicy = current.AuthPolicy
	l.Status = current.Status
	l.CreatedByAdminID = current.CreatedByAdminID
	l.CreatedAt = current.CreatedAt
	if err := normalizeAndValidateLink(l); err != nil {
		return nil, err
	}
	return uc.repo.UpdatePublicLink(ctx, l)
}

// DisablePublicLink 停用链接（幂等）。
func (uc *PublicLinkUsecase) DisablePublicLink(ctx context.Context, id uuid.UUID) (*PublicLink, error) {
	return uc.setStatus(ctx, id, StatusDisabled)
}

// EnablePublicLink 重新启用链接（幂等）。
func (uc *PublicLinkUsecase) EnablePublicLink(ctx context.Context, id uuid.UUID) (*PublicLink, error) {
	return uc.setStatus(ctx, id, StatusActive)
}

func (uc *PublicLinkUsecase) setStatus(ctx context.Context, id uuid.UUID, status string) (*PublicLink, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status == status {
		return current, nil
	}
	current.Status = status
	return uc.repo.UpdatePublicLink(ctx, current)
}

// RegeneratePublicLinkToken 重新生成 token，旧 token 立即失效。
func (uc *PublicLinkUsecase) RegenerateToken(ctx context.Context, id uuid.UUID) (*PublicLink, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := 0; i < maxTokenAttempt; i++ {
		token, err := generateToken()
		if err != nil {
			return nil, err
		}
		current.Token = token
		updated, err := uc.repo.UpdatePublicLink(ctx, current)
		if err == nil {
			return updated, nil
		}
		if errors.Is(err, ErrPublicLinkTokenConflict) {
			continue
		}
		return nil, err
	}
	return nil, ErrPublicLinkTokenConflict
}

// normalizeAndValidateLink 归一化可空文本字段并校验 config JSON 与时间窗。
func normalizeAndValidateLink(l *PublicLink) error {
	l.Title = trimLinkString(l.Title)
	l.ShareDesc = trimLinkString(l.ShareDesc)
	l.ShareImage = trimLinkString(l.ShareImage)
	l.Config = trimLinkString(l.Config)
	if l.Config != nil && !json.Valid([]byte(*l.Config)) {
		return invalidPublicLinkParam("config 必须是合法 JSON")
	}
	if l.StartAt != nil && l.EndAt != nil && l.EndAt.Before(*l.StartAt) {
		return invalidPublicLinkParam("结束时间不能早于开始时间")
	}
	return nil
}

// GenerateToken 生成 20 位字母数字随机 token（供 1:1 关联的业务域复用）。
func GenerateToken() (string, error) {
	return generateToken()
}

// generateToken 生成 20 位字母数字随机 token。
func generateToken() (string, error) {
	max := big.NewInt(int64(len(tokenAlphabet)))
	out := make([]byte, tokenLength)
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = tokenAlphabet[n.Int64()]
	}
	return string(out), nil
}

// trimLinkString 去除首尾空白，空串转为 nil。
func trimLinkString(v *string) *string {
	if v == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*v)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}
