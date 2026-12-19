package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/messagelog"
)

func toBizMessageLog(po *ent.MessageLog) *messagebiz.MessageLog {
	if po == nil {
		return nil
	}
	return &messagebiz.MessageLog{
		ID: po.ID, Scene: po.Scene, TargetType: po.TargetType, TargetID: po.TargetID,
		UserID: po.UserID, Phone: po.Phone, Template: po.Template, DedupeKey: po.DedupeKey,
		Status: po.Status, Attempts: po.Attempts, LastError: po.LastError,
		ScheduledAt: po.ScheduledAt, SentAt: po.SentAt, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

// messageRepo 实现 messagebiz.MessageRepo。
type messageRepo struct {
	data *Data
}

// NewMessageLogRepo 创建通知记录仓储，返回接口类型以保持依赖倒置。
func NewMessageLogRepo(data *Data) messagebiz.MessageRepo {
	return &messageRepo{data: data}
}

// FindByID 按 ID 查询通知记录。
func (r *messageRepo) FindByID(ctx context.Context, id uuid.UUID) (*messagebiz.MessageLog, error) {
	po, err := r.data.db.MessageLog.Query().Where(messagelog.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, messagebiz.ErrMessageNotFound
		}
		return nil, err
	}
	return toBizMessageLog(po), nil
}

// FindByDedupeKey 按幂等键查询通知记录。
func (r *messageRepo) FindByDedupeKey(ctx context.Context, key string) (*messagebiz.MessageLog, error) {
	po, err := r.data.db.MessageLog.Query().Where(messagelog.DedupeKeyEQ(key)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, messagebiz.ErrMessageNotFound
		}
		return nil, err
	}
	return toBizMessageLog(po), nil
}

// CreateMessageLog 写入通知记录；dedupe_key 已存在时返回已有记录。
func (r *messageRepo) CreateMessageLog(ctx context.Context, m *messagebiz.MessageLog) (*messagebiz.MessageLog, bool, error) {
	if m.DedupeKey != nil {
		existing, err := r.FindByDedupeKey(ctx, *m.DedupeKey)
		if err == nil {
			return existing, false, nil
		}
		if !ent.IsNotFound(err) && err != messagebiz.ErrMessageNotFound {
			return nil, false, err
		}
	}
	status := m.Status
	if status == "" {
		status = messagebiz.StatusPending
	}
	create := r.data.db.MessageLog.Create().
		SetScene(m.Scene).
		SetTargetType(m.TargetType).
		SetTargetID(m.TargetID).
		SetNillableUserID(m.UserID).
		SetPhone(m.Phone).
		SetNillableTemplate(m.Template).
		SetNillableDedupeKey(m.DedupeKey).
		SetStatus(status).
		SetAttempts(0).
		SetNillableScheduledAt(m.ScheduledAt)
	po, err := create.Save(ctx)
	if err != nil {
		// 并发幂等键冲突：回查已有记录返回
		if ent.IsConstraintError(err) && m.DedupeKey != nil {
			if existing, findErr := r.FindByDedupeKey(ctx, *m.DedupeKey); findErr == nil {
				return existing, false, nil
			}
		}
		return nil, false, err
	}
	return toBizMessageLog(po), true, nil
}

// ListMessages 按条件分页查询通知记录（创建时间倒序）。
func (r *messageRepo) ListMessages(ctx context.Context, q *messagebiz.ListMessagesQuery) ([]*messagebiz.MessageLog, error) {
	query := r.data.db.MessageLog.Query()
	if q != nil {
		if q.Scene != "" {
			query = query.Where(messagelog.SceneEQ(q.Scene))
		}
		if q.Status != "" {
			query = query.Where(messagelog.StatusEQ(q.Status))
		}
		if q.TargetType != "" {
			query = query.Where(messagelog.TargetTypeEQ(q.TargetType))
		}
		if q.TargetID != nil {
			query = query.Where(messagelog.TargetIDEQ(*q.TargetID))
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
		Order(messagelog.ByCreatedAt(sql.OrderDesc()), messagelog.ByID(sql.OrderDesc())).
		Offset(offset).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*messagebiz.MessageLog, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizMessageLog(po))
	}
	return out, nil
}

// ListDueMessages 查询待发送/可重试的到期通知。
func (r *messageRepo) ListDueMessages(ctx context.Context, now time.Time, maxAttempts, limit int) ([]*messagebiz.MessageLog, error) {
	query := r.data.db.MessageLog.Query().
		Where(
			messagelog.StatusIn(messagebiz.StatusPending, messagebiz.StatusFailed),
			messagelog.AttemptsLT(maxAttempts),
			messagelog.Or(
				messagelog.ScheduledAtIsNil(),
				messagelog.ScheduledAtLTE(now),
			),
		)
	if limit > 0 {
		query = query.Limit(limit)
	}
	pos, err := query.
		Order(messagelog.ByCreatedAt(sql.OrderAsc()), messagelog.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*messagebiz.MessageLog, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizMessageLog(po))
	}
	return out, nil
}

// MarkSent 标记发送成功（attempts+1），返回更新后的记录。
func (r *messageRepo) MarkSent(ctx context.Context, id uuid.UUID, now time.Time) (*messagebiz.MessageLog, error) {
	if _, err := r.data.db.MessageLog.UpdateOneID(id).
		AddAttempts(1).
		SetStatus(messagebiz.StatusSent).
		SetSentAt(now).
		ClearLastError().
		SetUpdatedAt(now).
		Save(ctx); err != nil {
		if ent.IsNotFound(err) {
			return nil, messagebiz.ErrMessageNotFound
		}
		return nil, err
	}
	return r.FindByID(ctx, id)
}

// MarkFailed 标记发送失败（attempts+1 并记录失败原因），返回更新后的记录。
func (r *messageRepo) MarkFailed(ctx context.Context, id uuid.UUID, lastError string, now time.Time) (*messagebiz.MessageLog, error) {
	if _, err := r.data.db.MessageLog.UpdateOneID(id).
		AddAttempts(1).
		SetStatus(messagebiz.StatusFailed).
		SetLastError(lastError).
		SetUpdatedAt(now).
		Save(ctx); err != nil {
		if ent.IsNotFound(err) {
			return nil, messagebiz.ErrMessageNotFound
		}
		return nil, err
	}
	return r.FindByID(ctx, id)
}
