package data

import (
	"context"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entorderitem "github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/refundticket"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
)

// miniappMyRegistrationRepo 实现 miniappbiz.MyRegistrationRepo。
type miniappMyRegistrationRepo struct {
	data *Data
}

// NewMiniappMyRegistrationRepo 创建小程序"我的报名"仓储。
func NewMiniappMyRegistrationRepo(data *Data) miniappbiz.MyRegistrationRepo {
	return &miniappMyRegistrationRepo{data: data}
}

// ListMyRegistrations 分页查询本人有效/退赛报名，按提交时间倒序。
func (r *miniappMyRegistrationRepo) ListMyRegistrations(ctx context.Context, userID uuid.UUID, offset, limit int) ([]*miniappbiz.MyRegistrationRecord, int64, error) {
	client := r.data.client(ctx)
	total, err := client.Registration.Query().
		Where(
			registration.UserIDEQ(userID),
			registration.StatusIn(string(regbiz.StatusActive), string(regbiz.StatusWithdrawn)),
		).Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	query := client.Registration.Query().
		Where(
			registration.UserIDEQ(userID),
			registration.StatusIn(string(regbiz.StatusActive), string(regbiz.StatusWithdrawn)),
		).
		Order(registration.BySubmittedAt(sql.OrderDesc()), registration.ByID(sql.OrderDesc()))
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
	out := make([]*miniappbiz.MyRegistrationRecord, 0, len(pos))
	for _, po := range pos {
		rec, err := r.buildRecord(ctx, po)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, rec)
	}
	return out, int64(total), nil
}

// GetMyRegistration 查询本人报名详情聚合；非本人按不存在处理。
func (r *miniappMyRegistrationRepo) GetMyRegistration(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*miniappbiz.MyRegistrationRecord, error) {
	po, err := r.data.client(ctx).Registration.Query().
		Where(registration.IDEQ(id), registration.UserIDEQ(userID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, regbiz.ErrRegistrationNotFound
		}
		return nil, err
	}
	return r.buildRecord(ctx, po)
}

// buildRecord 聚合报名单、赛事、组别、选手、订单、资料与退款工单。
func (r *miniappMyRegistrationRepo) buildRecord(ctx context.Context, regPO *ent.Registration) (*miniappbiz.MyRegistrationRecord, error) {
	client := r.data.client(ctx)
	rec := &miniappbiz.MyRegistrationRecord{Registration: toBizRegistration(regPO)}

	if evPO, err := client.Event.Get(ctx, regPO.EventID); err == nil {
		rec.Event = toBizEvent(evPO)
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	if gPO, err := client.EventGroup.Get(ctx, regPO.GroupID); err == nil {
		rec.Group = toBizEventGroup(gPO)
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	if pPO, err := client.Player.Get(ctx, regPO.PlayerID); err == nil {
		rec.Player = toBizPlayer(pPO)
	} else if !ent.IsNotFound(err) {
		return nil, err
	}

	// 订单：通过报名费明细反向关联
	if feeItem, err := client.OrderItem.Query().
		Where(entorderitem.RefIDEQ(regPO.ID), entorderitem.ItemTypeEQ("registration_fee")).
		Order(entorderitem.ByCreatedAt(sql.OrderAsc())).
		First(ctx); err == nil {
		if orderPO, err := client.Order.Get(ctx, feeItem.OrderID); err == nil {
			itemPOs, err := client.OrderItem.Query().
				Where(entorderitem.OrderIDEQ(orderPO.ID)).
				Order(entorderitem.ByCreatedAt(sql.OrderAsc()), entorderitem.ByID(sql.OrderAsc())).
				All(ctx)
			if err != nil {
				return nil, err
			}
			rec.Order = toBizOrder(orderPO, itemPOs)
		} else if !ent.IsNotFound(err) {
			return nil, err
		}
	} else if !ent.IsNotFound(err) {
		return nil, err
	}

	if formPO, err := client.RegistrationForm.Get(ctx, regPO.ID); err == nil {
		rec.Form = toBizRegistrationForm(formPO)
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	for _, kind := range []string{materialbiz.KindPhoto, materialbiz.KindAudio} {
		mPO, err := client.RegistrationMaterial.Query().
			Where(
				registrationmaterial.RegistrationIDEQ(regPO.ID),
				registrationmaterial.KindEQ(kind),
				registrationmaterial.StatusEQ(materialbiz.StatusActive),
			).
			Order(registrationmaterial.ByUploadedAt(sql.OrderDesc())).
			First(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if kind == materialbiz.KindPhoto {
			rec.Photo = toBizRegistrationMaterial(mPO)
		} else {
			rec.Audio = toBizRegistrationMaterial(mPO)
		}
	}

	if rec.Order != nil {
		ticket, err := client.RefundTicket.Query().
			Where(refundticket.OrderIDEQ(rec.Order.ID)).
			Order(refundticket.ByCreatedAt(sql.OrderDesc())).
			First(ctx)
		if err == nil {
			rec.RefundTicketNo = ticket.TicketNo
			rec.RefundStatus = ticket.Status
			rec.RefundReason = ticket.Reason
		} else if !ent.IsNotFound(err) {
			return nil, err
		}
	}
	return rec, nil
}

