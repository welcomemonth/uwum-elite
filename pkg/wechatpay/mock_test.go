package wechatpay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestMockPrepayDeterministicAndValidation(t *testing.T) {
	ctx := context.Background()
	fixed := time.Unix(1700000000, 0)
	gw := NewMockGateway(&Config{Now: func() time.Time { return fixed }})

	req := &PrepayRequest{
		OutTradeNo:  "ORD-001",
		Description: "赛事报名费",
		Amount:      98000,
		OpenID:      "openid-1",
		TimeExpire:  fixed.Add(15 * time.Minute),
	}
	rsp1, err := gw.Prepay(ctx, req)
	if err != nil {
		t.Fatalf("Prepay 失败: %v", err)
	}
	if rsp1.PrepayID != MockPrepayID("ORD-001") {
		t.Fatalf("prepay_id 不稳定: got %s want %s", rsp1.PrepayID, MockPrepayID("ORD-001"))
	}
	if rsp1.PayParams == nil || rsp1.PayParams.Package != "prepay_id="+rsp1.PrepayID {
		t.Fatalf("pay_params 异常: %+v", rsp1.PayParams)
	}
	if rsp1.PayParams.SignType != "RSA" || rsp1.PayParams.PaySign != MockPaySign {
		t.Fatalf("pay_params 签名异常: %+v", rsp1.PayParams)
	}
	if rsp1.PayParams.TimeStamp != "1700000000" {
		t.Fatalf("timeStamp 不匹配: %s", rsp1.PayParams.TimeStamp)
	}
	if rsp1.PayParams.AppID != MockDefaultAppID {
		t.Fatalf("appId 不匹配: %s", rsp1.PayParams.AppID)
	}

	// 重复预下单返回同一 prepay_id。
	rsp2, err := gw.Prepay(ctx, req)
	if err != nil {
		t.Fatalf("重复 Prepay 失败: %v", err)
	}
	if rsp2.PrepayID != rsp1.PrepayID {
		t.Fatalf("重复预下单 prepay_id 不一致: %s vs %s", rsp2.PrepayID, rsp1.PrepayID)
	}

	// 同单号金额不一致应失败。
	bad := *req
	bad.Amount = 100
	if _, err := gw.Prepay(ctx, &bad); err == nil || !IsAPIErrorCode(err, "INVALID_REQUEST") {
		t.Fatalf("同单号不同金额应返回 INVALID_REQUEST，实际: %v", err)
	}

	// PayParams 复用 prepay_id。
	params, err := gw.PayParams(ctx, rsp1.PrepayID)
	if err != nil || params.Package != rsp1.PayParams.Package || params.PaySign != MockPaySign {
		t.Fatalf("PayParams 复用异常: %+v err=%v", params, err)
	}
	if _, err := gw.PayParams(ctx, " "); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("空 prepay_id 应返回 ErrInvalidParam，实际: %v", err)
	}

	// 入参校验。
	cases := []struct {
		name string
		req  *PrepayRequest
		want error
	}{
		{"空参数", nil, ErrInvalidParam},
		{"空单号", &PrepayRequest{Description: "d", Amount: 1, OpenID: "o"}, ErrInvalidParam},
		{"空描述", &PrepayRequest{OutTradeNo: "o", Amount: 1, OpenID: "o"}, ErrInvalidParam},
		{"空 openid", &PrepayRequest{OutTradeNo: "o", Description: "d", Amount: 1}, ErrInvalidParam},
		{"金额为零", &PrepayRequest{OutTradeNo: "o", Description: "d", Amount: 0, OpenID: "o"}, ErrInvalidAmount},
		{"金额为负", &PrepayRequest{OutTradeNo: "o", Description: "d", Amount: -1, OpenID: "o"}, ErrInvalidAmount},
	}
	for _, tc := range cases {
		if _, err := gw.Prepay(ctx, tc.req); !errors.Is(err, tc.want) {
			t.Fatalf("%s: 期望 %v，实际 %v", tc.name, tc.want, err)
		}
	}

	// 失败约定：金额 422 触发 PARAM_ERROR，fail_ 前缀触发 MOCK_FAILURE。
	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "ORD-422", Description: "d", Amount: MockFailAmount, OpenID: "o"}); !IsAPIErrorCode(err, APIErrorCodeParamError) {
		t.Fatalf("金额 422 应返回 PARAM_ERROR，实际: %v", err)
	}
	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "fail_ORD", Description: "d", Amount: 100, OpenID: "o"}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "ORD-2", Description: "fail_desc", Amount: 100, OpenID: "o"}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("描述 fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
}

