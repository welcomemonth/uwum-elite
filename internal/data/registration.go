package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	entorderitem "github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	entform "github.com/welcomemonth/uwum-elite/internal/data/ent/registrationform"
	entmaterial "github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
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

// NewRegistrationExportRepo 创建报名名单导出只读仓储。
func NewRegistrationExportRepo(data *Data) regbiz.RegistrationExportRepo {
	return &registrationRepo{data: data}
}

// ListRegistrationExports 查询指定赛事的报名名单并聚合选手、订单与资料完成度。
// 默认仅返回 active 报名；includeCanceled 为 true 时包含 canceled。
func (r *registrationRepo) ListRegistrationExports(ctx context.Context, eventID uuid.UUID, includeCanceled bool) ([]*regbiz.RegistrationExportRow, error) {
	statuses := []string{string(regbiz.StatusActive)}
	if includeCanceled {
		statuses = append(statuses, string(regbiz.StatusCanceled))
	}
	regs, err := r.data.db.Registration.Query().
		Where(
			registration.EventIDEQ(eventID),
			registration.StatusIn(statuses...),
		).
		Order(registration.ByCreatedAt(sql.OrderAsc()), registration.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*regbiz.RegistrationExportRow, 0, len(regs))
	for _, reg := range regs {
		row := &regbiz.RegistrationExportRow{
			Level:       reg.Level,
			DanceType:   reg.DanceType,
			Status:      regbiz.RegistrationStatus(reg.Status),
			CreatedAt:   reg.CreatedAt,
			Institution: "", // 机构归属由后续机构域（event_student_institutions）提供，当前为空
		}

		// 选手姓名与编号
		playerPO, err := r.data.db.Player.Get(ctx, reg.PlayerID)
		if err != nil {
			if !ent.IsNotFound(err) {
				return nil, err
			}
		} else {
			row.PlayerName = playerPO.Name
			row.PlayerNo = playerPO.PlayerNo
		}

		// 关联订单号：取该报名最近一条报名费明细所属订单
		itemPO, err := r.data.db.OrderItem.Query().
			Where(
				entorderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
				entorderitem.RefIDEQ(reg.ID),
			).
			Order(entorderitem.ByCreatedAt(sql.OrderDesc()), entorderitem.ByID(sql.OrderDesc())).
			First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			orderPO, err := r.data.db.Order.Get(ctx, itemPO.OrderID)
			if err != nil {
				if !ent.IsNotFound(err) {
					return nil, err
				}
			} else {
				row.OrderNo = orderPO.OrderNo
			}
		}

		// 联系电话：报名单未填时回退到提交用户手机号
		phone := reg.ContactPhone
		if !conv.NonEmptyString(phone) && reg.UserID != nil {
			userPO, err := r.data.db.User.Get(ctx, *reg.UserID)
			if err != nil {
				if !ent.IsNotFound(err) {
					return nil, err
				}
			} else if conv.NonEmptyString(userPO.Phone) {
				phone = userPO.Phone
			}
		}
		row.ContactPhone = conv.DerefString(phone)

		// 资料完成度：文本资料 + 当前有效照片/音频 + 联系电话
		var form *materialbiz.RegistrationForm
		formPO, err := r.data.db.RegistrationForm.Query().
			Where(entform.IDEQ(reg.ID)).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			form = toBizRegistrationForm(formPO)
		}
		materialPOs, err := r.data.db.RegistrationMaterial.Query().
			Where(
				entmaterial.RegistrationIDEQ(reg.ID),
				entmaterial.StatusEQ(materialbiz.StatusActive),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
		var photo, audio *materialbiz.RegistrationMaterial
		for _, m := range materialPOs {
			switch m.Kind {
			case materialbiz.KindPhoto:
				photo = toBizRegistrationMaterial(m)
			case materialbiz.KindAudio:
				audio = toBizRegistrationMaterial(m)
			}
		}
		status := materialbiz.EvaluateMaterialStatus(phone, form, photo, audio)
		row.Completed = status.Completed
		row.Total = status.Total
		row.MissingItems = append([]string(nil), status.Missing...)

		out = append(out, row)
	}
	return out, nil
}
