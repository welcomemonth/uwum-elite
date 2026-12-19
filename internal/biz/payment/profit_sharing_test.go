package payment

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

type fakeProfitSharingGateway struct {
	addCalls     int
	deleteCalls  int
	requestCalls int
	queryCalls   int
	finishCalls  int

	addReq     *wechatpay.ProfitReceiverRequest
	deleteReq  *wechatpay.ProfitReceiverRequest
	requestReq *wechatpay.ProfitSharingRequest
	queryOut   string
	queryTx    string
	finishReq  *wechatpay.FinishProfitSharingRequest

	err error
}

func (g *fakeProfitSharingGateway) AddReceiver(_ context.Context, req *wechatpay.ProfitReceiverRequest) (*wechatpay.ProfitReceiverResult, error) {
	g.addCalls++
	g.addReq = req
	if g.err != nil {
		return nil, g.err
	}
	return &wechatpay.ProfitReceiverResult{Type: req.Type, Account: req.Account, Result: "SUCCESS"}, nil
}

func (g *fakeProfitSharingGateway) DeleteReceiver(_ context.Context, req *wechatpay.ProfitReceiverRequest) error {
	g.deleteCalls++
	g.deleteReq = req
	return g.err
}

func (g *fakeProfitSharingGateway) RequestProfitSharing(_ context.Context, req *wechatpay.ProfitSharingRequest) (*wechatpay.ProfitSharingResult, error) {
	g.requestCalls++
	g.requestReq = req
	if g.err != nil {
		return nil, g.err
	}
	var total int64
	results := make([]wechatpay.ProfitReceiverResult, 0, len(req.Receivers))
	for _, r := range req.Receivers {
		total += r.Amount
		results = append(results, wechatpay.ProfitReceiverResult{
			Type: r.Type, Account: r.Account, Amount: r.Amount, Result: "SUCCESS",
		})
	}
	return &wechatpay.ProfitSharingResult{
		TransactionID: req.TransactionID, OutOrderNo: req.OutOrderNo,
		OrderID: wechatpay.MockProfitOrderID(req.OutOrderNo),
		State:   wechatpay.ProfitSharingStateFinished, Receivers: results,
	}, nil
}

func (g *fakeProfitSharingGateway) QueryProfitSharing(_ context.Context, outOrderNo, transactionID string) (*wechatpay.ProfitSharingResult, error) {
	g.queryCalls++
	g.queryOut, g.queryTx = outOrderNo, transactionID
	if g.err != nil {
		return nil, g.err
	}
	return &wechatpay.ProfitSharingResult{
		TransactionID: transactionID, OutOrderNo: outOrderNo,
		OrderID: wechatpay.MockProfitOrderID(outOrderNo),
		State:   wechatpay.ProfitSharingStateFinished,
	}, nil
}

func (g *fakeProfitSharingGateway) FinishProfitSharing(_ context.Context, req *wechatpay.FinishProfitSharingRequest) (*wechatpay.ProfitSharingResult, error) {
	g.finishCalls++
	g.finishReq = req
	if g.err != nil {
		return nil, g.err
	}
	return &wechatpay.ProfitSharingResult{
		TransactionID: req.TransactionID, OutOrderNo: req.OutOrderNo,
		OrderID: wechatpay.MockProfitOrderID(req.OutOrderNo),
		State:   wechatpay.ProfitSharingStateFinished,
	}, nil
}

func requireProfitSharingReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误 reason=%s，实际为 nil", want)
	}
	if got := kerrors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func newProfitSharingFixture(t *testing.T, enabled bool) (*ProfitSharingUsecase, *fakeProfitSharingGateway, *fakeAuditRecorder, *bytes.Buffer) {
	t.Helper()
	gw := &fakeProfitSharingGateway{}
	recorder := &fakeAuditRecorder{}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	gateway := wechatpay.NewProfitSharingGateway(gw, enabled)
	return NewProfitSharingUsecase(gateway, recorder, logger), gw, recorder, &buf
}

func auditDetails(t *testing.T, e audit.Entry) map[string]any {
	t.Helper()
	d, ok := e.Detail.(map[string]any)
	if !ok {
		t.Fatalf("审计 detail 应为 map，实际=%T", e.Detail)
	}
	return d
}

