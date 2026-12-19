package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/waitlist"
)

// toBizWaitlist 将 Ent 的 PO 转换为候补领域模型 DO。
func toBizWaitlist(po *ent.Waitlist) *waitbiz.Waitlist {
	return &waitbiz.Waitlist{
		ID:                      po.ID,
		EventID:                 po.EventID,
		GroupID:                 po.GroupID,
		UserID:                  po.UserID,
		PlayerID:                po.PlayerID,
		DanceType:               po.DanceType,
		Name:                    po.Name,
		Institution:             po.Institution,
		Phone:                   po.Phone,
		Status:                  waitbiz.WaitlistStatus(po.Status),
		PositionNo:              po.PositionNo,
		ConvertedRegistrationID: po.ConvertedRegistrationID,
		RequestID:               po.RequestID,
		NotifiedAt:              po.NotifiedAt,
		HandledAt:               po.HandledAt,
		CreatedAt:               po.CreatedAt,
		UpdatedAt:               po.UpdatedAt,
	}
}

// mapWaitlistConstraintError 将部分唯一约束冲突映射为领域错误。
func mapWaitlistConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "player_id") || strings.Contains(msg, "waitlists") {
		return waitbiz.ErrWaitlistAlreadyExists
	}
	return err
}

// waitlistRepo 实现 waitbiz.WaitlistRepo。
type waitlistRepo struct {
	data *Data
}

// NewWaitlistRepo 创建候补仓储，返回接口类型以保持依赖倒置。
func NewWaitlistRepo(data *Data) waitbiz.WaitlistRepo {
	return &waitlistRepo{data: data}
}

// FindByID 按主键查询候补记录。
func (r *waitlistRepo) FindByID(ctx context.Context, id uuid.UUID) (*waitbiz.Waitlist, error) {
	po, err := r.data.db.Waitlist.Query().Where(waitlist.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// ListWaitlists 按 biz 层传入的 ListOption 查询候补列表。
func (r *waitlistRepo) ListWaitlists(ctx context.Context, opts ...biz.ListOption) ([]*waitbiz.Waitlist, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.Waitlist.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset)
	// Limit < 0 表示导出等不分页场景
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*waitbiz.Waitlist, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizWaitlist(po))
	}
	return list, nil
}

// CreateWaitlist 在同一事务内计算队列序号（同赛事同报名单元 waiting/notified 最大序号 + 1）并写入。
// 部分唯一约束冲突映射为 ErrWaitlistAlreadyExists。
func (r *waitlistRepo) CreateWaitlist(ctx context.Context, w *waitbiz.Waitlist) (*waitbiz.Waitlist, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	maxPos := 0
	last, err := tx.Waitlist.Query().
		Where(
			waitlist.EventIDEQ(w.EventID),
			waitlist.GroupIDEQ(w.GroupID),
			waitlist.StatusIn(string(waitbiz.StatusWaiting), string(waitbiz.StatusNotified)),
		).
		Order(waitlist.ByPositionNo(sql.OrderDesc())).
		First(ctx)
	if err == nil {
		maxPos = last.PositionNo
	} else if !ent.IsNotFound(err) {
		rollback()
		return nil, err
	}

	po, err := tx.Waitlist.Create().
		SetEventID(w.EventID).
		SetGroupID(w.GroupID).
		SetNillableUserID(w.UserID).
		SetNillablePlayerID(w.PlayerID).
		SetDanceType(w.DanceType).
		SetName(w.Name).
		SetNillableInstitution(w.Institution).
		SetPhone(w.Phone).
		SetStatus(string(w.Status)).
		SetPositionNo(maxPos + 1).
		SetNillableConvertedRegistrationID(w.ConvertedRegistrationID).
		SetNillableRequestID(w.RequestID).
		SetNillableNotifiedAt(w.NotifiedAt).
		SetNillableHandledAt(w.HandledAt).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapWaitlistConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// UpdateWaitlist 更新候补状态与处理时间字段。
func (r *waitlistRepo) UpdateWaitlist(ctx context.Context, w *waitbiz.Waitlist) (*waitbiz.Waitlist, error) {
	update := r.data.db.Waitlist.UpdateOneID(w.ID).
		SetStatus(string(w.Status))

	if w.ConvertedRegistrationID != nil {
		update.SetConvertedRegistrationID(*w.ConvertedRegistrationID)
	} else {
		update.ClearConvertedRegistrationID()
	}
	if w.NotifiedAt != nil {
		update.SetNotifiedAt(*w.NotifiedAt)
	} else {
		update.ClearNotifiedAt()
	}
	if w.HandledAt != nil {
		update.SetHandledAt(*w.HandledAt)
	} else {
		update.ClearHandledAt()
	}
	update.SetUpdatedAt(time.Now())

	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, mapWaitlistConstraintError(err)
	}
	return toBizWaitlist(po), nil
}
