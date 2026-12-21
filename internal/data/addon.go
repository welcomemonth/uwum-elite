package data

import (
	"context"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/addonservice"
)

// toBizAddOnService 将 Ent 的 PO 转换为增值服务领域模型 DO。
func toBizAddOnService(po *ent.AddOnService) *addonbiz.AddOnService {
	return &addonbiz.AddOnService{
		ID:        po.ID,
		Name:      po.Name,
		Price:     po.Price,
		Summary:   po.Summary,
		Detail:    po.Detail,
		Enabled:   po.Enabled,
		CreatedAt: po.CreatedAt,
		UpdatedAt: po.UpdatedAt,
	}
}

// addOnServiceRepo 实现 addonbiz.AddOnServiceRepo。
type addOnServiceRepo struct {
	data *Data
}

// NewAddOnServiceRepo 创建增值服务仓储，返回接口类型以保持依赖倒置。
func NewAddOnServiceRepo(data *Data) addonbiz.AddOnServiceRepo {
	return &addOnServiceRepo{data: data}
}

// FindByID 按主键查询增值服务。
func (r *addOnServiceRepo) FindByID(ctx context.Context, id uuid.UUID) (*addonbiz.AddOnService, error) {
	po, err := r.data.db.AddOnService.Query().Where(addonservice.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, addonbiz.ErrAddOnServiceNotFound
		}
		return nil, err
	}
	return toBizAddOnService(po), nil
}

// ListAddOnServices 按 biz 层传入的 ListOption 查询增值服务列表。
func (r *addOnServiceRepo) ListAddOnServices(ctx context.Context, opts ...biz.ListOption) ([]*addonbiz.AddOnService, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.AddOnService.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy))
	// Limit < 0 表示不分页（如公开增值服务目录需要读取全部启用项），不追加 LIMIT；
	// MySQL 不支持 LIMIT -1，直接传入会触发语法错误。
	if o.Limit >= 0 {
		query = query.Offset(o.Offset).Limit(o.Limit)
	} else if o.Offset > 0 {
		query = query.Offset(o.Offset)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*addonbiz.AddOnService, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizAddOnService(po))
	}
	return list, nil
}

// CreateAddOnService 新增增值服务目录项。
func (r *addOnServiceRepo) CreateAddOnService(ctx context.Context, s *addonbiz.AddOnService) (*addonbiz.AddOnService, error) {
	po, err := r.data.db.AddOnService.Create().
		SetName(s.Name).
		SetPrice(s.Price).
		SetSummary(s.Summary).
		SetDetail(s.Detail).
		SetEnabled(s.Enabled).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizAddOnService(po), nil
}

// UpdateAddOnService 更新增值服务目录项。
func (r *addOnServiceRepo) UpdateAddOnService(ctx context.Context, s *addonbiz.AddOnService) (*addonbiz.AddOnService, error) {
	po, err := r.data.db.AddOnService.UpdateOneID(s.ID).
		SetName(s.Name).
		SetPrice(s.Price).
		SetSummary(s.Summary).
		SetDetail(s.Detail).
		SetEnabled(s.Enabled).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, addonbiz.ErrAddOnServiceNotFound
		}
		return nil, err
	}
	return toBizAddOnService(po), nil
}

// DeleteAddOnService 删除增值服务目录项。
func (r *addOnServiceRepo) DeleteAddOnService(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.AddOnService.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return addonbiz.ErrAddOnServiceNotFound
	}
	return err
}
