package data

import (
	"context"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/season"
)

// toBizSeason 将 Ent 的 PO 转换为赛季领域模型 DO。
func toBizSeason(po *ent.Season) *seasonbiz.Season {
	return &seasonbiz.Season{
		ID:         po.ID,
		Name:       po.Name,
		StartDate:  po.StartDate,
		EndDate:    po.EndDate,
		Status:     seasonbiz.SeasonStatus(po.Status),
		GroupRules: po.GroupRules,
		ArchivedAt: po.ArchivedAt,
		CreatedAt:  po.CreatedAt,
		UpdatedAt:  po.UpdatedAt,
	}
}

// seasonRepo 实现 seasonbiz.SeasonRepo，所有读写都在这里完成 DO ↔ PO 转换。
type seasonRepo struct {
	data *Data
}

// NewSeasonRepo 创建赛季仓储，返回接口类型以保持依赖倒置。
func NewSeasonRepo(data *Data) seasonbiz.SeasonRepo {
	return &seasonRepo{data: data}
}

// FindByID 按主键查询赛季，不存在时映射为领域错误 ErrSeasonNotFound。
func (r *seasonRepo) FindByID(ctx context.Context, id uuid.UUID) (*seasonbiz.Season, error) {
	po, err := r.data.db.Season.Query().Where(season.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}
	return toBizSeason(po), nil
}

// ListSeasons 按 biz 层传入的 ListOption 查询赛季列表。
// 过滤与排序条件在 data 层翻译成 Ent 查询。
func (r *seasonRepo) ListSeasons(ctx context.Context, opts ...biz.ListOption) ([]*seasonbiz.Season, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.Season.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy))
	// Limit < 0 表示不分页（如公开配置聚合需要读取全部赛季），不追加 LIMIT；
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
	seasons := make([]*seasonbiz.Season, 0, len(pos))
	for _, po := range pos {
		seasons = append(seasons, toBizSeason(po))
	}
	return seasons, nil
}

// CreateSeason 新增赛季，可空时间字段使用 SetNillable 写入。
func (r *seasonRepo) CreateSeason(ctx context.Context, s *seasonbiz.Season) (*seasonbiz.Season, error) {
	po, err := r.data.db.Season.Create().
		SetName(s.Name).
		SetNillableStartDate(s.StartDate).
		SetNillableEndDate(s.EndDate).
		SetStatus(string(s.Status)).
		SetGroupRules(s.GroupRules).
		SetNillableArchivedAt(s.ArchivedAt).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizSeason(po), nil
}

// UpdateSeason 更新赛季基础信息。
// 可空时间字段为 nil 时需要显式 Clear，否则旧值不会被清掉。
func (r *seasonRepo) UpdateSeason(ctx context.Context, s *seasonbiz.Season) (*seasonbiz.Season, error) {
	update := r.data.db.Season.UpdateOneID(s.ID).
		SetName(s.Name).
		SetStatus(string(s.Status)).
		SetGroupRules(s.GroupRules)

	// 开始日期：有值则写入，无值则清空
	if s.StartDate != nil {
		update.SetStartDate(*s.StartDate)
	} else {
		update.ClearStartDate()
	}
	// 结束日期：有值则写入，无值则清空
	if s.EndDate != nil {
		update.SetEndDate(*s.EndDate)
	} else {
		update.ClearEndDate()
	}
	// 归档时间：有值则写入，无值则清空
	if s.ArchivedAt != nil {
		update.SetArchivedAt(*s.ArchivedAt)
	} else {
		update.ClearArchivedAt()
	}

	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}
	return toBizSeason(po), nil
}

// DeleteSeason 物理删除赛季。调用方（biz）已限制只有 upcoming 状态可删除。
func (r *seasonRepo) DeleteSeason(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.Season.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return seasonbiz.ErrSeasonNotFound
	}
	return err
}

// ActivateSeason 在同一个事务里完成两件事：
//  1. 将当前处于 active 的其他赛季归档（写入 archived_at）；
//  2. 将目标赛季置为 active。
//
// 配合数据库的部分唯一索引 uq_seasons_single_active，保证同一时间最多一个 active 赛季。
func (r *seasonRepo) ActivateSeason(ctx context.Context, id uuid.UUID, now time.Time) (*seasonbiz.Season, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	// 出错时回滚，成功提交后 Rollback 无副作用（可忽略错误）
	rollback := func() { _ = tx.Rollback() }

	// 确认目标赛季存在
	if _, err := tx.Season.Query().Where(season.IDEQ(id)).Only(ctx); err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}

	// 归档此前处于 active 状态的其他赛季
	if _, err := tx.Season.Update().
		Where(
			season.StatusEQ(string(seasonbiz.SeasonStatusActive)),
			season.IDNEQ(id),
		).
		SetStatus(string(seasonbiz.SeasonStatusArchived)).
		SetArchivedAt(now).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}

	// 将目标赛季置为 active，并清空可能残留的归档时间
	po, err := tx.Season.UpdateOneID(id).
		SetStatus(string(seasonbiz.SeasonStatusActive)).
		ClearArchivedAt().
		Save(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizSeason(po), nil
}

// ArchiveSeason 将目标赛季置为 archived 并记录归档时间。
func (r *seasonRepo) ArchiveSeason(ctx context.Context, id uuid.UUID, now time.Time) (*seasonbiz.Season, error) {
	po, err := r.data.db.Season.UpdateOneID(id).
		SetStatus(string(seasonbiz.SeasonStatusArchived)).
		SetArchivedAt(now).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}
	return toBizSeason(po), nil
}