func TestMockQueryCloseAndMarkPaid(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	// 未知订单查单返回 NOTPAY。
	res, err := gw.QueryOrder(ctx, "UNKNOWN")
	if err != nil {
		t.Fatalf("QueryOrder 失败: %v", err)
	}
	if res.TradeState != TradeStateNotPay || res.TransactionID != "" {
		t.Fatalf("未知订单应返回 NOTPAY，实际: %+v", res)
	}

	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "ORD-1", Description: "d", Amount: 5000, OpenID: "openid-1"}); err != nil {
		t.Fatalf("Prepay 失败: %v", err)
	}
	res, _ = gw.QueryOrder(ctx, "ORD-1")
	if res.TradeState != TradeStateNotPay {
		t.Fatalf("已预下单未支付应 NOTPAY，实际: %+v", res)
	}

	// 标记支付成功。
	data, err := gw.MarkOrderPaid("ORD-1")
	if err != nil {
		t.Fatalf("MarkOrderPaid 失败: %v", err)
	}
	if data.TransactionID != MockTransactionID("ORD-1") {
		t.Fatalf("transaction_id 不稳定: %s", data.TransactionID)
	}
	if data.Amount == nil || data.Amount.Total != 5000 || data.Payer == nil || data.Payer.OpenID != "openid-1" {
		t.Fatalf("支付回调数据异常: %+v", data)
	}
	res, _ = gw.QueryOrder(ctx, "ORD-1")
	if res.TradeState != TradeStateSuccess || res.TransactionID != MockTransactionID("ORD-1") || res.AmountTotal != 5000 {
		t.Fatalf("支付成功查单结果异常: %+v", res)
	}

	// 已支付订单不可关闭。
	if err := gw.CloseOrder(ctx, "ORD-1"); !IsAPIErrorCode(err, APIErrorCodeOrderPaid) {
		t.Fatalf("已支付关单应返回 ORDERPAID，实际: %v", err)
	}

	// 关闭未支付订单。
	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "ORD-2", Description: "d", Amount: 100, OpenID: "o"}); err != nil {
		t.Fatalf("Prepay 失败: %v", err)
	}
	if err := gw.CloseOrder(ctx, "ORD-2"); err != nil {
		t.Fatalf("CloseOrder 失败: %v", err)
	}
	res, _ = gw.QueryOrder(ctx, "ORD-2")
	if res.TradeState != TradeStateClosed {
		t.Fatalf("关单后应返回 CLOSED，实际: %+v", res)
	}
	if _, err := gw.MarkOrderPaid("ORD-2"); err == nil {
		t.Fatalf("已关闭订单不应能标记支付成功")
	}
	if _, err := gw.MarkOrderPaid("NOT-EXIST"); !IsAPIErrorCode(err, APIErrorCodeOrderNotFound) {
		t.Fatalf("不存在订单标记支付应返回 ORDER_NOT_EXIST，实际: %v", err)
	}

	// 直接设置状态。
	if err := gw.SetOrderState("ORD-3", TradeStateSuccess); err != nil {
		t.Fatalf("SetOrderState 失败: %v", err)
	}
	res, _ = gw.QueryOrder(ctx, "ORD-3")
	if res.TradeState != TradeStateSuccess || res.TransactionID != MockTransactionID("ORD-3") {
		t.Fatalf("SetOrderState 后查单异常: %+v", res)
	}

	if _, err := gw.QueryOrder(ctx, " "); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("空单号应返回 ErrInvalidParam，实际: %v", err)
	}
	if err := gw.CloseOrder(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("空单号关单应返回 ErrInvalidParam，实际: %v", err)
	}
}

