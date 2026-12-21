package data

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/messagelog"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	entpayment "github.com/welcomemonth/uwum-elite/internal/data/ent/payment"
	entplayer "github.com/welcomemonth/uwum-elite/internal/data/ent/player"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/refundticket"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	entuser "github.com/welcomemonth/uwum-elite/internal/data/ent/user"
)

// 退款结果通知（供 T32 模板参数解析与发送复用）：scene=refund_result、target_type=refund_ticket。
const (
	refundResultScene       = "refund_result"
	refundResultTargetType  = "refund_ticket"
	refundResultDedupeFmt   = "refund_result:%s:%s"
	refundNotifyPhoneRegexp = `^1[3-9]\d{9}$`
)

var refundPhonePattern = regexp.MustCompile(refundNotifyPhoneRegexp)

// toBizRefundTicket 将 Ent 的 PO 转换为退款工单领域模型 DO。
func toBizRefundTicket(po *ent.RefundTicket) *refundbiz.RefundTicket {
	return &refundbiz.RefundTicket{
		ID:               po.ID,
		TicketNo:         po.TicketNo,
		OrderID:          po.OrderID,
		Reason:           po.Reason,
		Applicant:        po.Applicant,
		Amount:           po.Amount,
		Status:           refundbiz.RefundTicketStatus(po.Status),
		HandlerID:        po.HandlerID,
		RejectReason:     po.RejectReason,
		HandledAt:        po.HandledAt,
		RefundID:         po.RefundID,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapRefundConstraintError 将唯一约束冲突映射为领域错误。
func mapRefundConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "refund_id") {
		return refundbiz.ErrRefundIDConflict
	}
	if strings.Contains(msg, "ticket_no") {
		return refundbiz.ErrRefundTicketNoConflict
	}
	return err
}

// CommissionReverser 是退款完成事务内的佣金冲正钩子（由 T09 CommissionUsecase 实现）。
type CommissionReverser interface {
	ReverseForRefund(ctx context.Context, input institutionbiz.RefundReversalInput) error
}

// NewRefundCommissionReverser 将机构佣金用例适配为退款事务冲正接口。
func NewRefundCommissionReverser(uc *institutionbiz.CommissionUsecase) CommissionReverser {
	return uc
}

// refundTicketRepo 实现 refundbiz.RefundTicketRepo。
type refundTicketRepo struct {
	data     *Data
	reverser CommissionReverser
}

// NewRefundTicketRepo 创建退款工单仓储，返回接口类型以保持依赖倒置。
// reverser 可选：传入时在同一事务内按退款金额/比例冲正机构佣金。
func NewRefundTicketRepo(data *Data, reversers ...CommissionReverser) refundbiz.RefundTicketRepo {
	var reverser CommissionReverser
	if len(reversers) > 0 {
		reverser = reversers[0]
	}
	return &refundTicketRepo{data: data, reverser: reverser}
}

// NewRefundTicketRepoWithReverser 供 Wire 使用：显式注入佣金冲正钩子。
func NewRefundTicketRepoWithReverser(data *Data, reverser CommissionReverser) refundbiz.RefundTicketRepo {
	return NewRefundTicketRepo(data, reverser)
}

// normalizeRefundPhone 规范化并校验手机号；不合法时返回空串表示跳过通知入队。
func normalizeRefundPhone(phone *string) string {
	if phone == nil {
		return ""
	}
	v := strings.TrimSpace(*phone)
	if v == "" || !refundPhonePattern.MatchString(v) {
		return ""
	}
	return v
}

