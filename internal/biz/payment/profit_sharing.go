package payment

import (
	"context"
	stderrors "errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

const profitSharingAuditTarget = "profit_sharing"

// ProfitSharingUsecase 封装微信支付分账能力：按配置开关启用，
// 统一记录结构化事件日志与后台操作审计（不新增表；机构返点默认仍走站内佣金+提现）。
type ProfitSharingUsecase struct {
	gateway  wechatpay.ProfitSharingGateway
	recorder audit.Recorder
	logger   *slog.Logger
}

// NewProfitSharingUsecase 创建分账用例；gateway 应为按开关装配后的 ProfitSharingGateway。
func NewProfitSharingUsecase(
	gateway wechatpay.ProfitSharingGateway,
	recorder audit.Recorder,
	logger *slog.Logger,
) *ProfitSharingUsecase {
	return &ProfitSharingUsecase{gateway: gateway, recorder: recorder, logger: logger}
}

func (uc *ProfitSharingUsecase) log() *slog.Logger {
	if uc.logger != nil {
		return uc.logger
	}
	return slog.Default()
}

func wrapProfitSharingError(err error) error {
	if err == nil {
		return nil
	}
	if stderrors.Is(err, wechatpay.ErrProfitSharingDisabled) {
		return ErrProfitSharingDisabled.WithCause(err)
	}
	return ErrPaymentGatewayFailed.WithCause(err)
}

func (uc *ProfitSharingUsecase) emitAudit(ctx context.Context, action, targetID string, detail map[string]any) {
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, action, profitSharingAuditTarget, targetID, detail))
}

func (uc *ProfitSharingUsecase) logFailure(ctx context.Context, operation, targetID string, err error) {
	uc.log().ErrorContext(ctx, "分账操作失败",
		slog.String("event", "profit_sharing.failed"),
		slog.String("operation", operation),
		slog.String("target_id", targetID),
		slog.String("error", err.Error()),
	)
}

func receiverRequestDetail(operation string, req *wechatpay.ProfitReceiverRequest) map[string]any {
	detail := map[string]any{"operation": operation}
	if req == nil {
		return detail
	}
	// 不记录真实姓名，只保留分账接收方识别与关系字段
	detail["type"] = req.Type
	detail["account"] = req.Account
	detail["relation_type"] = req.RelationType
	if strings.TrimSpace(req.CustomRelation) != "" {
		detail["custom_relation"] = req.CustomRelation
	}
	if strings.TrimSpace(req.SubMchID) != "" {
		detail["sub_mch_id"] = req.SubMchID
	}
	return detail
}

func receiverResultDetail(res *wechatpay.ProfitReceiverResult) map[string]any {
	if res == nil {
		return nil
	}
	return map[string]any{"type": res.Type, "account": res.Account, "result": res.Result}
}

func profitReceiverRequestSummary(list []wechatpay.ProfitReceiver) ([]map[string]any, int64) {
	out := make([]map[string]any, 0, len(list))
	var total int64
	for _, r := range list {
		out = append(out, map[string]any{
			"type": r.Type, "account": r.Account, "amount": r.Amount, "description": r.Description,
		})
		total += r.Amount
	}
	return out, total
}

func profitReceiverResultsSummary(list []wechatpay.ProfitReceiverResult) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, r := range list {
		item := map[string]any{
			"type": r.Type, "account": r.Account, "amount": r.Amount,
			"description": r.Description, "result": r.Result,
		}
		if r.FailReason != "" {
			item["fail_reason"] = r.FailReason
		}
		out = append(out, item)
	}
	return out
}

func profitSharingResultDetail(res *wechatpay.ProfitSharingResult) map[string]any {
	if res == nil {
		return nil
	}
	return map[string]any{
		"transaction_id": res.TransactionID,
		"out_order_no":   res.OutOrderNo,
		"order_id":       res.OrderID,
		"state":          res.State,
		"receivers":      profitReceiverResultsSummary(res.Receivers),
	}
}