func TestMockRefundLifecycleAndFailure(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	req := &RefundRequest{
		OutTradeNo:  "ORD-1",
		OutRefundNo: "REF-1",
		Amount:      98000,
		Refund:      30000,
		Reason:      "用户申请",
	}
	r1, err := gw.Refund(ctx, req)
	if err != nil {
		t.Fatalf("Refund 失败: %v", err)
	}
	if r1.RefundID != MockRefundID("REF-1") || r1.Status != RefundStatusProcessing {
		t.Fatalf("退款结果异常: %+v", r1)
	}
	if r1.TransactionID != MockTransactionID("ORD-1") || r1.AmountTotal != 98000 || r1.AmountRefund != 30000 {
		t.Fatalf("退款金额/交易号异常: %+v", r1)
	}
	// 幂等。
	r2, err := gw.Refund(ctx, req)
	if err != nil || r2.RefundID != r1.RefundID || r2.Status != r1.Status {
		t.Fatalf("重复退款应幂等: %+v err=%v", r2, err)
	}

	q, err := gw.QueryRefund(ctx, "REF-1")
	if err != nil || q.Status != RefundStatusProcessing {
		t.Fatalf("QueryRefund 失败: %+v err=%v", q, err)
	}
	if _, err := gw.QueryRefund(ctx, "REF-UNKNOWN"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("未知退款应返回 RESOURCE_NOT_EXISTS，实际: %v", err)
	}

	data, err := gw.MarkRefundSuccess("REF-1")
	if err != nil {
		t.Fatalf("MarkRefundSuccess 失败: %v", err)
	}
	if data.RefundID != r1.RefundID || data.RefundStatus != RefundStatusSuccess || data.Amount == nil || data.Amount.Refund != 30000 {
		t.Fatalf("退款回调数据异常: %+v", data)
	}
	q, _ = gw.QueryRefund(ctx, "REF-1")
	if q.Status != RefundStatusSuccess || q.SuccessTime == "" {
		t.Fatalf("退款成功后查询异常: %+v", q)
	}
	if err := gw.SetRefundStatus("REF-2", RefundStatusClosed); err != nil {
		t.Fatalf("SetRefundStatus 失败: %v", err)
	}
	q, _ = gw.QueryRefund(ctx, "REF-2")
	if q.Status != RefundStatusClosed {
		t.Fatalf("SetRefundStatus 后状态异常: %+v", q)
	}

	// 参数校验。
	if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: "o", OutRefundNo: "r", Amount: 100, Refund: 200}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("退款超过总额应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: "o", OutRefundNo: "r", Amount: 100, Refund: 0}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("退款金额为 0 应返回 ErrInvalidAmount，实际: %v", err)
	}
	// 422 与 fail_ 触发失败。
	if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: "o", OutRefundNo: "REF-422", Amount: 1000, Refund: MockFailAmount}); !IsAPIErrorCode(err, APIErrorCodeParamError) {
		t.Fatalf("退款金额 422 应返回 PARAM_ERROR，实际: %v", err)
	}
	if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: "fail_ORD", OutRefundNo: "REF-X", Amount: 1000, Refund: 100}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("退款 fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
	if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: "o", OutRefundNo: "REF-Y", Amount: 1000, Refund: 100, Reason: "fail_reason"}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("退款原因 fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
}

