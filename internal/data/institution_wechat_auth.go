package data

import (
	"context"
	"strings"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entwechatauth "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionwechatauth"
)

func toBizInstitutionWechatAuth(po *ent.InstitutionWechatAuth) *institutionbiz.InstitutionWechatAuth {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionWechatAuth{
		ID:            po.ID,
		InstitutionID: po.InstitutionID,
		AccountID:     po.AccountID,
		AppID:         po.AppID,
		OpenID:        po.Openid,
		UnionID:       po.UnionID,
		Nickname:      po.Nickname,
		AvatarURL:     po.AvatarURL,
		CreatedAt:     po.CreatedAt,
		UpdatedAt:     po.UpdatedAt,
	}
}

type institutionWechatAuthRepo struct {
	data *Data
}

// NewInstitutionWechatAuthRepo 创建机构微信收款授权仓储。
func NewInstitutionWechatAuthRepo(data *Data) institutionbiz.InstitutionWechatAuthRepo {
	return &institutionWechatAuthRepo{data: data}
}

func (r *institutionWechatAuthRepo) ListByInstitution(ctx context.Context, institutionID uuid.UUID) ([]*institutionbiz.InstitutionWechatAuth, error) {
	pos, err := r.data.db.InstitutionWechatAuth.Query().
		Where(entwechatauth.InstitutionIDEQ(institutionID)).
		Order(
			entwechatauth.ByCreatedAt(sql.OrderDesc()),
			entwechatauth.ByID(sql.OrderDesc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionWechatAuth, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionWechatAuth(po))
	}
	return out, nil
}

func (r *institutionWechatAuthRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionWechatAuth, error) {
	po, err := r.data.db.InstitutionWechatAuth.Query().Where(entwechatauth.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionWechatAuthNotFound
		}
		return nil, err
	}
	return toBizInstitutionWechatAuth(po), nil
}

func (r *institutionWechatAuthRepo) Upsert(ctx context.Context, in *institutionbiz.InstitutionWechatAuth) (*institutionbiz.InstitutionWechatAuth, error) {
	if in == nil {
		return nil, institutionbiz.ErrInstitutionWechatAuthNotFound
	}
	appID := strings.TrimSpace(in.AppID)
	openID := strings.TrimSpace(in.OpenID)
	existing, err := r.data.db.InstitutionWechatAuth.Query().
		Where(
			entwechatauth.InstitutionIDEQ(in.InstitutionID),
			entwechatauth.AppIDEQ(appID),
			entwechatauth.OpenidEQ(openID),
		).
		Only(ctx)
	if err == nil {
		update := r.data.db.InstitutionWechatAuth.UpdateOneID(existing.ID).
			SetAccountID(in.AccountID)
		if in.UnionID != nil {
			update.SetUnionID(*in.UnionID)
		} else {
			update.ClearUnionID()
		}
		if in.Nickname != nil {
			update.SetNickname(*in.Nickname)
		} else {
			update.ClearNickname()
		}
		if in.AvatarURL != nil {
			update.SetAvatarURL(*in.AvatarURL)
		} else {
			update.ClearAvatarURL()
		}
		po, saveErr := update.Save(ctx)
		if saveErr != nil {
			return nil, saveErr
		}
		return toBizInstitutionWechatAuth(po), nil
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	create := r.data.db.InstitutionWechatAuth.Create().
		SetInstitutionID(in.InstitutionID).
		SetAccountID(in.AccountID).
		SetAppID(appID).
		SetOpenid(openID)
	if in.UnionID != nil {
		create.SetUnionID(*in.UnionID)
	}
	if in.Nickname != nil {
		create.SetNickname(*in.Nickname)
	}
	if in.AvatarURL != nil {
		create.SetAvatarURL(*in.AvatarURL)
	}
	po, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizInstitutionWechatAuth(po), nil
}