// AddReceiver 添加分账接收方并记录日志/审计。
func (uc *ProfitSharingUsecase) AddReceiver(
	ctx context.Context,
	req *wechatpay.ProfitReceiverRequest,
) (*wechatpay.ProfitReceiverResult, error) {
	detail := receiverRequestDetail("add_receiver", req)
	targetID, receiverType := "", ""
	if req != nil {
		targetID, receiverType = req.Account, req.Type
	}
	if uc.gateway == nil {
		err := fmt.Errorf("分账网关未配置")
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingReceiverAdd, targetID, detail)
		uc.logFailure(ctx, "add_receiver", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	res, err := uc.gateway.AddReceiver(ctx, req)
	if err != nil {
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingReceiverAdd, targetID, detail)
		uc.logFailure(ctx, "add_receiver", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	detail["success"] = true
	if result := receiverResultDetail(res); result != nil {
		detail["result"] = result
	}
	uc.emitAudit(ctx, audit.ActionProfitSharingReceiverAdd, targetID, detail)
	uc.log().InfoContext(ctx, "分账接收方已添加",
		slog.String("event", "profit_sharing.receiver_added"),
		slog.String("type", receiverType),
		slog.String("account", targetID),
	)
	return res, nil
}

// DeleteReceiver 删除分账接收方并记录日志/审计。
func (uc *ProfitSharingUsecase) DeleteReceiver(
	ctx context.Context,
	req *wechatpay.ProfitReceiverRequest,
) error {
	detail := receiverRequestDetail("delete_receiver", req)
	targetID, receiverType := "", ""
	if req != nil {
		targetID, receiverType = req.Account, req.Type
	}
	if uc.gateway == nil {
		err := fmt.Errorf("分账网关未配置")
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingReceiverDelete, targetID, detail)
		uc.logFailure(ctx, "delete_receiver", targetID, err)
		return wrapProfitSharingError(err)
	}
	if err := uc.gateway.DeleteReceiver(ctx, req); err != nil {
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingReceiverDelete, targetID, detail)
		uc.logFailure(ctx, "delete_receiver", targetID, err)
		return wrapProfitSharingError(err)
	}
	detail["success"] = true
	uc.emitAudit(ctx, audit.ActionProfitSharingReceiverDelete, targetID, detail)
	uc.log().InfoContext(ctx, "分账接收方已删除",
		slog.String("event", "profit_sharing.receiver_deleted"),
		slog.String("type", receiverType),
		slog.String("account", targetID),
	)
	return nil
}