// refundNotifyTargetTx 从订单关联报名单/用户解析退款结果通知目标手机号与用户 ID。
func refundNotifyTargetTx(ctx context.Context, tx *ent.Tx, orderID uuid.UUID) (string, *uuid.UUID, error) {
	items, err := tx.OrderItem.Query().
		Where(
			orderitem.OrderIDEQ(orderID),
			orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
		).
		All(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, it := range items {
		if it.RefID == nil {
			continue
		}
		reg, err := tx.Registration.Query().Where(registration.IDEQ(*it.RefID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return "", nil, err
		}
		if phone := normalizeRefundPhone(reg.ContactPhone); phone != "" {
			return phone, reg.UserID, nil
		}
		if reg.UserID == nil {
			continue
		}
		u, err := tx.User.Query().Where(entuser.IDEQ(*reg.UserID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return "", nil, err
		}
		if phone := normalizeRefundPhone(u.Phone); phone != "" {
			return phone, reg.UserID, nil
		}
	}
	return "", nil, nil
}

// enqueueRefundResultTx 在事务内写入退款结果通知（dedupe_key 幂等）。
// 无可用手机号时跳过，不阻断退款主流程。
func (r *refundTicketRepo) enqueueRefundResultTx(
	ctx context.Context,
	tx *ent.Tx,
	t *refundbiz.RefundTicket,
	status string,
	now time.Time,
) error {
	if t == nil || strings.TrimSpace(t.TicketNo) == "" {
		return nil
	}
	dedupeKey := fmt.Sprintf(refundResultDedupeFmt, t.TicketNo, status)
	exists, err := tx.MessageLog.Query().Where(messagelog.DedupeKeyEQ(dedupeKey)).Exist(ctx)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	phone, userID, err := refundNotifyTargetTx(ctx, tx, t.OrderID)
	if err != nil {
		return err
	}
	if phone == "" {
		return nil
	}
	create := tx.MessageLog.Create().
		SetScene(refundResultScene).
		SetTargetType(refundResultTargetType).
		SetTargetID(t.ID).
		SetPhone(phone).
		SetDedupeKey(dedupeKey).
		SetStatus("pending").
		SetCreatedAt(now).
		SetUpdatedAt(now)
	if userID != nil {
		create = create.SetUserID(*userID)
	}
	if _, err := create.Save(ctx); err != nil {
		// 并发回调可能同时写入同一 dedupe_key：忽略唯一冲突，保持幂等
		if ent.IsConstraintError(err) {
			return nil
		}
		return err
	}
	return nil
}

// ListRefundCandidates 查询赛事下可申请退款的已支付报名：报名单 active、订单 paid、
// 且订单不存在未完结退款工单；返回按选手姓名、订单号排序的候选列表。
func (r *refundTicketRepo) ListRefundCandidates(ctx context.Context, eventID uuid.UUID) ([]*refundbiz.RefundCandidate, error) {
	regs, err := r.data.db.Registration.Query().
		Where(
			registration.EventIDEQ(eventID),
			registration.StatusEQ("active"),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(regs) == 0 {
		return []*refundbiz.RefundCandidate{}, nil
	}
	regIDs := make([]uuid.UUID, 0, len(regs))
	for _, reg := range regs {
		regIDs = append(regIDs, reg.ID)
	}
	items, err := r.data.db.OrderItem.Query().
		Where(
			orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
			orderitem.RefIDIn(regIDs...),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	regOrder := make(map[uuid.UUID]uuid.UUID, len(items))
	orderIDs := make([]uuid.UUID, 0, len(items))
	seenOrder := make(map[uuid.UUID]bool, len(items))
	for _, it := range items {
		if it.RefID == nil {
			continue
		}
		if _, exists := regOrder[*it.RefID]; exists {
			continue
		}
		regOrder[*it.RefID] = it.OrderID
		if !seenOrder[it.OrderID] {
			seenOrder[it.OrderID] = true
			orderIDs = append(orderIDs, it.OrderID)
		}
	}
	if len(orderIDs) == 0 {
		return []*refundbiz.RefundCandidate{}, nil
	}
	orders, err := r.data.db.Order.Query().
		Where(
			entorder.IDIn(orderIDs...),
			entorder.StatusEQ(string(orderbiz.StatusPaid)),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	orderMap := make(map[uuid.UUID]*ent.Order, len(orders))
	for _, o := range orders {
		orderMap[o.ID] = o
	}
	// 过滤已有未完结退款工单的订单，避免重复申请
	openTickets, err := r.data.db.RefundTicket.Query().
		Where(
			refundticket.OrderIDIn(orderIDs...),
			refundticket.StatusIn(
				string(refundbiz.StatusPending),
				string(refundbiz.StatusProcessing),
				string(refundbiz.StatusApproved),
				string(refundbiz.StatusRefundFailed),
			),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	openOrders := make(map[uuid.UUID]bool, len(openTickets))
	for _, t := range openTickets {
		openOrders[t.OrderID] = true
	}
	playerIDs := make([]uuid.UUID, 0, len(regs))
	seenPlayer := make(map[uuid.UUID]bool, len(regs))
	for _, reg := range regs {
		if !seenPlayer[reg.PlayerID] {
			seenPlayer[reg.PlayerID] = true
			playerIDs = append(playerIDs, reg.PlayerID)
		}
	}
	players, err := r.data.db.Player.Query().Where(entplayer.IDIn(playerIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	playerMap := make(map[uuid.UUID]*ent.Player, len(players))
	for _, p := range players {
		playerMap[p.ID] = p
	}
	out := make([]*refundbiz.RefundCandidate, 0, len(regs))
	for _, reg := range regs {
		orderID, ok := regOrder[reg.ID]
		if !ok || openOrders[orderID] {
			continue
		}
		order, ok := orderMap[orderID]
		if !ok {
			continue
		}
		player := playerMap[reg.PlayerID]
		c := &refundbiz.RefundCandidate{
			RegistrationID: reg.ID,
			EventID:        reg.EventID,
			GroupID:        reg.GroupID,
			Level:          reg.Level,
			DanceType:      reg.DanceType,
			PlayerID:       reg.PlayerID,
			OrderID:        order.ID,
			OrderNo:        order.OrderNo,
			PaidAmount:     order.Amount,
			ContactPhone:   reg.ContactPhone,
		}
		if player != nil {
			c.PlayerName = player.Name
			c.PlayerNo = player.PlayerNo
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PlayerName != out[j].PlayerName {
			return out[i].PlayerName < out[j].PlayerName
		}
		if out[i].PlayerNo != out[j].PlayerNo {
			return out[i].PlayerNo < out[j].PlayerNo
		}
		return out[i].OrderNo < out[j].OrderNo
	})
	return out, nil
}

// FindByID 按主键查询退款工单。
func (r *refundTicketRepo) FindByID(ctx context.Context, id uuid.UUID) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	return toBizRefundTicket(po), nil
}

// FindByTicketNo 按工单号查询退款工单（微信 out_refund_no 与 ticket_no 一致）。
func (r *refundTicketRepo) FindByTicketNo(ctx context.Context, ticketNo string) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Query().Where(refundticket.TicketNoEQ(ticketNo)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	return toBizRefundTicket(po), nil
}

// FindOpenByOrder 查询订单下未完结的退款工单（pending/processing/approved/refund_failed）。
func (r *refundTicketRepo) FindOpenByOrder(ctx context.Context, orderID uuid.UUID) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Query().
		Where(
			refundticket.OrderIDEQ(orderID),
			refundticket.StatusIn(
				string(refundbiz.StatusPending),
				string(refundbiz.StatusProcessing),
				string(refundbiz.StatusApproved),
				string(refundbiz.StatusRefundFailed),
			),
		).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	return toBizRefundTicket(po), nil
}

// ListRefundTickets 按 biz 层传入的 ListOption 查询工单列表。
func (r *refundTicketRepo) ListRefundTickets(ctx context.Context, opts ...biz.ListOption) ([]*refundbiz.RefundTicket, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.RefundTicket.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*refundbiz.RefundTicket, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizRefundTicket(po))
	}
	return list, nil
}

// CreateRefundTicket 新增退款工单。
func (r *refundTicketRepo) CreateRefundTicket(ctx context.Context, t *refundbiz.RefundTicket) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Create().
		SetTicketNo(t.TicketNo).
		SetOrderID(t.OrderID).
		SetReason(t.Reason).
		SetNillableApplicant(t.Applicant).
		SetAmount(t.Amount).
		SetStatus(string(t.Status)).
		SetNillableHandlerID(t.HandlerID).
		SetNillableRejectReason(t.RejectReason).
		SetNillableHandledAt(t.HandledAt).
		SetNillableCreatedByAdminID(t.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		return nil, mapRefundConstraintError(err)
	}
	return toBizRefundTicket(po), nil
}

// ApproveRefund 同意退款：工单置 approved，订单置 refunding。
func (r *refundTicketRepo) ApproveRefund(ctx context.Context, id uuid.UUID, amount int64, adminID uuid.UUID, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	switch po.Status {
	case string(refundbiz.StatusPending), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	order, err := tx.Order.Query().Where(entorder.IDEQ(po.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if order.Status != string(orderbiz.StatusPaid) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusApproved)).
		SetAmount(amount).
		SetHandlerID(adminID).
		SetHandledAt(now).
		ClearRejectReason().
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.UpdateOneID(order.ID).
		SetStatus(string(orderbiz.StatusRefunding)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// AttachRefundID 持久化微信退款单号；同一工单重复写入相同单号幂等，不同单号返回冲突。
func (r *refundTicketRepo) AttachRefundID(ctx context.Context, id uuid.UUID, refundID string, now time.Time) (*refundbiz.RefundTicket, error) {
	refundID = strings.TrimSpace(refundID)
	if refundID == "" {
		return nil, fmt.Errorf("refund_id 不能为空")
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	if po.RefundID != nil && strings.TrimSpace(*po.RefundID) != "" {
		if strings.TrimSpace(*po.RefundID) == refundID {
			rollback()
			return toBizRefundTicket(po), nil
		}
		rollback()
		return nil, refundbiz.ErrRefundIDConflict
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetRefundID(refundID).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		if ent.IsConstraintError(err) {
			return nil, mapRefundConstraintError(err)
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// RejectRefund 驳回退款：工单置 rejected，若订单退款中则回退 paid。
func (r *refundTicketRepo) RejectRefund(ctx context.Context, id uuid.UUID, reason string, adminID uuid.UUID, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	switch po.Status {
	case string(refundbiz.StatusPending), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRejected)).
		SetRejectReason(reason).
		SetHandlerID(adminID).
		SetHandledAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.Update().
		Where(
			entorder.IDEQ(po.OrderID),
			entorder.StatusEQ(string(orderbiz.StatusRefunding)),
		).
		SetStatus(string(orderbiz.StatusPaid)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// FailRefund 标记退款失败：工单 refund_failed，订单回退 paid 以支持重试，并入队退款结果通知。
func (r *refundTicketRepo) FailRefund(ctx context.Context, id uuid.UUID, _ *string, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	if po.Status != string(refundbiz.StatusApproved) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRefundFailed)).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.Update().
		Where(
			entorder.IDEQ(po.OrderID),
			entorder.StatusEQ(string(orderbiz.StatusRefunding)),
		).
		SetStatus(string(orderbiz.StatusPaid)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := r.enqueueRefundResultTx(ctx, tx, toBizRefundTicket(updated), string(refundbiz.StatusRefundFailed), now); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// CompleteRefund 完成退款：工单 refunded、订单 refunded、关联报名单 withdrawn
// 并释放名额、写入/补齐 type=refund 支付流水、同事务佣金冲正、入队退款结果通知；
// 任一步失败整体回滚。允许 refund_failed 状态收到迟到的成功回调后完成退款。
func (r *refundTicketRepo) CompleteRefund(ctx context.Context, id uuid.UUID, refundID string, rawCallback *string, now time.Time) (*refundbiz.RefundTicket, bool, error) {
	refundID = strings.TrimSpace(refundID)
	if refundID == "" {
		return nil, false, fmt.Errorf("refund_id 不能为空")
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, refundbiz.ErrRefundTicketNotFound
		}
		return nil, false, err
	}
	if po.RefundID != nil && strings.TrimSpace(*po.RefundID) != "" &&
		strings.TrimSpace(*po.RefundID) != refundID {
		rollback()
		return nil, false, refundbiz.ErrRefundIDConflict
	}
	if po.Status == string(refundbiz.StatusRefunded) {
		rollback()
		if po.RefundID == nil || strings.TrimSpace(*po.RefundID) == refundID {
			return toBizRefundTicket(po), false, nil
		}
		return nil, false, refundbiz.ErrRefundIDConflict
	}
	switch po.Status {
	case string(refundbiz.StatusApproved), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, false, refundbiz.ErrInvalidRefundTicketStatus
	}
	order, err := tx.Order.Query().Where(entorder.IDEQ(po.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, orderbiz.ErrOrderNotFound
		}
		return nil, false, err
	}
	switch order.Status {
	case string(orderbiz.StatusRefunding), string(orderbiz.StatusPaid):
	case string(orderbiz.StatusRefunded):
		// 订单已退款但工单未终态（异常兜底）：不重复推进
		rollback()
		return toBizRefundTicket(po), false, nil
	default:
		rollback()
		return nil, false, refundbiz.ErrInvalidRefundTicketStatus
	}

	// 写入或补齐退款流水：refund_id 唯一；此前失败回调写入的 failed 流水升级为 success
	existingPay, payErr := tx.Payment.Query().Where(entpayment.RefundIDEQ(refundID)).Only(ctx)
	switch {
	case payErr == nil:
		if existingPay.OrderID != order.ID {
			rollback()
			return nil, false, refundbiz.ErrRefundIDConflict
		}
		if existingPay.Status == paybiz.StatusSuccess {
			rollback()
			return toBizRefundTicket(po), false, nil
		}
		if _, err := tx.Payment.UpdateOneID(existingPay.ID).
			SetStatus(paybiz.StatusSuccess).
			SetAmount(po.Amount).
			SetNillableRawCallback(rawCallback).
			SetNotifiedAt(now).
			Save(ctx); err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, false, paybiz.ErrPaymentTransactionDuplicate
			}
			return nil, false, err
		}
	case ent.IsNotFound(payErr):
		if _, err := tx.Payment.Create().
			SetOrderID(order.ID).
			SetType(paybiz.TypeRefund).
			SetRefundID(refundID).
			SetAmount(po.Amount).
			SetStatus(paybiz.StatusSuccess).
			SetNillableRawCallback(rawCallback).
			SetNotifiedAt(now).
			Save(ctx); err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, false, mapPaymentConstraintError(err)
			}
			return nil, false, err
		}
	default:
		rollback()
		return nil, false, payErr
	}

	// 订单置 refunded
	if _, err := tx.Order.UpdateOneID(order.ID).
		SetStatus(string(orderbiz.StatusRefunded)).
		Save(ctx); err != nil {
		rollback()
		return nil, false, err
	}

	// 关联报名单退赛并释放名额
	items, err := tx.OrderItem.Query().
		Where(
			orderitem.OrderIDEQ(order.ID),
			orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
		).
		All(ctx)
	if err != nil {
		rollback()
		return nil, false, err
	}
	for _, it := range items {
		if it.RefID == nil {
			continue
		}
		reg, err := tx.Registration.Query().Where(registration.IDEQ(*it.RefID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			rollback()
			return nil, false, err
		}
		if reg.Status != "active" {
			continue
		}
		if _, err := tx.Registration.UpdateOneID(reg.ID).
			SetStatus("withdrawn").
			SetWithdrawnAt(now).
			Save(ctx); err != nil {
			rollback()
			return nil, false, err
		}
		if _, err := tx.EventGroup.Update().
			Where(
				eventgroup.IDEQ(reg.GroupID),
				takenGreaterThanZero(),
			).
			AddTaken(-1).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			rollback()
			return nil, false, err
		}
	}

	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRefunded)).
		SetRefundID(refundID).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		if ent.IsConstraintError(err) {
			return nil, false, mapRefundConstraintError(err)
		}
		return nil, false, err
	}

	// 同事务联动机构佣金冲正：传入本次退款金额与累计退款金额/比例（含本次退款流水）
	if r.reverser != nil {
		refundPays, err := tx.Payment.Query().
			Where(
				entpayment.OrderIDEQ(order.ID),
				entpayment.TypeEQ(paybiz.TypeRefund),
				entpayment.StatusEQ(paybiz.StatusSuccess),
			).
			All(ctx)
		if err != nil {
			rollback()
			return nil, false, err
		}
		var cumulativeRefunded int64
		for _, p := range refundPays {
			cumulativeRefunded += p.Amount
		}
		if err := r.reverser.ReverseForRefund(withTx(ctx, tx), institutionbiz.RefundReversalInput{
			OrderID:            order.ID,
			RefundID:           refundID,
			RefundAmount:       po.Amount,
			OrderAmount:        order.Amount,
			CumulativeRefunded: cumulativeRefunded,
		}); err != nil {
			rollback()
			return nil, false, err
		}
	}

	// 退款结果通知入队（scene=refund_result，dedupe_key 幂等，供 T32 发送）
	bizTicket := toBizRefundTicket(updated)
	if err := r.enqueueRefundResultTx(ctx, tx, bizTicket, string(refundbiz.StatusRefunded), now); err != nil {
		rollback()
		return nil, false, err
	}

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return bizTicket, true, nil
}

// FailRefundFromNotify 处理退款回调 CLOSED/ABNORMAL：
// 工单 refund_failed、订单回退 paid（可重试）、退款流水置 failed 并入队结果通知；
// 若退款已成功（流水 success 或工单 refunded）则忽略，重复通知幂等。
func (r *refundTicketRepo) FailRefundFromNotify(ctx context.Context, id uuid.UUID, refundID string, rawCallback *string, now time.Time) (*refundbiz.RefundTicket, bool, error) {
	refundID = strings.TrimSpace(refundID)
	if refundID == "" {
		return nil, false, fmt.Errorf("refund_id 不能为空")
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, refundbiz.ErrRefundTicketNotFound
		}
		return nil, false, err
	}
	if po.RefundID != nil && strings.TrimSpace(*po.RefundID) != "" &&
		strings.TrimSpace(*po.RefundID) != refundID {
		rollback()
		return nil, false, refundbiz.ErrRefundIDConflict
	}
	if po.Status == string(refundbiz.StatusRefunded) {
		rollback()
		return toBizRefundTicket(po), false, nil
	}
	switch po.Status {
	case string(refundbiz.StatusApproved), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, false, refundbiz.ErrInvalidRefundTicketStatus
	}
	order, err := tx.Order.Query().Where(entorder.IDEQ(po.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, orderbiz.ErrOrderNotFound
		}
		return nil, false, err
	}
	if order.Status == string(orderbiz.StatusRefunded) {
		rollback()
		return toBizRefundTicket(po), false, nil
	}

	// 退款流水：成功流水优先级最高（迟到失败通知不覆盖成功结果）
	paymentExists := false
	existingPay, payErr := tx.Payment.Query().Where(entpayment.RefundIDEQ(refundID)).Only(ctx)
	switch {
	case payErr == nil:
		if existingPay.Status == paybiz.StatusSuccess {
			rollback()
			return toBizRefundTicket(po), false, nil
		}
		paymentExists = true
	case ent.IsNotFound(payErr):
	default:
		rollback()
		return nil, false, payErr
	}

	changed := false
	updatedPO := po
	if po.Status != string(refundbiz.StatusRefundFailed) {
		updated, err := tx.RefundTicket.UpdateOneID(id).
			SetStatus(string(refundbiz.StatusRefundFailed)).
			SetRefundID(refundID).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, false, mapRefundConstraintError(err)
			}
			return nil, false, err
		}
		updatedPO = updated
		changed = true
		if _, err := tx.Order.Update().
			Where(
				entorder.IDEQ(order.ID),
				entorder.StatusEQ(string(orderbiz.StatusRefunding)),
			).
			SetStatus(string(orderbiz.StatusPaid)).
			Save(ctx); err != nil {
			rollback()
			return nil, false, err
		}
	} else if po.RefundID == nil || strings.TrimSpace(*po.RefundID) == "" {
		updated, err := tx.RefundTicket.UpdateOneID(id).
			SetRefundID(refundID).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, false, mapRefundConstraintError(err)
			}
			return nil, false, err
		}
		updatedPO = updated
		changed = true
	}

	if !paymentExists {
		if _, err := tx.Payment.Create().
			SetOrderID(order.ID).
			SetType(paybiz.TypeRefund).
			SetRefundID(refundID).
			SetAmount(po.Amount).
			SetStatus(paybiz.StatusFailed).
			SetNillableRawCallback(rawCallback).
			SetNotifiedAt(now).
			Save(ctx); err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, false, mapPaymentConstraintError(err)
			}
			return nil, false, err
		}
		changed = true
	}

	if !changed {
		rollback()
		return toBizRefundTicket(po), false, nil
	}

	bizTicket := toBizRefundTicket(updatedPO)
	if err := r.enqueueRefundResultTx(ctx, tx, bizTicket, string(refundbiz.StatusRefundFailed), now); err != nil {
		rollback()
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return bizTicket, true, nil
}

// ListRefundWatchdogCandidates 查询超时未回调的退款工单（processing/approved）：
// handled_at <= cutoff；handled_at 为空时按 updated_at <= cutoff 兜底，按处理时间升序返回。
func (r *refundTicketRepo) ListRefundWatchdogCandidates(ctx context.Context, cutoff time.Time, limit int) ([]*refundbiz.RefundTicket, error) {
	if limit <= 0 {
		limit = 100
	}
	pos, err := r.data.db.RefundTicket.Query().
		Where(
			refundticket.StatusIn(string(refundbiz.StatusProcessing), string(refundbiz.StatusApproved)),
			refundticket.Or(
				refundticket.And(refundticket.HandledAtNotNil(), refundticket.HandledAtLTE(cutoff)),
				refundticket.And(refundticket.HandledAtIsNil(), refundticket.UpdatedAtLTE(cutoff)),
			),
		).
		Order(refundticket.ByUpdatedAt(sql.OrderAsc()), refundticket.ByID(sql.OrderAsc())).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*refundbiz.RefundTicket, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizRefundTicket(po))
	}
	return out, nil
}