func TestMockTransferLifecycle(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	req := &TransferRequest{OutBillNo: "WD-1", OpenID: "openid-1", Amount: 10000, Remark: "提现"}
	r1, err := gw.Transfer(ctx, req)
	if err != nil {
		t.Fatalf("Transfer 失败: %v", err)
	}
	if r1.TransferBillNo != MockTransferBillNo("WD-1") || r1.State != TransferStateSuccess || r1.Amount != 10000 {
		t.Fatalf("转账结果异常: %+v", r1)
	}
	// 幂等。
	r2, err := gw.Transfer(ctx, req)
	if err != nil || r2.TransferBillNo != r1.TransferBillNo || r2.State != r1.State {
		t.Fatalf("重复转账应幂等: %+v err=%v", r2, err)
	}
	q, err := gw.QueryTransfer(ctx, "WD-1")
	if err != nil || q.TransferBillNo != r1.TransferBillNo || q.State != TransferStateSuccess {
		t.Fatalf("QueryTransfer 失败: %+v err=%v", q, err)
	}
	if _, err := gw.QueryTransfer(ctx, "UNKNOWN"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("未知转账应返回 RESOURCE_NOT_EXISTS，实际: %v", err)
	}
	if err := gw.SetTransferState("WD-1", TransferStateFailed, "余额不足"); err != nil {
		t.Fatalf("SetTransferState 失败: %v", err)
	}
	q, _ = gw.QueryTransfer(ctx, "WD-1")
	if q.State != TransferStateFailed || q.FailReason != "余额不足" {
		t.Fatalf("转账状态更新异常: %+v", q)
	}
	if err := gw.SetTransferState("WD-2", "ACCEPTED", ""); err != nil {
		t.Fatalf("SetTransferState 新建失败: %v", err)
	}

	if _, err := gw.Transfer(ctx, &TransferRequest{OutBillNo: "", OpenID: "o", Amount: 1}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("空单号应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := gw.Transfer(ctx, &TransferRequest{OutBillNo: "WD-3", OpenID: "o", Amount: 0}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("金额为 0 应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := gw.Transfer(ctx, &TransferRequest{OutBillNo: "WD-4", OpenID: "o", Amount: MockFailAmount}); !IsAPIErrorCode(err, APIErrorCodeParamError) {
		t.Fatalf("转账金额 422 应返回 PARAM_ERROR，实际: %v", err)
	}
	if _, err := gw.Transfer(ctx, &TransferRequest{OutBillNo: "fail_WD", OpenID: "o", Amount: 100}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("转账 fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
}

func TestMockProfitSharing(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	recv, err := gw.AddReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1", RelationType: "USER"})
	if err != nil || recv.Result != "SUCCESS" {
		t.Fatalf("AddReceiver 失败: %+v err=%v", recv, err)
	}
	if _, err := gw.AddReceiver(ctx, &ProfitReceiverRequest{Type: "", Account: "a"}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("缺少 type 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := gw.AddReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "fail_acc"}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("fail_ 账户应返回 MOCK_FAILURE，实际: %v", err)
	}

	req := &ProfitSharingRequest{
		TransactionID: "TX-1",
		OutOrderNo:    "PS-1",
		Description:   "机构返点",
		Receivers: []ProfitReceiver{
			{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 1000, Description: "返点"},
		},
	}
	res, err := gw.RequestProfitSharing(ctx, req)
	if err != nil {
		t.Fatalf("RequestProfitSharing 失败: %v", err)
	}
	if res.OrderID != MockProfitOrderID("PS-1") || res.State != ProfitSharingStateFinished || len(res.Receivers) != 1 {
		t.Fatalf("分账结果异常: %+v", res)
	}
	if res.Receivers[0].Result != "SUCCESS" || res.Receivers[0].Amount != 1000 {
		t.Fatalf("分账接收方结果异常: %+v", res.Receivers[0])
	}
	// 幂等。
	res2, err := gw.RequestProfitSharing(ctx, req)
	if err != nil || res2.OrderID != res.OrderID {
		t.Fatalf("重复分账应幂等: %+v err=%v", res2, err)
	}
	q, err := gw.QueryProfitSharing(ctx, "PS-1", "TX-1")
	if err != nil || q.OrderID != res.OrderID || q.State != ProfitSharingStateFinished {
		t.Fatalf("QueryProfitSharing 失败: %+v err=%v", q, err)
	}
	if _, err := gw.QueryProfitSharing(ctx, "PS-1", "TX-WRONG"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("交易号不匹配应返回 RESOURCE_NOT_EXISTS，实际: %v", err)
	}
	if _, err := gw.QueryProfitSharing(ctx, "PS-UNKNOWN", "TX-UNKNOWN"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("未知分账单应返回 RESOURCE_NOT_EXISTS，实际: %v", err)
	}
	if _, err := gw.QueryProfitSharing(ctx, "PS-1", ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("缺少 transaction_id 应返回 ErrInvalidParam，实际: %v", err)
	}

	// 完结分账。
	fin, err := gw.FinishProfitSharing(ctx, &FinishProfitSharingRequest{TransactionID: "TX-1", OutOrderNo: "PS-1", Description: "完结"})
	if err != nil || fin.State != ProfitSharingStateFinished {
		t.Fatalf("FinishProfitSharing 失败: %+v err=%v", fin, err)
	}
	fin2, err := gw.FinishProfitSharing(ctx, &FinishProfitSharingRequest{TransactionID: "TX-2", OutOrderNo: "PS-2"})
	if err != nil || fin2.OrderID != MockProfitOrderID("PS-2") || fin2.State != ProfitSharingStateFinished {
		t.Fatalf("FinishProfitSharing 新建失败: %+v err=%v", fin2, err)
	}

	// 删除接收方。
	if err := gw.DeleteReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"}); err != nil {
		t.Fatalf("DeleteReceiver 失败: %v", err)
	}
	if err := gw.DeleteReceiver(ctx, &ProfitReceiverRequest{Type: "", Account: ""}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("删除接收方缺少参数应返回 ErrInvalidParam，实际: %v", err)
	}

	// 校验与失败触发。
	if _, err := gw.RequestProfitSharing(ctx, &ProfitSharingRequest{TransactionID: "TX", OutOrderNo: "PS-3"}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("缺少接收方应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := gw.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX", OutOrderNo: "PS-4",
		Receivers: []ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "a", Amount: 0}},
	}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("分账金额为 0 应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := gw.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX", OutOrderNo: "PS-5",
		Receivers: []ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "a", Amount: MockFailAmount}},
	}); !IsAPIErrorCode(err, APIErrorCodeParamError) {
		t.Fatalf("分账金额 422 应返回 PARAM_ERROR，实际: %v", err)
	}
	if _, err := gw.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX", OutOrderNo: "fail_PS",
		Receivers: []ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "a", Amount: 100}},
	}); !IsAPIErrorCode(err, APIErrorCodeMockFailure) {
		t.Fatalf("分账 fail_ 前缀应返回 MOCK_FAILURE，实际: %v", err)
	}
	if _, err := gw.FinishProfitSharing(ctx, &FinishProfitSharingRequest{TransactionID: "", OutOrderNo: "PS"}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("完结分账缺少交易号应返回 ErrInvalidParam，实际: %v", err)
	}
}