// RequestProfitSharing 请求分账并记录请求/结果日志与审计。
func (uc *ProfitSharingUsecase) RequestProfitSharing(
	ctx context.Context,
	req *wechatpay.ProfitSharingRequest,
) (*wechatpay.ProfitSharingResult, error) {
	detail := map[string]any{"operation": "request_profit_sharing"}
	targetID, transactionID := "", ""
	if req != nil {
		targetID, transactionID = req.OutOrderNo, req.TransactionID
		detail["transaction_id"] = req.TransactionID
		detail["out_order_no"] = req.OutOrderNo
		detail["description"] = req.Description
		detail["unfreeze_unsplit"] = req.UnfreezeUnsplit
		if strings.TrimSpace(req.SubMchID) != "" {
			detail["sub_mch_id"] = req.SubMchID
		}
		receivers, total := profitReceiverRequestSummary(req.Receivers)
		detail["receivers"] = receivers
		detail["total_amount"] = total
	}
	if uc.gateway == nil {
		err := fmt.Errorf("分账网关未配置")
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingRequest, targetID, detail)
		uc.logFailure(ctx, "request_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	res, err := uc.gateway.RequestProfitSharing(ctx, req)
	if err != nil {
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingRequest, targetID, detail)
		uc.logFailure(ctx, "request_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	detail["success"] = true
	if result := profitSharingResultDetail(res); result != nil {
		detail["result"] = result
	}
	uc.emitAudit(ctx, audit.ActionProfitSharingRequest, targetID, detail)
	state, orderID := "", ""
	if res != nil {
		state, orderID = res.State, res.OrderID
	}
	receiverCount := 0
	if req != nil {
		receiverCount = len(req.Receivers)
	}
	uc.log().InfoContext(ctx, "已请求分账",
		slog.String("event", "profit_sharing.requested"),
		slog.String("transaction_id", transactionID),
		slog.String("out_order_no", targetID),
		slog.String("order_id", orderID),
		slog.String("state", state),
		slog.Int("receiver_count", receiverCount),
	)
	return res, nil
}

// QueryProfitSharing 查询分账结果并记录日志/审计。
func (uc *ProfitSharingUsecase) QueryProfitSharing(
	ctx context.Context,
	outOrderNo, transactionID string,
) (*wechatpay.ProfitSharingResult, error) {
	detail := map[string]any{
		"operation":      "query_profit_sharing",
		"out_order_no":   outOrderNo,
		"transaction_id": transactionID,
	}
	targetID := strings.TrimSpace(outOrderNo)
	if uc.gateway == nil {
		err := fmt.Errorf("分账网关未配置")
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingQuery, targetID, detail)
		uc.logFailure(ctx, "query_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	res, err := uc.gateway.QueryProfitSharing(ctx, outOrderNo, transactionID)
	if err != nil {
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingQuery, targetID, detail)
		uc.logFailure(ctx, "query_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	detail["success"] = true
	if result := profitSharingResultDetail(res); result != nil {
		detail["result"] = result
	}
	uc.emitAudit(ctx, audit.ActionProfitSharingQuery, targetID, detail)
	state, orderID := "", ""
	if res != nil {
		state, orderID = res.State, res.OrderID
	}
	uc.log().InfoContext(ctx, "已查询分账结果",
		slog.String("event", "profit_sharing.queried"),
		slog.String("transaction_id", transactionID),
		slog.String("out_order_no", outOrderNo),
		slog.String("order_id", orderID),
		slog.String("state", state),
	)
	return res, nil
}

// FinishProfitSharing 完结分账（解冻剩余资金）并记录日志/审计。
func (uc *ProfitSharingUsecase) FinishProfitSharing(
	ctx context.Context,
	req *wechatpay.FinishProfitSharingRequest,
) (*wechatpay.ProfitSharingResult, error) {
	detail := map[string]any{"operation": "finish_profit_sharing"}
	targetID, transactionID := "", ""
	if req != nil {
		targetID, transactionID = req.OutOrderNo, req.TransactionID
		detail["transaction_id"] = req.TransactionID
		detail["out_order_no"] = req.OutOrderNo
		detail["description"] = req.Description
		if strings.TrimSpace(req.SubMchID) != "" {
			detail["sub_mch_id"] = req.SubMchID
		}
	}
	if uc.gateway == nil {
		err := fmt.Errorf("分账网关未配置")
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingFinish, targetID, detail)
		uc.logFailure(ctx, "finish_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	res, err := uc.gateway.FinishProfitSharing(ctx, req)
	if err != nil {
		detail["success"] = false
		detail["error"] = err.Error()
		uc.emitAudit(ctx, audit.ActionProfitSharingFinish, targetID, detail)
		uc.logFailure(ctx, "finish_profit_sharing", targetID, err)
		return nil, wrapProfitSharingError(err)
	}
	detail["success"] = true
	if result := profitSharingResultDetail(res); result != nil {
		detail["result"] = result
	}
	uc.emitAudit(ctx, audit.ActionProfitSharingFinish, targetID, detail)
	state, orderID := "", ""
	if res != nil {
		state, orderID = res.State, res.OrderID
	}
	uc.log().InfoContext(ctx, "分账已完结",
		slog.String("event", "profit_sharing.finished"),
		slog.String("transaction_id", transactionID),
		slog.String("out_order_no", targetID),
		slog.String("order_id", orderID),
		slog.String("state", state),
	)
	return res, nil
}
