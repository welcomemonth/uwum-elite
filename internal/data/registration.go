package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
)

// toBizRegistration 将 Ent 的 PO 转换为报名单领域模型 DO。
func toBizRegistration(po *ent.Registration) *regbiz.Registration {
	return &regbiz.Registration{
		ID:               po.ID,
		EventID:          po.EventID,
		GroupID:          po.GroupID,
		PlayerID:         po.PlayerID,
		UserID:           po.UserID,
		Level:            po.Level,
		DanceType:        po.DanceType,
		ContactPhone:     po.ContactPhone,
		Status:           regbiz.RegistrationStatus(po.Status),
		Source:           po.Source,
		CreatedByAdminID: po.CreatedByAdminID,
		SubmittedAt:      po.SubmittedAt,
		ConfirmedAt:      po.ConfirmedAt,
		CanceledAt:       po.CanceledAt,
		WithdrawnAt:      po.WithdrawnAt,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapRegistrationConstraintError 将唯一约束冲突映射为领域错误。
// SQLite/MySQL 的错误消息包含列名，可据此区分组别冲突与级别冲突。
func mapRegistrationConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "group_id"):
		return regbiz.ErrRegistrationGroupConflict
	case strings.Contains(msg, "level"):
		return regbiz.ErrRegistrationLevelConflict
	default:
		return err
	}
}

// registrationRepo 实现 regbiz.RegistrationRepo。
type registrationRepo struct {
	data *Data
}

// NewRegistrationRepo 创建报名单仓储，返回接口类型以保持依赖倒置。
func NewRegistrationRepo(data *Data) regbiz.RegistrationRepo {
	return &registrationRepo{data: data}
}

// FindByID 按主键查询报名单。
func (r *registrationRepo) FindByID(ctx context.Context, id uuid.UUID) (*regbiz.Registration, error) {
	po, err := r.data.db.Registration.Query().Where(registration.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, regbiz.ErrRegistrationNotFound
		}
		return nil, err
	}
	return toBizRegistration(po), nil
}

// ListRegistrations 按 biz 层传入的 ListOption 查询报名单列表。
func (r *registrationRepo) ListRegistrations(ctx context.Context, opts ...biz.ListOption) ([]*regbiz.Registration, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Registration.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*regbiz.Registration, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizRegistration(po))
	}
	return list, nil
}

