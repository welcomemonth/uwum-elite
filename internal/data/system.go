package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entadmin "github.com/welcomemonth/uwum-elite/internal/data/ent/admin"
	entadminlog "github.com/welcomemonth/uwum-elite/internal/data/ent/adminlog"
	entcsticket "github.com/welcomemonth/uwum-elite/internal/data/ent/csticket"
	entsettings "github.com/welcomemonth/uwum-elite/internal/data/ent/settings"
)

// systemRepo 同时实现操作日志、settings 与客服工单仓储接口。
type systemRepo struct {
	data *Data
}

// NewAuditRepo 创建操作日志仓储。
func NewAuditRepo(data *Data) systembiz.AuditRepo {
	return &systemRepo{data: data}
}

// NewSettingRepo 创建 settings 仓储。
func NewSettingRepo(data *Data) systembiz.SettingRepo {
	return &systemRepo{data: data}
}

// NewCSTicketRepo 创建客服工单仓储。
func NewCSTicketRepo(data *Data) systembiz.CSTicketRepo {
	return &systemRepo{data: data}
}

// ---- 操作日志 ----

func toBizAdminLog(po *ent.AdminLog) *systembiz.AdminLog {
	if po == nil {
		return nil
	}
	return &systembiz.AdminLog{
		ID: po.ID, AdminID: po.AdminID, Action: po.Action, TargetType: po.TargetType,
		TargetID: po.TargetID, Detail: po.Detail, CreatedAt: po.CreatedAt,
	}
}

func (r *systemRepo) CreateAdminLog(ctx context.Context, l *systembiz.AdminLog) (*systembiz.AdminLog, error) {
	create := r.data.db.AdminLog.Create().
		SetNillableAdminID(l.AdminID).
		SetAction(l.Action).
		SetNillableTargetType(l.TargetType).
		SetNillableTargetID(l.TargetID).
		SetNillableDetail(l.Detail)
	if !l.CreatedAt.IsZero() {
		create.SetCreatedAt(l.CreatedAt)
	}
	po, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizAdminLog(po), nil
}

func (r *systemRepo) ListAdminLogs(ctx context.Context, q *systembiz.ListLogsQuery) ([]*systembiz.AdminLog, error) {
	query := r.data.db.AdminLog.Query()
	if q != nil {
		if q.AdminID != nil {
			query = query.Where(entadminlog.AdminIDEQ(*q.AdminID))
		}
		if q.Action != "" {
			query = query.Where(entadminlog.ActionEQ(q.Action))
		}
		if q.TargetType != "" {
			query = query.Where(entadminlog.TargetTypeEQ(q.TargetType))
		}
		if q.TargetID != "" {
			query = query.Where(entadminlog.TargetIDEQ(q.TargetID))
		}
	}
	limit := 20
	offset := 0
	if q != nil {
		if q.Limit > 0 {
			limit = q.Limit
		}
		if q.Offset > 0 {
			offset = q.Offset
		}
	}
	pos, err := query.
		Order(entadminlog.ByCreatedAt(sql.OrderDesc()), entadminlog.ByID(sql.OrderDesc())).
		Offset(offset).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*systembiz.AdminLog, 0, len(pos))
	adminIDs := make([]uuid.UUID, 0)
	seen := make(map[uuid.UUID]bool)
	for _, po := range pos {
		log := toBizAdminLog(po)
		out = append(out, log)
		if po.AdminID != nil && !seen[*po.AdminID] {
			seen[*po.AdminID] = true
			adminIDs = append(adminIDs, *po.AdminID)
		}
	}
	names, err := r.adminDisplayNames(ctx, adminIDs)
	if err != nil {
		return nil, err
	}
	for _, log := range out {
		if log.AdminID != nil {
			log.AdminName = names[*log.AdminID]
		}
	}
	return out, nil
}