func TestProfitSharingUsecase_SuccessAuditsAndLogs(t *testing.T) {
	ctx := context.Background()
	uc, gw, recorder, buf := newProfitSharingFixture(t, true)

	recvReq := &wechatpay.ProfitReceiverRequest{
		Type: "PERSONAL_OPENID", Account: "openid-inst-1", Name: "张三", RelationType: "USER",
	}
	recv, err := uc.AddReceiver(ctx, recvReq)
	if err != nil || recv == nil || recv.Result != "SUCCESS" {
		t.Fatalf("AddReceiver 失败: res=%+v err=%v", recv, err)
	}
	if gw.addCalls != 1 || gw.addReq != recvReq {
		t.Fatalf("网关调用异常: calls=%d", gw.addCalls)
	}
	if err := uc.DeleteReceiver(ctx, recvReq); err != nil || gw.deleteCalls != 1 {
		t.Fatalf("DeleteReceiver 失败: err=%v calls=%d", err, gw.deleteCalls)
	}

	shareReq := &wechatpay.ProfitSharingRequest{
		TransactionID: "4200011601", OutOrderNo: "PS-1601", Description: "机构返点",
		Receivers: []wechatpay.ProfitReceiver{
			{Type: "PERSONAL_OPENID", Account: "openid-inst-1", Amount: 1000, Description: "返点1"},
			{Type: "PERSONAL_OPENID", Account: "openid-inst-2", Amount: 500, Description: "返点2"},
		},
	}
	shareRes, err := uc.RequestProfitSharing(ctx, shareReq)
	if err != nil || shareRes == nil || shareRes.OrderID != wechatpay.MockProfitOrderID("PS-1601") {
		t.Fatalf("RequestProfitSharing 失败: res=%+v err=%v", shareRes, err)
	}
	if gw.requestCalls != 1 {
		t.Fatalf("RequestProfitSharing 网关调用次数异常: %d", gw.requestCalls)
	}
	if _, err := uc.QueryProfitSharing(ctx, "PS-1601", "4200011601"); err != nil || gw.queryCalls != 1 {
		t.Fatalf("QueryProfitSharing 失败: err=%v calls=%d", err, gw.queryCalls)
	}
	if _, err := uc.FinishProfitSharing(ctx, &wechatpay.FinishProfitSharingRequest{
		TransactionID: "4200011601", OutOrderNo: "PS-1601", Description: "完结分账",
	}); err != nil || gw.finishCalls != 1 {
		t.Fatalf("FinishProfitSharing 失败: err=%v calls=%d", err, gw.finishCalls)
	}

	// 审计：每个操作均写入 admin_logs action/target/detail（成功结果）
	wantActions := []string{
		audit.ActionProfitSharingReceiverAdd,
		audit.ActionProfitSharingReceiverDelete,
		audit.ActionProfitSharingRequest,
		audit.ActionProfitSharingQuery,
		audit.ActionProfitSharingFinish,
	}
	gotActions := recorder.actions()
	if len(gotActions) != len(wantActions) {
		t.Fatalf("审计动作数量异常: got=%v want=%v", gotActions, wantActions)
	}
	for i, want := range wantActions {
		if gotActions[i] != want {
			t.Fatalf("第 %d 条审计动作期望 %s，实际 %s", i, want, gotActions[i])
		}
		e := recorder.entries[i]
		if e.TargetType != "profit_sharing" {
			t.Fatalf("审计 target_type 异常: %+v", e)
		}
		d := auditDetails(t, e)
		if d["success"] != true {
			t.Fatalf("成功操作审计应记录 success=true: %+v", d)
		}
	}
	if recorder.entries[0].TargetID != "openid-inst-1" || recorder.entries[2].TargetID != "PS-1601" ||
		recorder.entries[3].TargetID != "PS-1601" || recorder.entries[4].TargetID != "PS-1601" {
		t.Fatalf("审计 target_id 异常: %+v", recorder.entries)
	}
	reqDetail := auditDetails(t, recorder.entries[2])
	if reqDetail["total_amount"] != int64(1500) || reqDetail["operation"] != "request_profit_sharing" {
		t.Fatalf("分账请求审计 detail 异常: %+v", reqDetail)
	}
	resultDetail, ok := reqDetail["result"].(map[string]any)
	if !ok || resultDetail["state"] != wechatpay.ProfitSharingStateFinished ||
		resultDetail["order_id"] != wechatpay.MockProfitOrderID("PS-1601") {
		t.Fatalf("分账结果审计 detail 异常: %+v", reqDetail)
	}
	// 审计不应包含收款人真实姓名
	if _, hasName := auditDetails(t, recorder.entries[0])["name"]; hasName {
		t.Fatalf("审计不应记录收款人真实姓名: %+v", recorder.entries[0].Detail)
	}

	// 结构化事件日志
	logText := buf.String()
	for _, event := range []string{
		"profit_sharing.receiver_added",
		"profit_sharing.receiver_deleted",
		"profit_sharing.requested",
		"profit_sharing.queried",
		"profit_sharing.finished",
	} {
		if !strings.Contains(logText, `"event":"`+event+`"`) {
			t.Fatalf("日志缺少事件 %s: %s", event, logText)
		}
	}
	if strings.Contains(logText, "profit_sharing.failed") {
		t.Fatalf("成功操作不应输出失败日志: %s", logText)
	}
}

