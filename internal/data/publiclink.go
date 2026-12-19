package data

import (
	"context"
	"strings"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
)

// toBizPublicLink 将 Ent 的 PO 转换为公共链接领域模型 DO。
func toBizPublicLink(po *ent.PublicLink) *linkbiz.PublicLink {
	return &linkbiz.PublicLink{
		ID:               po.ID,
		Token:            po.Token,
		Kind:             po.Kind,
		Title:            po.Title,
		AuthPolicy:       po.AuthPolicy,
		Status:           po.Status,
		StartAt:          po.StartAt,
		EndAt:            po.EndAt,
		ShareDesc:        po.ShareDesc,
		ShareImage:       po.ShareImage,
		Config:           po.Config,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapPublicLinkConstraintError 将唯一约束冲突映射为领域错误。
func mapPublicLinkConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	if strings.Contains(err.Error(), "token") {
		return linkbiz.ErrPublicLinkTokenConflict
	}
	return err
}

// publicLinkRepo 实现 linkbiz.PublicLinkRepo。
type publicLinkRepo struct {
	data *Data
}

// NewPublicLinkRepo 创建公共链接仓储，返回接口类型以保持依赖倒置。
func NewPublicLinkRepo(data *Data) linkbiz.PublicLinkRepo {
	return &publicLinkRepo{data: data}
}

// FindByID 按主键查询公共链接。
func (r *publicLinkRepo) FindByID(ctx context.Context, id uuid.UUID) (*linkbiz.PublicLink, error) {
	po, err := r.data.db.PublicLink.Query().Where(publiclink.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, linkbiz.ErrPublicLinkNotFound
		}
		return nil, err
	}
	return toBizPublicLink(po), nil
}

// FindByToken 按 token 查询公共链接。
func (r *publicLinkRepo) FindByToken(ctx context.Context, token string) (*linkbiz.PublicLink, error) {
	po, err := r.data.db.PublicLink.Query().Where(publiclink.TokenEQ(token)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, linkbiz.ErrPublicLinkNotFound
		}
		return nil, err
	}
	return toBizPublicLink(po), nil
}

// ListPublicLinks 按 biz 层传入的 ListOption 查询公共链接列表。
func (r *publicLinkRepo) ListPublicLinks(ctx context.Context, opts ...biz.ListOption) ([]*linkbiz.PublicLink, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.PublicLink.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*linkbiz.PublicLink, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizPublicLink(po))
	}
	return list, nil
}

// CreatePublicLink 新增公共链接，token 冲突映射为 ErrPublicLinkTokenConflict。
func (r *publicLinkRepo) CreatePublicLink(ctx context.Context, l *linkbiz.PublicLink) (*linkbiz.PublicLink, error) {
	po, err := r.data.db.PublicLink.Create().
		SetToken(l.Token).
		SetKind(l.Kind).
		SetNillableTitle(l.Title).
		SetAuthPolicy(l.AuthPolicy).
		SetStatus(l.Status).
		SetNillableStartAt(l.StartAt).
		SetNillableEndAt(l.EndAt).
		SetNillableShareDesc(l.ShareDesc).
		SetNillableShareImage(l.ShareImage).
		SetNillableConfig(l.Config).
		SetNillableCreatedByAdminID(l.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		return nil, mapPublicLinkConstraintError(err)
	}
	return toBizPublicLink(po), nil
}

// UpdatePublicLink 更新公共链接；可空字段为 nil 时显式清空。
func (r *publicLinkRepo) UpdatePublicLink(ctx context.Context, l *linkbiz.PublicLink) (*linkbiz.PublicLink, error) {
	update := r.data.db.PublicLink.UpdateOneID(l.ID)
	update.SetToken(l.Token).SetStatus(l.Status)
	applyPublicLinkString(l.Title,
		func(v string) { update.SetTitle(v) },
		func() { update.ClearTitle() })
	applyPublicLinkString(l.ShareDesc,
		func(v string) { update.SetShareDesc(v) },
		func() { update.ClearShareDesc() })
	applyPublicLinkString(l.ShareImage,
		func(v string) { update.SetShareImage(v) },
		func() { update.ClearShareImage() })
	applyPublicLinkString(l.Config,
		func(v string) { update.SetConfig(v) },
		func() { update.ClearConfig() })
	if l.StartAt != nil {
		update.SetStartAt(*l.StartAt)
	} else {
		update.ClearStartAt()
	}
	if l.EndAt != nil {
		update.SetEndAt(*l.EndAt)
	} else {
		update.ClearEndAt()
	}

	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, linkbiz.ErrPublicLinkNotFound
		}
		return nil, mapPublicLinkConstraintError(err)
	}
	return toBizPublicLink(po), nil
}

// applyPublicLinkString 根据值是否为空执行写入或清空。
func applyPublicLinkString(v *string, set func(string), clear func()) {
	if v == nil {
		clear()
		return
	}
	set(*v)
}
