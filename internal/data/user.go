package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/user"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/userwechatidentity"
)

// toBizUser 将 Ent 的用户 PO 转换为领域模型 DO。
func toBizUser(po *ent.User) *userbiz.User {
	if po == nil {
		return nil
	}
	return &userbiz.User{
		ID:          po.ID,
		UnionID:     po.UnionID,
		Nickname:    po.Nickname,
		AvatarURL:   po.AvatarURL,
		Phone:       po.Phone,
		Status:      po.Status,
		LastLoginAt: po.LastLoginAt,
		CreatedAt:   po.CreatedAt,
		UpdatedAt:   po.UpdatedAt,
	}
}

// toBizWechatIdentity 将 Ent 的微信身份 PO 转换为领域模型 DO。
func toBizWechatIdentity(po *ent.UserWechatIdentity) *userbiz.WechatIdentity {
	if po == nil {
		return nil
	}
	return &userbiz.WechatIdentity{
		ID:        po.ID,
		UserID:    po.UserID,
		AppType:   po.AppType,
		AppID:     po.AppID,
		OpenID:    po.Openid,
		UnionID:   po.UnionID,
		Nickname:  po.Nickname,
		AvatarURL: po.AvatarURL,
		Meta:      po.Meta,
		CreatedAt: po.CreatedAt,
		UpdatedAt: po.UpdatedAt,
	}
}

// mapUserConstraintError 将唯一约束冲突映射为用户域错误。
func mapUserConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "user_wechat_identities") || strings.Contains(msg, "openid") || strings.Contains(msg, "app_id"):
		return userbiz.ErrUserIdentityConflict
	case strings.Contains(msg, "union_id") || strings.Contains(msg, "uq_users_union_id"):
		return userbiz.ErrUserUnionIDConflict
	default:
		return err
	}
}

// userRepo 实现 userbiz.UserRepo。
type userRepo struct {
	data *Data
}

// NewUserRepo 创建用户仓储，返回接口类型以保持依赖倒置。
func NewUserRepo(data *Data) userbiz.UserRepo {
	return &userRepo{data: data}
}

// fillRegistrationCount 回填用户报名次数。
func (r *userRepo) fillRegistrationCount(ctx context.Context, u *userbiz.User) error {
	if u == nil {
		return nil
	}
	count, err := r.data.db.Registration.Query().
		Where(registration.UserIDEQ(u.ID)).
		Count(ctx)
	if err != nil {
		return err
	}
	u.RegistrationCount = count
	return nil
}