// adminDisplayNames 批量查询管理员展示名（name 为空回退 username）。
func (r *systemRepo) adminDisplayNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	names := make(map[uuid.UUID]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	admins, err := r.data.db.Admin.Query().Where(entadmin.IDIn(ids...)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range admins {
		display := a.Username
		if a.Name != nil && *a.Name != "" {
			display = *a.Name
		}
		names[a.ID] = display
	}
	return names, nil
}

// ---- settings ----

func toBizContent(po *ent.Settings) *systembiz.Content {
	if po == nil {
		return nil
	}
	created := po.CreatedAt
	updated := po.UpdatedAt
	return &systembiz.Content{
		Key: po.ID, Value: po.Value, CreatedAt: &created, UpdatedAt: &updated,
	}
}

func (r *systemRepo) FindSetting(ctx context.Context, key string) (*systembiz.Content, error) {
	po, err := r.data.db.Settings.Query().Where(entsettings.IDEQ(key)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return toBizContent(po), nil
}

func (r *systemRepo) SaveSetting(ctx context.Context, key, value string, now time.Time) (*systembiz.Content, error) {
	existing, err := r.data.db.Settings.Query().Where(entsettings.IDEQ(key)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	var po *ent.Settings
	if err == nil {
		po, err = r.data.db.Settings.UpdateOneID(existing.ID).
			SetValue(value).
			SetUpdatedAt(now).
			Save(ctx)
	} else {
		po, err = r.data.db.Settings.Create().
			SetID(key).
			SetValue(value).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx)
	}
	if err != nil {
		return nil, err
	}
	return toBizContent(po), nil
}

// ---- 客服工单 ----

func toBizCSTicket(po *ent.CSTicket) *systembiz.CSTicket {
	if po == nil {
		return nil
	}
	return &systembiz.CSTicket{
		ID: po.ID, Type: po.Type, UserName: po.UserName, Phone: po.Phone, Content: po.Content,
		RelatedOrderID: po.RelatedOrderID, RelatedRegistrationID: po.RelatedRegistrationID,
		Status: po.Status, Remark: po.Remark, CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func (r *systemRepo) fillTicketAdminNames(ctx context.Context, tickets []*systembiz.CSTicket) error {
	ids := make([]uuid.UUID, 0)
	seen := make(map[uuid.UUID]bool)
	for _, t := range tickets {
		if t.CreatedByAdminID != nil && !seen[*t.CreatedByAdminID] {
			seen[*t.CreatedByAdminID] = true
			ids = append(ids, *t.CreatedByAdminID)
		}
	}
	names, err := r.adminDisplayNames(ctx, ids)
	if err != nil {
		return err
	}
	for _, t := range tickets {
		if t.CreatedByAdminID != nil {
			t.CreatedByName = names[*t.CreatedByAdminID]
		}
	}
	return nil
}

func (r *systemRepo) FindCSTicketByID(ctx context.Context, id uuid.UUID) (*systembiz.CSTicket, error) {
	po, err := r.data.db.CSTicket.Query().Where(entcsticket.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, systembiz.ErrCSTicketNotFound
		}
		return nil, err
	}
	out := toBizCSTicket(po)
	if err := r.fillTicketAdminNames(ctx, []*systembiz.CSTicket{out}); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *systemRepo) ListCSTickets(ctx context.Context, q *systembiz.ListCSTicketsQuery) ([]*systembiz.CSTicket, error) {
	query := r.data.db.CSTicket.Query()
	if q != nil {
		if q.Status != "" {
			query = query.Where(entcsticket.StatusEQ(q.Status))
		}
		if q.Type != "" {
			query = query.Where(entcsticket.TypeEQ(q.Type))
		}
		if q.CreatedByAdminID != nil {
			query = query.Where(entcsticket.CreatedByAdminIDEQ(*q.CreatedByAdminID))
		}
	}
	limit := 20
	offset := 0
	if q != nil {
		if q.Limit > 0 {
			limit = q.Limit
		}
		if q.Offset > 0 {
			offset = q.Offset
		}
	}
	pos, err := query.
		Order(entcsticket.ByCreatedAt(sql.OrderDesc()), entcsticket.ByID(sql.OrderDesc())).
		Offset(offset).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*systembiz.CSTicket, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizCSTicket(po))
	}
	if err := r.fillTicketAdminNames(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *systemRepo) CreateCSTicket(ctx context.Context, t *systembiz.CSTicket) (*systembiz.CSTicket, error) {
	po, err := r.data.db.CSTicket.Create().
		SetType(t.Type).
		SetNillableUserName(t.UserName).
		SetPhone(t.Phone).
		SetContent(t.Content).
		SetNillableRelatedOrderID(t.RelatedOrderID).
		SetNillableRelatedRegistrationID(t.RelatedRegistrationID).
		SetStatus(t.Status).
		SetNillableRemark(t.Remark).
		SetNillableCreatedByAdminID(t.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	out := toBizCSTicket(po)
	if err := r.fillTicketAdminNames(ctx, []*systembiz.CSTicket{out}); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *systemRepo) UpdateCSTicket(ctx context.Context, t *systembiz.CSTicket) (*systembiz.CSTicket, error) {
	update := r.data.db.CSTicket.UpdateOneID(t.ID).
		SetStatus(t.Status).
		SetUpdatedAt(time.Now())
	if t.Remark != nil {
		update.SetRemark(*t.Remark)
	} else {
		update.ClearRemark()
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, systembiz.ErrCSTicketNotFound
		}
		return nil, err
	}
	out := toBizCSTicket(po)
	if err := r.fillTicketAdminNames(ctx, []*systembiz.CSTicket{out}); err != nil {
		return nil, err
	}
	return out, nil
}
