package wechatpay

import (
	"context"
	"errors"
	"testing"
)

func TestNewProfitSharingGateway_DisabledByDefault(t *testing.T) {
	gw := NewMockGateway(nil)
	guarded := NewProfitSharingGateway(gw, false)
	ctx := context.Background()

	if _, err := guarded.AddReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"}); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("禁用时 AddReceiver 应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
	if err := guarded.DeleteReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"}); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("禁用时 DeleteReceiver 应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
	if _, err := guarded.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX-1", OutOrderNo: "PS-1",
		Receivers: []ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 100}},
	}); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("禁用时 RequestProfitSharing 应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
	if _, err := guarded.QueryProfitSharing(ctx, "PS-1", "TX-1"); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("禁用时 QueryProfitSharing 应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
	if _, err := guarded.FinishProfitSharing(ctx, &FinishProfitSharingRequest{TransactionID: "TX-1", OutOrderNo: "PS-1"}); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("禁用时 FinishProfitSharing 应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
	// nil 网关即使显式 enabled 也返回禁用实现，避免空指针。
	if _, err := NewProfitSharingGateway(nil, true).QueryProfitSharing(ctx, "PS-1", "TX-1"); !errors.Is(err, ErrProfitSharingDisabled) {
		t.Fatalf("nil 网关应返回 ErrProfitSharingDisabled，实际=%v", err)
	}
}

func TestNewProfitSharingGateway_EnabledDelegates(t *testing.T) {
	gw := NewMockGateway(nil)
	guarded := NewProfitSharingGateway(gw, true)
	ctx := context.Background()
	if _, err := guarded.AddReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"}); err != nil {
		t.Fatalf("启用时 AddReceiver 应透传成功: %v", err)
	}
	res, err := guarded.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX-2", OutOrderNo: "PS-2",
		Receivers: []ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 100}},
	})
	if err != nil || res == nil || res.State != ProfitSharingStateFinished {
		t.Fatalf("启用时 RequestProfitSharing 应成功: res=%+v err=%v", res, err)
	}
}