// FindByID 按 ID 查询用户并回填报名次数。
func (r *userRepo) FindByID(ctx context.Context, id uuid.UUID) (*userbiz.User, error) {
	po, err := r.data.db.User.Query().Where(user.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, userbiz.ErrUserNotFound
		}
		return nil, err
	}
	out := toBizUser(po)
	if err := r.fillRegistrationCount(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListUsers 按关键词/状态分页查询用户列表，按创建时间倒序。
func (r *userRepo) ListUsers(ctx context.Context, q *userbiz.ListUsersQuery) ([]*userbiz.User, error) {
	query := r.data.db.User.Query()
	if q.Keyword != "" {
		query = query.Where(user.Or(
			user.NicknameContainsFold(q.Keyword),
			user.PhoneContainsFold(q.Keyword),
		))
	}
	if q.Status != "" {
		query = query.Where(user.StatusEQ(q.Status))
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	pos, err := query.
		Order(user.ByCreatedAt(sql.OrderDesc()), user.ByID(sql.OrderDesc())).
		Offset(offset).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*userbiz.User, 0, len(pos))
	for _, po := range pos {
		u := toBizUser(po)
		if err := r.fillRegistrationCount(ctx, u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

// ListIdentities 查询主用户的全部微信子身份（按创建时间升序）。
func (r *userRepo) ListIdentities(ctx context.Context, userID uuid.UUID) ([]*userbiz.WechatIdentity, error) {
	pos, err := r.data.db.UserWechatIdentity.Query().
		Where(userwechatidentity.UserIDEQ(userID)).
		Order(
			userwechatidentity.ByCreatedAt(sql.OrderAsc()),
			userwechatidentity.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*userbiz.WechatIdentity, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizWechatIdentity(po))
	}
	return out, nil
}

// UpdateStatus 更新用户状态（active / blocked）。
func (r *userRepo) UpdateStatus(ctx context.Context, id uuid.UUID, status string) (*userbiz.User, error) {
	po, err := r.data.db.User.UpdateOneID(id).SetStatus(status).Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, userbiz.ErrUserNotFound
		}
		return nil, err
	}
	out := toBizUser(po)
	if err := r.fillRegistrationCount(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdatePhone 更新或清空用户绑定手机号。
func (r *userRepo) UpdatePhone(ctx context.Context, id uuid.UUID, phone *string) (*userbiz.User, error) {
	update := r.data.db.User.UpdateOneID(id)
	if phone != nil {
		update.SetPhone(*phone)
	} else {
		update.ClearPhone()
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, userbiz.ErrUserNotFound
		}
		return nil, err
	}
	out := toBizUser(po)
	if err := r.fillRegistrationCount(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveWechatIdentity 在事务内执行统一身份解析：
// 1. 按 (app_id, openid) 命中子身份 -> 复用主用户，补写 unionid/资料/最近登录；
// 2. 未命中且带 unionid 命中主用户 -> 新增子身份；
// 3. 都未命中 -> 新建主用户与子身份。
func (r *userRepo) ResolveWechatIdentity(ctx context.Context, input *userbiz.WechatIdentityInput, now time.Time) (*userbiz.ResolveResult, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	identPO, identErr := tx.UserWechatIdentity.Query().
		Where(
			userwechatidentity.AppIDEQ(input.AppID),
			userwechatidentity.OpenidEQ(input.OpenID),
		).
		Only(ctx)
	if identErr != nil && !ent.IsNotFound(identErr) {
		rollback()
		return nil, identErr
	}

	// 情况 1：子身份已存在
	if identErr == nil {
		userPO, err := tx.User.Get(ctx, identPO.UserID)
		if err != nil {
			rollback()
			if ent.IsNotFound(err) {
				return nil, userbiz.ErrUserNotFound
			}
			return nil, err
		}
		if userPO.Status == userbiz.StatusBlocked {
			rollback()
			return nil, userbiz.ErrUserBlocked
		}
		userUpdate := tx.User.UpdateOneID(userPO.ID)
		identUpdate := tx.UserWechatIdentity.UpdateOneID(identPO.ID)

		if input.UnionID != nil {
			if userPO.UnionID != nil && *userPO.UnionID != *input.UnionID {
				rollback()
				return nil, userbiz.ErrUserUnionIDConflict
			}
			if identPO.UnionID != nil && *identPO.UnionID != *input.UnionID {
				rollback()
				return nil, userbiz.ErrUserUnionIDConflict
			}
			if userPO.UnionID == nil {
				// 补写 unionid 前检查是否已被其他主用户占用
				occupied, err := tx.User.Query().
					Where(user.UnionIDEQ(*input.UnionID), user.IDNEQ(userPO.ID)).
					Exist(ctx)
				if err != nil {
					rollback()
					return nil, err
				}
				if occupied {
					rollback()
					return nil, userbiz.ErrUserUnionIDConflict
				}
				userUpdate.SetUnionID(*input.UnionID)
			}
			if identPO.UnionID == nil {
				identUpdate.SetUnionID(*input.UnionID)
			}
		}
		if input.Nickname != nil {
			userUpdate.SetNickname(*input.Nickname)
			identUpdate.SetNickname(*input.Nickname)
		}
		if input.AvatarURL != nil {
			userUpdate.SetAvatarURL(*input.AvatarURL)
			identUpdate.SetAvatarURL(*input.AvatarURL)
		}
		if input.Meta != nil {
			identUpdate.SetMeta(*input.Meta)
		}
		userUpdate.SetLastLoginAt(now).SetUpdatedAt(now)
		identUpdate.SetUpdatedAt(now)

		userSaved, err := userUpdate.Save(ctx)
		if err != nil {
			rollback()
			return nil, mapUserConstraintError(err)
		}
		identSaved, err := identUpdate.Save(ctx)
		if err != nil {
			rollback()
			return nil, mapUserConstraintError(err)
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &userbiz.ResolveResult{
			User:          toBizUser(userSaved),
			Identity:      toBizWechatIdentity(identSaved),
			IsNewUser:     false,
			IsNewIdentity: false,
		}, nil
	}

	// 情况 2/3：子身份未命中，先按 unionid 找主用户
	var userPO *ent.User
	isNewUser := false
	if input.UnionID != nil {
		existing, err := tx.User.Query().Where(user.UnionIDEQ(*input.UnionID)).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			rollback()
			return nil, err
		}
		if err == nil {
			userPO = existing
		}
	}
	if userPO != nil {
		if userPO.Status == userbiz.StatusBlocked {
			rollback()
			return nil, userbiz.ErrUserBlocked
		}
		userUpdate := tx.User.UpdateOneID(userPO.ID)
		if input.Nickname != nil {
			userUpdate.SetNickname(*input.Nickname)
		}
		if input.AvatarURL != nil {
			userUpdate.SetAvatarURL(*input.AvatarURL)
		}
		userUpdate.SetLastLoginAt(now).SetUpdatedAt(now)
		userPO, err = userUpdate.Save(ctx)
		if err != nil {
			rollback()
			return nil, mapUserConstraintError(err)
		}
	} else {
		create := tx.User.Create().
			SetNickname("").
			SetAvatarURL("").
			SetStatus(userbiz.StatusActive).
			SetLastLoginAt(now).
			SetCreatedAt(now).
			SetUpdatedAt(now)
		if input.UnionID != nil {
			create.SetUnionID(*input.UnionID)
		}
		if input.Nickname != nil {
			create.SetNickname(*input.Nickname)
		}
		if input.AvatarURL != nil {
			create.SetAvatarURL(*input.AvatarURL)
		}
		userPO, err = create.Save(ctx)
		if err != nil {
			rollback()
			return nil, mapUserConstraintError(err)
		}
		isNewUser = true
	}

	identSaved, err := tx.UserWechatIdentity.Create().
		SetUserID(userPO.ID).
		SetAppType(input.AppType).
		SetAppID(input.AppID).
		SetOpenid(input.OpenID).
		SetNillableUnionID(input.UnionID).
		SetNillableNickname(input.Nickname).
		SetNillableAvatarURL(input.AvatarURL).
		SetNillableMeta(input.Meta).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapUserConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &userbiz.ResolveResult{
		User:          toBizUser(userPO),
		Identity:      toBizWechatIdentity(identSaved),
		IsNewUser:     isNewUser,
		IsNewIdentity: true,
	}, nil
}