func TestMockResetAndConcurrency(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	const workers = 8
	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds*4)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < rounds; j++ {
				no := "ORD-" + string(rune('A'+i)) + "-" + string(rune('0'+j%10))
				if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: no, Description: "d", Amount: int64(100 + j), OpenID: "o"}); err != nil {
					errs <- err
				}
				if _, err := gw.QueryOrder(ctx, no); err != nil {
					errs <- err
				}
				if _, err := gw.Refund(ctx, &RefundRequest{OutTradeNo: no, OutRefundNo: "R-" + no, Amount: 1000, Refund: 100}); err != nil {
					errs <- err
				}
				if _, err := gw.Transfer(ctx, &TransferRequest{OutBillNo: "WD-" + no, OpenID: "o", Amount: 100}); err != nil {
					errs <- err
				}
				if _, err := gw.QueryTransfer(ctx, "WD-"+no); err != nil && !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
					errs <- err
				}
				if j%5 == 0 {
					gw.Reset()
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发操作出现错误: %v", err)
	}

	// Reset 清空状态。
	gw.Reset()
	if _, err := gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "ORD-R", Description: "d", Amount: 100, OpenID: "o"}); err != nil {
		t.Fatalf("Prepay 失败: %v", err)
	}
	if _, err := gw.QueryRefund(ctx, "R-ORD-R"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("Reset 后退款应不存在，实际: %v", err)
	}
	if _, err := gw.QueryTransfer(ctx, "WD-ORD-R"); !IsAPIErrorCode(err, APIErrorCodeResourceMissing) {
		t.Fatalf("Reset 后转账应不存在，实际: %v", err)
	}
}

