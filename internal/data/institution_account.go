package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entinstitutionaccount "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionaccount"
)

// toBizInstitutionAccount 将 Ent 的 PO 转换为机构账号领域模型 DO。
func toBizInstitutionAccount(po *ent.InstitutionAccount) *institutionbiz.InstitutionAccount {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionAccount{
		ID:              po.ID,
		InstitutionID:   po.InstitutionID,
		LoginPhone:      po.LoginPhone,
		PasswordHash:    po.PasswordHash,
		DisplayName:     po.DisplayName,
		Status:          po.Status,
		LastLoginAt:     po.LastLoginAt,
		WechatAppID:     po.WechatAppID,
		WechatOpenID:    po.WechatOpenid,
		WechatUnionID:   po.WechatUnionID,
		WechatNickname:  po.WechatNickname,
		WechatAvatarURL: po.WechatAvatarURL,
		WechatBoundAt:   po.WechatBoundAt,
		CreatedAt:       po.CreatedAt,
		UpdatedAt:       po.UpdatedAt,
	}
}

// FindByWechat 按 (app_id, openid) 查询已绑定微信的机构账号。
func (r *institutionAccountRepo) FindByWechat(ctx context.Context, appID, openid string) (*institutionbiz.InstitutionAccount, error) {
	po, err := r.data.db.InstitutionAccount.Query().
		Where(
			entinstitutionaccount.WechatAppIDEQ(strings.TrimSpace(appID)),
			entinstitutionaccount.WechatOpenidEQ(strings.TrimSpace(openid)),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionAccount(po), nil
}

// UpdateWechatBinding 更新或清除机构账号的微信绑定信息；binding 为 nil 时清空。
func (r *institutionAccountRepo) UpdateWechatBinding(ctx context.Context, id uuid.UUID, b *institutionbiz.WechatBinding) (*institutionbiz.InstitutionAccount, error) {
	update := r.data.db.InstitutionAccount.UpdateOneID(id)
	if b == nil {
		update.
			ClearWechatAppID().
			ClearWechatOpenid().
			ClearWechatUnionID().
			ClearWechatNickname().
			ClearWechatAvatarURL().
			ClearWechatBoundAt()
	} else {
		update.
			SetWechatAppID(strings.TrimSpace(b.AppID)).
			SetWechatOpenid(strings.TrimSpace(b.OpenID))
		if b.UnionID != nil {
			update.SetWechatUnionID(*b.UnionID)
		} else {
			update.ClearWechatUnionID()
		}
		if b.Nickname != nil {
			update.SetWechatNickname(*b.Nickname)
		} else {
			update.ClearWechatNickname()
		}
		if b.AvatarURL != nil {
			update.SetWechatAvatarURL(*b.AvatarURL)
		} else {
			update.ClearWechatAvatarURL()
		}
		boundAt := b.BoundAt
		if boundAt.IsZero() {
			boundAt = time.Now().UTC()
		}
		update.SetWechatBoundAt(boundAt)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionAccountNotFound
		}
		if ent.IsConstraintError(err) {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "uq_institution_accounts_wechat") || strings.Contains(msg, "wechat_openid") {
				return nil, institutionbiz.ErrInstitutionWechatAlreadyBound
			}
		}
		return nil, err
	}
	return toBizInstitutionAccount(po), nil
}

// mapInstitutionAccountConstraintError 将数据库唯一约束冲突映射为领域错误。
func mapInstitutionAccountConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "login_phone") || strings.Contains(msg, "uq_institution_accounts_phone") {
		return institutionbiz.ErrInstitutionAccountPhoneExists
	}
	return err
}

// institutionAccountRepo 实现 institutionbiz.InstitutionAccountRepo。
type institutionAccountRepo struct {
	data *Data
}

// NewInstitutionAccountRepo 创建机构账号仓储，返回接口类型以保持依赖倒置。
func NewInstitutionAccountRepo(data *Data) institutionbiz.InstitutionAccountRepo {
	return &institutionAccountRepo{data: data}
}

// FindByID 按主键查询机构账号。
func (r *institutionAccountRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionAccount, error) {
	po, err := r.data.db.InstitutionAccount.Query().Where(entinstitutionaccount.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionAccount(po), nil
}

// FindByLoginPhone 按登录手机号查询机构账号。
func (r *institutionAccountRepo) FindByLoginPhone(ctx context.Context, phone string) (*institutionbiz.InstitutionAccount, error) {
	po, err := r.data.db.InstitutionAccount.Query().Where(entinstitutionaccount.LoginPhoneEQ(phone)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionAccount(po), nil
}

// ListAccounts 按 biz 层传入的 ListOption 查询机构账号列表。
func (r *institutionAccountRepo) ListAccounts(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionAccount, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.InstitutionAccount.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionAccount, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionAccount(po))
	}
	return out, nil
}

// CreateAccount 新增机构账号。
func (r *institutionAccountRepo) CreateAccount(ctx context.Context, in *institutionbiz.InstitutionAccount) (*institutionbiz.InstitutionAccount, error) {
	status := in.Status
	if status == "" {
		status = institutionbiz.AccountStatusActive
	}
	po, err := r.data.db.InstitutionAccount.Create().
		SetInstitutionID(in.InstitutionID).
		SetLoginPhone(in.LoginPhone).
		SetPasswordHash(in.PasswordHash).
		SetNillableDisplayName(in.DisplayName).
		SetStatus(status).
		Save(ctx)
	if err != nil {
		return nil, mapInstitutionAccountConstraintError(err)
	}
	return toBizInstitutionAccount(po), nil
}

// UpdateAccount 更新机构账号可写字段（手机号、显示名称、状态、密码哈希）。
func (r *institutionAccountRepo) UpdateAccount(ctx context.Context, in *institutionbiz.InstitutionAccount) (*institutionbiz.InstitutionAccount, error) {
	update := r.data.db.InstitutionAccount.UpdateOneID(in.ID).
		SetLoginPhone(in.LoginPhone)
	if in.DisplayName != nil {
		update.SetDisplayName(*in.DisplayName)
	} else {
		update.ClearDisplayName()
	}
	if in.PasswordHash != "" {
		update.SetPasswordHash(in.PasswordHash)
	}
	if in.Status != "" {
		update.SetStatus(in.Status)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionAccountNotFound
		}
		return nil, mapInstitutionAccountConstraintError(err)
	}
	return toBizInstitutionAccount(po), nil
}

// UpdateLastLogin 更新最近登录时间。
func (r *institutionAccountRepo) UpdateLastLogin(ctx context.Context, id uuid.UUID, now time.Time) error {
	err := r.data.db.InstitutionAccount.UpdateOneID(id).
		SetLastLoginAt(now).
		Exec(ctx)
	if ent.IsNotFound(err) {
		return institutionbiz.ErrInstitutionAccountNotFound
	}
	return err
}
