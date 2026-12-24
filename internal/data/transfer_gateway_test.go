package data

import (
	"context"
	"strings"
	"testing"

	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

func TestWechatTransferGateway_AdapterWithMockGateway(t *testing.T) {
	ctx := context.Background()
	mockGW := wechatpay.NewMockGateway(&wechatpay.Config{Mock: true})
	adapter := NewTransferGateway(mockGW)

	// 正常转账：wx_transfer_no -> out_bill_no，transfer_bill_no 映射为 TransferID
	res, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{
		WxTransferNo: "WX-OK-1", OpenID: "openid-1", PayeeName: "张三", Amount: 900, Remark: "",
	})
	if err != nil || res == nil || res.State != institutionbiz.TransferStateSuccess ||
		res.TransferID != wechatpay.MockTransferBillNo("WX-OK-1") || res.FailReason != "" {
		t.Fatalf("转账适配结果异常: res=%+v err=%v", res, err)
	}
	q, err := adapter.QueryTransfer(ctx, "WX-OK-1")
	if err != nil || q == nil || q.State != institutionbiz.TransferStateSuccess || q.TransferID != res.TransferID {
		t.Fatalf("查询转账适配结果异常: res=%+v err=%v", q, err)
	}

	// fail_once：同一 wx_transfer_no 首次 FAIL、重试 SUCCESS
	req := &institutionbiz.TransferRequest{
		WxTransferNo: "WX-ONCE-1", OpenID: "fail_once_openid_123", PayeeName: "李四", Amount: 1000,
	}
	first, err := adapter.Transfer(ctx, req)
	if err != nil || first.State != institutionbiz.TransferStateFailed || strings.TrimSpace(first.FailReason) == "" {
		t.Fatalf("fail_once 首次应失败: res=%+v err=%v", first, err)
	}
	second, err := adapter.Transfer(ctx, req)
	if err != nil || second.State != institutionbiz.TransferStateSuccess || second.TransferID != wechatpay.MockTransferBillNo("WX-ONCE-1") {
		t.Fatalf("fail_once 重试应成功: res=%+v err=%v", second, err)
	}
	if q, err := adapter.QueryTransfer(ctx, "WX-ONCE-1"); err != nil || q.State != institutionbiz.TransferStateSuccess {
		t.Fatalf("重试成功后查询应为 SUCCESS: res=%+v err=%v", q, err)
	}

	// fail_ 前缀始终失败
	always := &institutionbiz.TransferRequest{
		WxTransferNo: "WX-FAIL-1", OpenID: "openid-2", PayeeName: "fail_always_王五", Amount: 1000,
	}
	for i := 0; i < 2; i++ {
		got, err := adapter.Transfer(ctx, always)
		if err != nil || got.State != institutionbiz.TransferStateFailed {
			t.Fatalf("fail_ 前缀第 %d 次应失败: res=%+v err=%v", i+1, got, err)
		}
	}

	// 参数校验与底层业务错误透传
	if _, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{WxTransferNo: "", OpenID: "o", Amount: 1}); err == nil {
		t.Fatal("空 wx_transfer_no 应返回错误")
	}
	if _, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{WxTransferNo: "WX-BAD", OpenID: "", Amount: 1}); err == nil {
		t.Fatal("空 openid 应返回错误")
	}
	// 0.3 元以下不允许携带收款人姓名，仍应正常转账
	if res, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{
		WxTransferNo: "WX-TINY-1", OpenID: "openid-tiny", PayeeName: "张三", Amount: 29,
	}); err != nil || res == nil || res.State != institutionbiz.TransferStateSuccess {
		t.Fatalf("0.3 元以下转账应忽略收款人姓名并成功: res=%+v err=%v", res, err)
	}
	// 满 2000 元必须提供真实姓名
	if _, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{
		WxTransferNo: "WX-BIG-NONAME", OpenID: "openid-big", Amount: 200000,
	}); err == nil {
		t.Fatal("满 2000 元缺少收款人姓名应报错")
	}
	if _, err := adapter.Transfer(ctx, &institutionbiz.TransferRequest{WxTransferNo: "fail_WX", OpenID: "o", Amount: 1}); !wechatpay.IsAPIErrorCode(err, wechatpay.APIErrorCodeMockFailure) {
		t.Fatalf("fail_ 单号应透传 APIError MOCK_FAILURE，实际=%v", err)
	}
	if _, err := adapter.QueryTransfer(ctx, "  "); err == nil {
		t.Fatal("空单号查询应返回错误")
	}
	if _, err := adapter.QueryTransfer(ctx, "WX-UNKNOWN"); !wechatpay.IsAPIErrorCode(err, wechatpay.APIErrorCodeResourceMissing) {
		t.Fatalf("未知转账单应透传 RESOURCE_NOT_EXISTS，实际=%v", err)
	}

	// nil 网关与 nil 请求
	var nilAdapter *wechatTransferGateway
	if _, err := nilAdapter.Transfer(ctx, &institutionbiz.TransferRequest{WxTransferNo: "x", OpenID: "o", Amount: 1}); err == nil {
		t.Fatal("nil 网关应返回错误")
	}
	if _, err := adapter.Transfer(ctx, nil); err == nil {
		t.Fatal("nil 请求应返回错误")
	}
	if _, err := NewTransferGateway(nil).Transfer(ctx, &institutionbiz.TransferRequest{WxTransferNo: "x", OpenID: "o", Amount: 1}); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("nil 底层网关应提示未配置，实际=%v", err)
	}
}