func TestMockNotifyPlaintext(t *testing.T) {
	gw := NewMockGateway(nil)

	// 直接明文 resource JSON。
	pay := &PayNotifyData{
		OutTradeNo:    "ORD-P1",
		TransactionID: "TX-P1",
		TradeState:    TradeStateSuccess,
		Amount:        &NotifyAmount{Total: 98000, Currency: "CNY"},
	}
	body, _ := json.Marshal(pay)
	env, err := gw.VerifyAndDecryptNotify(nil, body)
	if err != nil {
		t.Fatalf("明文支付回调失败: %v", err)
	}
	got, err := env.PayResource()
	if err != nil || got.OutTradeNo != "ORD-P1" || got.Amount.Total != 98000 {
		t.Fatalf("明文支付回调解析异常: %+v err=%v", got, err)
	}
	if !bytes.Equal(env.RawBody, body) {
		t.Fatalf("RawBody 应保存原始报文")
	}

	// 明文信封（{"resource": {...}}）。
	envelopeBody, _ := json.Marshal(map[string]any{
		"id":            "EV-1",
		"event_type":    "REFUND.SUCCESS",
		"resource_type": "encrypt-resource",
		"resource": map[string]any{
			"out_trade_no":  "ORD-P1",
			"out_refund_no": "REF-P1",
			"refund_id":     "RF-P1",
			"refund_status": "SUCCESS",
			"amount":        map[string]any{"total": 98000, "refund": 30000},
		},
	})
	env, err = gw.VerifyAndDecryptNotify(http.Header{}, envelopeBody)
	if err != nil {
		t.Fatalf("明文信封退款回调失败: %v", err)
	}
	if env.ID != "EV-1" || env.ResourceType != "encrypt-resource" {
		t.Fatalf("明文信封元数据异常: %+v", env)
	}
	refund, err := env.RefundResource()
	if err != nil || refund.RefundID != "RF-P1" || refund.Amount.Refund != 30000 {
		t.Fatalf("明文退款回调解析异常: %+v err=%v", refund, err)
	}

	// 非法报文。
	if _, err := gw.VerifyAndDecryptNotify(nil, nil); !errors.Is(err, ErrInvalidNotifyPayload) {
		t.Fatalf("空报文应返回 ErrInvalidNotifyPayload，实际: %v", err)
	}
	if _, err := gw.VerifyAndDecryptNotify(nil, []byte("{bad")); !errors.Is(err, ErrInvalidNotifyPayload) {
		t.Fatalf("非法 JSON 应返回 ErrInvalidNotifyPayload，实际: %v", err)
	}
	if _, err := gw.VerifyAndDecryptNotify(nil, []byte(`{"resource":"not-object"}`)); !errors.Is(err, ErrInvalidNotifyPayload) {
		t.Fatalf("resource 非对象应返回 ErrInvalidNotifyPayload，实际: %v", err)
	}
}