// CreateRegistration 在同一事务内完成：
// 1. 校验组别存在、启用且有名额；
// 2. 检查进行中报名唯一性（组别、级别）；
// 3. 原子条件 UPDATE 占用名额；
// 4. 写入报名单；任一步失败整体回滚，名额不会泄漏。
func (r *registrationRepo) CreateRegistration(ctx context.Context, reg *regbiz.Registration) (*regbiz.Registration, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	group, err := tx.EventGroup.Query().Where(eventgroup.IDEQ(reg.GroupID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventGroupNotFound
		}
		return nil, err
	}
	if group.EventID != reg.EventID {
		rollback()
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		rollback()
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if group.Taken >= group.Quota {
		rollback()
		return nil, eventbiz.ErrEventGroupFull
	}

	inFlight := []string{string(regbiz.StatusPendingPayment), string(regbiz.StatusActive)}
	// 同一报名单元重复
	groupDup, err := tx.Registration.Query().
		Where(
			registration.EventIDEQ(reg.EventID),
			registration.PlayerIDEQ(reg.PlayerID),
			registration.GroupIDEQ(reg.GroupID),
			registration.StatusIn(inFlight...),
		).
		Exist(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if groupDup {
		rollback()
		return nil, regbiz.ErrRegistrationGroupConflict
	}
	// 同一赛事同一选手同一组别级别重复
	levelDup, err := tx.Registration.Query().
		Where(
			registration.EventIDEQ(reg.EventID),
			registration.PlayerIDEQ(reg.PlayerID),
			registration.LevelEQ(reg.Level),
			registration.StatusIn(inFlight...),
		).
		Exist(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if levelDup {
		rollback()
		return nil, regbiz.ErrRegistrationLevelConflict
	}

	// 原子条件占用名额：taken < quota 且 enabled = true
	affected, err := tx.EventGroup.Update().
		Where(
			eventgroup.IDEQ(group.ID),
			eventgroup.EnabledEQ(true),
			takenLessThanQuota(),
		).
		AddTaken(1).
		SetUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if affected == 0 {
		rollback()
		return nil, eventbiz.ErrEventGroupFull
	}

	create := tx.Registration.Create().
		SetEventID(reg.EventID).
		SetGroupID(reg.GroupID).
		SetPlayerID(reg.PlayerID).
		SetNillableUserID(reg.UserID).
		SetLevel(reg.Level).
		SetDanceType(reg.DanceType).
		SetNillableContactPhone(reg.ContactPhone).
		SetStatus(string(reg.Status)).
		SetSource(reg.Source).
		SetNillableCreatedByAdminID(reg.CreatedByAdminID).
		SetSubmittedAt(reg.SubmittedAt)
	po, err := create.Save(ctx)
	if err != nil {
		rollback()
		return nil, mapRegistrationConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRegistration(po), nil
}

// ConfirmRegistration 将 pending_payment 报名单置为 active。
func (r *registrationRepo) ConfirmRegistration(ctx context.Context, id uuid.UUID, now time.Time) (*regbiz.Registration, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Registration.Query().Where(registration.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, regbiz.ErrRegistrationNotFound
		}
		return nil, err
	}
	if po.Status != string(regbiz.StatusPendingPayment) {
		rollback()
		return nil, regbiz.ErrInvalidRegistrationStatus
	}
	updated, err := tx.Registration.UpdateOneID(id).
		SetStatus(string(regbiz.StatusActive)).
		SetConfirmedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRegistration(updated), nil
}

// CancelRegistration 取消报名并释放名额；已取消幂等返回 released=false。
func (r *registrationRepo) CancelRegistration(ctx context.Context, id uuid.UUID, now time.Time) (*regbiz.Registration, bool, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Registration.Query().Where(registration.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, regbiz.ErrRegistrationNotFound
		}
		return nil, false, err
	}
	if po.Status == string(regbiz.StatusCanceled) {
		rollback()
		return toBizRegistration(po), false, nil
	}
	if po.Status == string(regbiz.StatusWithdrawn) {
		rollback()
		return nil, false, regbiz.ErrInvalidRegistrationStatus
	}
	released := false
	if po.Status == string(regbiz.StatusPendingPayment) || po.Status == string(regbiz.StatusActive) {
		affected, err := tx.EventGroup.Update().
			Where(
				eventgroup.IDEQ(po.GroupID),
				takenGreaterThanZero(),
			).
			AddTaken(-1).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, false, err
		}
		released = affected > 0
	}
	updated, err := tx.Registration.UpdateOneID(id).
		SetStatus(string(regbiz.StatusCanceled)).
		SetCanceledAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return toBizRegistration(updated), released, nil
}

// WithdrawRegistration 将 active 报名单置为 withdrawn 并释放名额；已退赛幂等返回 released=false。
func (r *registrationRepo) WithdrawRegistration(ctx context.Context, id uuid.UUID, now time.Time) (*regbiz.Registration, bool, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Registration.Query().Where(registration.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, regbiz.ErrRegistrationNotFound
		}
		return nil, false, err
	}
	if po.Status == string(regbiz.StatusWithdrawn) {
		rollback()
		return toBizRegistration(po), false, nil
	}
	if po.Status != string(regbiz.StatusActive) {
		rollback()
		return nil, false, regbiz.ErrInvalidRegistrationStatus
	}
	affected, err := tx.EventGroup.Update().
		Where(
			eventgroup.IDEQ(po.GroupID),
			takenGreaterThanZero(),
		).
		AddTaken(-1).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, false, err
	}
	updated, err := tx.Registration.UpdateOneID(id).
		SetStatus(string(regbiz.StatusWithdrawn)).
		SetWithdrawnAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return toBizRegistration(updated), affected > 0, nil
}