func TestProfitSharingUsecase_DisabledBySwitch(t *testing.T) {
	ctx := context.Background()
	uc, gw, recorder, buf := newProfitSharingFixture(t, false)

	_, err := uc.AddReceiver(ctx, &wechatpay.ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())
	err = uc.DeleteReceiver(ctx, &wechatpay.ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())
	_, err = uc.RequestProfitSharing(ctx, &wechatpay.ProfitSharingRequest{
		TransactionID: "TX-1", OutOrderNo: "PS-1",
		Receivers: []wechatpay.ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 100}},
	})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())
	_, err = uc.QueryProfitSharing(ctx, "PS-1", "TX-1")
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())
	_, err = uc.FinishProfitSharing(ctx, &wechatpay.FinishProfitSharingRequest{TransactionID: "TX-1", OutOrderNo: "PS-1"})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())

	if gw.addCalls+gw.deleteCalls+gw.requestCalls+gw.queryCalls+gw.finishCalls != 0 {
		t.Fatalf("开关关闭时不应调用底层网关")
	}
	if len(recorder.entries) != 5 {
		t.Fatalf("禁用调用也应记录失败审计: %d", len(recorder.entries))
	}
	for _, e := range recorder.entries {
		d := auditDetails(t, e)
		if d["success"] != false || !strings.Contains(d["error"].(string), "未开启") {
			t.Fatalf("禁用审计 detail 异常: %+v", d)
		}
	}
	if !strings.Contains(buf.String(), `"event":"profit_sharing.failed"`) {
		t.Fatalf("禁用调用应输出 profit_sharing.failed 日志: %s", buf.String())
	}
}

func TestProfitSharingUsecase_GatewayFailureAndNilGateway(t *testing.T) {
	ctx := context.Background()
	uc, gw, recorder, buf := newProfitSharingFixture(t, true)
	gw.err = &wechatpay.APIError{Code: "SYSTEM_ERROR", Message: "系统繁忙", HTTPStatus: 500}

	_, err := uc.AddReceiver(ctx, &wechatpay.ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-fail"})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	if err := uc.DeleteReceiver(ctx, &wechatpay.ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-fail"}); err == nil {
		t.Fatal("DeleteReceiver 网关失败应返回错误")
	} else {
		requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	}
	if _, err := uc.RequestProfitSharing(ctx, &wechatpay.ProfitSharingRequest{
		TransactionID: "TX-F", OutOrderNo: "PS-F",
		Receivers: []wechatpay.ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "openid-fail", Amount: 100}},
	}); err == nil {
		t.Fatal("RequestProfitSharing 网关失败应返回错误")
	} else {
		requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	}
	if _, err := uc.QueryProfitSharing(ctx, "PS-F", "TX-F"); err == nil {
		t.Fatal("QueryProfitSharing 网关失败应返回错误")
	} else {
		requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	}
	if _, err := uc.FinishProfitSharing(ctx, &wechatpay.FinishProfitSharingRequest{TransactionID: "TX-F", OutOrderNo: "PS-F"}); err == nil {
		t.Fatal("FinishProfitSharing 网关失败应返回错误")
	} else {
		requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	}

	if len(recorder.entries) != 5 {
		t.Fatalf("失败操作应记录 5 条审计，实际=%d", len(recorder.entries))
	}
	for _, e := range recorder.entries {
		d := auditDetails(t, e)
		if d["success"] != false || !strings.Contains(d["error"].(string), "系统繁忙") {
			t.Fatalf("失败审计 detail 异常: %+v", d)
		}
	}
	if strings.Count(buf.String(), `"event":"profit_sharing.failed"`) != 5 {
		t.Fatalf("失败操作应输出 5 条 profit_sharing.failed 日志: %s", buf.String())
	}

	// 网关未配置（nil）：返回 PAYMENT_GATEWAY_FAILED，且不 panic
	nilUC := NewProfitSharingUsecase(nil, nil, nil)
	_, err = nilUC.AddReceiver(ctx, nil)
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	if err := nilUC.DeleteReceiver(ctx, nil); err == nil {
		t.Fatal("nil 网关 DeleteReceiver 应返回错误")
	}
	if _, err := nilUC.RequestProfitSharing(ctx, nil); err == nil {
		t.Fatal("nil 网关 RequestProfitSharing 应返回错误")
	}
	if _, err := nilUC.QueryProfitSharing(ctx, "", ""); err == nil {
		t.Fatal("nil 网关 QueryProfitSharing 应返回错误")
	}
	if _, err := nilUC.FinishProfitSharing(ctx, nil); err == nil {
		t.Fatal("nil 网关 FinishProfitSharing 应返回错误")
	}

	// 开关关闭时返回 PROFIT_SHARING_DISABLED，不误判为网关故障
	_, err = NewProfitSharingUsecase(wechatpay.NewProfitSharingGateway(gw, false), nil, nil).
		AddReceiver(ctx, &wechatpay.ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "a"})
	requireProfitSharingReason(t, err, paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String())
}