func TestMockNotifySignedAndRejections(t *testing.T) {
	gw := NewMockGateway(nil)
	now := time.Now()

	// 用 mock 内置密钥构造合法签名加密支付回调。
	pay := &PayNotifyData{
		OutTradeNo:    "ORD-S1",
		TransactionID: "TX-S1",
		TradeState:    TradeStateSuccess,
		Amount:        &NotifyAmount{Total: 5000, Currency: "CNY"},
	}
	signed, err := gw.BuildPayNotify(pay, WithNotifyID("EV-S1"), WithNotifyTimestamp(now))
	if err != nil {
		t.Fatalf("BuildPayNotify 失败: %v", err)
	}
	if signed.Serial != MockNotifySerial {
		t.Fatalf("serial 异常: %s", signed.Serial)
	}
	env, err := gw.VerifyAndDecryptNotify(signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("验签解密失败: %v", err)
	}
	if env.ID != "EV-S1" || env.EventType != "TRANSACTION.SUCCESS" || env.OriginalType != "transaction" || env.Serial != MockNotifySerial {
		t.Fatalf("回调信封字段异常: %+v", env)
	}
	decoded, err := env.PayResource()
	if err != nil || decoded.OutTradeNo != "ORD-S1" || decoded.TransactionID != "TX-S1" || decoded.AppID != MockDefaultAppID || decoded.MchID != MockDefaultMchID {
		t.Fatalf("签名回调解析异常: %+v err=%v", decoded, err)
	}
	if !bytes.Equal(env.RawBody, signed.Body) {
		t.Fatalf("RawBody 未保存")
	}

	// 篡改 body：验签失败。
	tampered := append([]byte(" "), signed.Body...)
	if _, err := gw.VerifyAndDecryptNotify(signed.Headers, tampered); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改 body 应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 错误序列号：ErrSerialMismatch。
	badSerial := signed.Headers.Clone()
	badSerial.Set(HeaderSerial, "WRONG-SERIAL")
	if _, err := gw.VerifyAndDecryptNotify(badSerial, signed.Body); !errors.Is(err, ErrSerialMismatch) {
		t.Fatalf("错误序列号应返回 ErrSerialMismatch，实际: %v", err)
	}
	// 过期时间戳：ErrInvalidTimestamp。
	expired, err := gw.BuildPayNotify(pay, WithNotifyTimestamp(now.Add(-10*time.Minute)))
	if err != nil {
		t.Fatalf("构造过期回调失败: %v", err)
	}
	if _, err := gw.VerifyAndDecryptNotify(expired.Headers, expired.Body); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("过期时间戳应返回 ErrInvalidTimestamp，实际: %v", err)
	}
	// 未来时间戳。
	future, _ := gw.BuildPayNotify(pay, WithNotifyTimestamp(now.Add(10*time.Minute)))
	if _, err := gw.VerifyAndDecryptNotify(future.Headers, future.Body); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("未来时间戳应返回 ErrInvalidTimestamp，实际: %v", err)
	}
	// 错误签名。
	badSign := signed.Headers.Clone()
	badSign.Set(HeaderSignature, "aW52YWxpZA==")
	if _, err := gw.VerifyAndDecryptNotify(badSign, signed.Body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("错误签名应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 缺少请求头。
	if _, err := gw.VerifyAndDecryptNotify(http.Header{}, signed.Body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("缺少请求头应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 时间戳格式非法。
	badTS := signed.Headers.Clone()
	badTS.Set(HeaderTimestamp, "not-a-timestamp")
	if _, err := gw.VerifyAndDecryptNotify(badTS, signed.Body); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("非法时间戳应返回 ErrInvalidTimestamp，实际: %v", err)
	}

	// 退款回调签名加密。
	if _, err := gw.Refund(context.Background(), &RefundRequest{OutTradeNo: "ORD-S1", OutRefundNo: "REF-S1", Amount: 5000, Refund: 2000}); err != nil {
		t.Fatalf("Refund 失败: %v", err)
	}
	refundData, err := gw.MarkRefundSuccess("REF-S1")
	if err != nil {
		t.Fatalf("MarkRefundSuccess 失败: %v", err)
	}
	signedRefund, err := gw.BuildRefundNotify(refundData, WithNotifyTimestamp(now))
	if err != nil {
		t.Fatalf("BuildRefundNotify 失败: %v", err)
	}
	refundEnv, err := gw.VerifyAndDecryptNotify(signedRefund.Headers, signedRefund.Body)
	if err != nil {
		t.Fatalf("退款回调验签解密失败: %v", err)
	}
	if refundEnv.EventType != "REFUND.SUCCESS" || refundEnv.OriginalType != "refund" {
		t.Fatalf("退款回调信封异常: %+v", refundEnv)
	}
	gotRefund, err := refundEnv.RefundResource()
	if err != nil || gotRefund.RefundID != MockRefundID("REF-S1") || gotRefund.RefundStatus != RefundStatusSuccess || gotRefund.Amount.Refund != 2000 {
		t.Fatalf("退款回调解析异常: %+v err=%v", gotRefund, err)
	}
}

func TestMockClockInjection(t *testing.T) {
	fixed := time.Unix(1700000000, 0)
	gw := NewMockGateway(&Config{Now: func() time.Time { return fixed }})
	_, _ = gw.Prepay(context.Background(), &PrepayRequest{OutTradeNo: "ORD-C", Description: "d", Amount: 100, OpenID: "o"})
	data, err := gw.MarkOrderPaid("ORD-C")
	if err != nil {
		t.Fatalf("MarkOrderPaid 失败: %v", err)
	}
	if data.SuccessTime != fixed.UTC().Format(time.RFC3339) {
		t.Fatalf("时钟注入未生效: %s", data.SuccessTime)
	}
}

func TestMockSigningKeyNotPersisted(t *testing.T) {
	// 仅校验动态生成密钥可用于签名（不落盘、不读取仓库文件）。
	gw := NewMockGateway(nil)
	key, err := gw.signingKey()
	if err != nil {
		t.Fatalf("生成签名密钥失败: %v", err)
	}
	if key == nil || key.N.BitLen() < 2048 {
		t.Fatalf("密钥长度异常: %v", key)
	}
}

func TestParsePlatformCertSerialWithSelfSignedCert(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 RSA 密钥失败: %v", err)
	}
	certPEM, serial := generateSelfSignedCert(t, key)
	got, err := parsePlatformCertSerial(certPEM)
	if err != nil {
		t.Fatalf("解析证书序列号失败: %v", err)
	}
	if got != serial {
		t.Fatalf("证书序列号不匹配: got %s want %s", got, serial)
	}
}

func generateSelfSignedCert(t *testing.T, key *rsa.PrivateKey) (certPEM []byte, serialHex string) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: bigIntFromInt64(0x1234abcd),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("创建自签证书失败: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), "1234ABCD"
}

func writeTempFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	return path
}

