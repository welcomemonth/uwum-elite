package data

import (
	"context"
	"strings"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/waitlist"
)

// miniappWaitlistRepo 实现 miniappbiz.WaitlistRepo。
type miniappWaitlistRepo struct {
	data *Data
}

// NewMiniappWaitlistRepo 创建小程序候补仓储。
func NewMiniappWaitlistRepo(data *Data) miniappbiz.WaitlistRepo {
	return &miniappWaitlistRepo{data: data}
}

// FindByID 按主键查询候补。
func (r *miniappWaitlistRepo) FindByID(ctx context.Context, id uuid.UUID) (*waitbiz.Waitlist, error) {
	po, err := r.data.client(ctx).Waitlist.Query().Where(waitlist.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// FindByUserAndRequest 按用户与幂等键查询候补。
func (r *miniappWaitlistRepo) FindByUserAndRequest(ctx context.Context, userID uuid.UUID, requestID string) (*waitbiz.Waitlist, error) {
	po, err := r.data.client(ctx).Waitlist.Query().
		Where(waitlist.UserIDEQ(userID), waitlist.RequestIDEQ(requestID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// FindActiveByUnit 查询同一赛事/组别/选手处于等待或已通知状态的候补。
func (r *miniappWaitlistRepo) FindActiveByUnit(ctx context.Context, eventID, groupID, playerID uuid.UUID) (*waitbiz.Waitlist, error) {
	po, err := r.data.client(ctx).Waitlist.Query().
		Where(
			waitlist.EventIDEQ(eventID),
			waitlist.GroupIDEQ(groupID),
			waitlist.PlayerIDEQ(playerID),
			waitlist.StatusIn(string(waitbiz.StatusWaiting), string(waitbiz.StatusNotified)),
		).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// ListByUser 分页查询用户的候补记录。
func (r *miniappWaitlistRepo) ListByUser(ctx context.Context, userID uuid.UUID, offset, limit int) ([]*waitbiz.Waitlist, int64, error) {
	client := r.data.client(ctx)
	total, err := client.Waitlist.Query().Where(waitlist.UserIDEQ(userID)).Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	query := client.Waitlist.Query().
		Where(waitlist.UserIDEQ(userID)).
		Order(waitlist.ByCreatedAt(sql.OrderAsc()), waitlist.ByID(sql.OrderAsc()))
	if offset > 0 {
		query = query.Offset(offset)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*waitbiz.Waitlist, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizWaitlist(po))
	}
	return out, int64(total), nil
}

// CreateWaitlist 幂等创建候补并分配队列序号。
func (r *miniappWaitlistRepo) CreateWaitlist(ctx context.Context, in *miniappbiz.WaitlistCreateInput) (*waitbiz.Waitlist, error) {
	if in == nil || in.Waitlist == nil {
		return nil, waitbiz.ErrInvalidWaitlistID
	}
	w := in.Waitlist
	client := r.data.client(ctx)

	// 同用户同 request_id 幂等返回已有记录
	if w.RequestID != nil && strings.TrimSpace(*w.RequestID) != "" && w.UserID != nil {
		if existing, err := client.Waitlist.Query().
			Where(waitlist.UserIDEQ(*w.UserID), waitlist.RequestIDEQ(*w.RequestID)).Only(ctx); err == nil {
			return toBizWaitlist(existing), nil
		} else if !ent.IsNotFound(err) {
			return nil, err
		}
	}

	// 同赛事/组别/选手等待中候补防重
	if w.PlayerID != nil {
		exists, err := client.Waitlist.Query().
			Where(
				waitlist.EventIDEQ(w.EventID),
				waitlist.GroupIDEQ(w.GroupID),
				waitlist.PlayerIDEQ(*w.PlayerID),
				waitlist.StatusIn(string(waitbiz.StatusWaiting), string(waitbiz.StatusNotified)),
			).
			Exist(ctx)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, waitbiz.ErrWaitlistAlreadyExists
		}
	}

	maxPos := 0
	last, err := client.Waitlist.Query().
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
		return nil, err
	}

	status := string(w.Status)
	if status == "" {
		status = string(waitbiz.StatusWaiting)
	}
	po, err := client.Waitlist.Create().
		SetEventID(w.EventID).
		SetGroupID(w.GroupID).
		SetNillableUserID(w.UserID).
		SetNillablePlayerID(w.PlayerID).
		SetDanceType(w.DanceType).
		SetName(w.Name).
		SetNillableInstitution(w.Institution).
		SetPhone(w.Phone).
		SetStatus(status).
		SetPositionNo(maxPos + 1).
		SetNillableConvertedRegistrationID(w.ConvertedRegistrationID).
		SetNillableRequestID(w.RequestID).
		SetNillableNotifiedAt(w.NotifiedAt).
		SetNillableHandledAt(w.HandledAt).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			if w.RequestID != nil && w.UserID != nil {
				if existing, ferr := client.Waitlist.Query().
					Where(waitlist.UserIDEQ(*w.UserID), waitlist.RequestIDEQ(*w.RequestID)).Only(ctx); ferr == nil {
					return toBizWaitlist(existing), nil
				}
			}
			return nil, waitbiz.ErrWaitlistAlreadyExists
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}

// UpdateWaitlist 更新候补状态与处理字段。
func (r *miniappWaitlistRepo) UpdateWaitlist(ctx context.Context, w *waitbiz.Waitlist) (*waitbiz.Waitlist, error) {
	if w == nil {
		return nil, waitbiz.ErrInvalidWaitlistID
	}
	update := r.data.client(ctx).Waitlist.UpdateOneID(w.ID).SetStatus(string(w.Status))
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
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, waitbiz.ErrWaitlistNotFound
		}
		return nil, err
	}
	return toBizWaitlist(po), nil
}
