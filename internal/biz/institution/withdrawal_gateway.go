package institution

import (
	"context"

	"github.com/google/uuid"
)

// 转账通道返回状态枚举（与微信商家转账状态语义对齐）。
const (
	TransferStateSuccess    = "SUCCESS"
	TransferStateFailed     = "FAIL"
	TransferStateProcessing = "PROCESSING"
)

// TransferRequest 是机构提现打款到转账网关的入参。
type TransferRequest struct {
	WithdrawalID uuid.UUID
	// WxTransferNo 是商户转账单号（对微信幂等键；失败重试必须复用同一单号）
	WxTransferNo string
	Channel      string
	WxAppID      string
	OpenID       string
	PayeeName    string
	// Amount 实际转账金额（分），即 actual_amount = amount - fee
	Amount  int64
	Remark  string
	Attempt int
}

// TransferResult 是转账网关返回结果。
type TransferResult struct {
	TransferID string
	State      string
	FailReason string
}

// TransferGateway 是机构提现转账网关接口。
// T10 使用 mock 实现，T16 再接入真实微信商家转账（gopay）适配器。
type TransferGateway interface {
	Transfer(ctx context.Context, req *TransferRequest) (*TransferResult, error)
	QueryTransfer(ctx context.Context, wxTransferNo string) (*TransferResult, error)
}