func TestMockTransferFailOnceAndAlwaysFailByRecipient(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)

	// fail_once：同一 out_bill_no 首次 FAIL、重试 SUCCESS
	req := &TransferRequest{OutBillNo: "WD-ONCE", OpenID: "fail_once_openid", Amount: 1000, Remark: "提现"}
	first, err := gw.Transfer(ctx, req)
	if err != nil || first.State != TransferStateFailed || first.FailReason == "" {
		t.Fatalf("fail_once 首次应失败: res=%+v err=%v", first, err)
	}
	q, err := gw.QueryTransfer(ctx, "WD-ONCE")
	if err != nil || q.State != TransferStateFailed {
		t.Fatalf("首次失败后查询应为 FAIL: res=%+v err=%v", q, err)
	}
	second, err := gw.Transfer(ctx, req)
	if err != nil || second.State != TransferStateSuccess || second.TransferBillNo != MockTransferBillNo("WD-ONCE") {
		t.Fatalf("fail_once 重试应成功: res=%+v err=%v", second, err)
	}
	third, err := gw.Transfer(ctx, req)
	if err != nil || third.State != TransferStateSuccess || third.TransferBillNo != second.TransferBillNo {
		t.Fatalf("成功后应保持幂等: res=%+v err=%v", third, err)
	}

	// 收款人姓名（user_name）同样支持 fail_once
	nameReq := &TransferRequest{OutBillNo: "WD-NAME-ONCE", OpenID: "openid-normal", UserName: "fail_once_张三", Amount: 1000}
	if res, err := gw.Transfer(ctx, nameReq); err != nil || res.State != TransferStateFailed {
		t.Fatalf("姓名 fail_once 首次应失败: res=%+v err=%v", res, err)
	}
	if res, err := gw.Transfer(ctx, nameReq); err != nil || res.State != TransferStateSuccess {
		t.Fatalf("姓名 fail_once 重试应成功: res=%+v err=%v", res, err)
	}

	// fail_ 前缀始终失败
	alwaysReq := &TransferRequest{OutBillNo: "WD-ALWAYS", OpenID: "fail_always_openid", Amount: 1000}
	for i := 0; i < 2; i++ {
		res, err := gw.Transfer(ctx, alwaysReq)
		if err != nil || res.State != TransferStateFailed {
			t.Fatalf("fail_ 前缀第 %d 次应失败: res=%+v err=%v", i+1, res, err)
		}
	}
}

func TestMockQueryRefundWatchdogPrefixes(t *testing.T) {
	ctx := context.Background()
	gw := NewMockGateway(nil)
	cases := []struct {
		outRefundNo string
		reason      string
		wantStatus  string
		wantErrCode string
	}{
		{"REF-NORMAL", "普通退赛", RefundStatusProcessing, ""},
		{"REF-SUCCESS", MockQuerySuccessPrefix + "退赛", RefundStatusSuccess, ""},
		{"REF-CLOSED", MockQueryClosedPrefix + "退赛", RefundStatusClosed, ""},
		{"REF-ABNORMAL", MockQueryAbnormalPrefix + "退赛", RefundStatusAbnormal, ""},
		{"REF-FAIL", MockQueryFailPrefix + "退赛", "", "SYSTEM_ERROR"},
	}
	for _, tc := range cases {
		if _, err := gw.Refund(ctx, &RefundRequest{
			OutTradeNo: "ORD-" + tc.outRefundNo, OutRefundNo: tc.outRefundNo,
			Amount: 1000, Refund: 500, Reason: tc.reason,
		}); err != nil {
			t.Fatalf("Refund %s 失败: %v", tc.outRefundNo, err)
		}
		res, err := gw.QueryRefund(ctx, tc.outRefundNo)
		if tc.wantErrCode != "" {
			if !IsAPIErrorCode(err, tc.wantErrCode) {
				t.Fatalf("QueryRefund %s 应返回 %s，实际 res=%+v err=%v", tc.outRefundNo, tc.wantErrCode, res, err)
			}
			continue
		}
		if err != nil || res == nil || res.Status != tc.wantStatus {
			t.Fatalf("QueryRefund %s 期望状态 %s，实际 res=%+v err=%v", tc.outRefundNo, tc.wantStatus, res, err)
		}
		if tc.wantStatus == RefundStatusSuccess && res.SuccessTime == "" {
			t.Fatalf("SUCCESS 查询应带 success_time: %+v", res)
		}
	}
}
