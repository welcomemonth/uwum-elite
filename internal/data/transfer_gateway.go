package data

import (
	"context"
	"fmt"
	"strings"
	"sync"

	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
)

// mockTransferGateway 是 T10 的机构提现转账网关内存实现：
//   - 默认返回 SUCCESS，转账单号稳定为 mock-transfer-<wx_transfer_no>；
//   - openid 或收款人姓名以 fail_once 开头：同一 wx_transfer_no 首次 FAIL、重试 SUCCESS
//     （用于验证失败重试必须复用同一商户转账单号）；
//   - openid 或收款人姓名以其他 fail_ 开头，或转账金额等于 422 分：始终 FAIL。
type mockTransferGateway struct {
	mu      sync.Mutex
	results map[string]*institutionbiz.TransferResult
	calls   map[string]int
}

// NewTransferGateway 创建机构提现转账网关（T10 mock；T16 切换为 gopay 真实适配器）。
func NewTransferGateway() institutionbiz.TransferGateway {
	return &mockTransferGateway{
		results: make(map[string]*institutionbiz.TransferResult),
		calls:   make(map[string]int),
	}
}

func cloneTransferResult(r *institutionbiz.TransferResult) *institutionbiz.TransferResult {
	if r == nil {
		return nil
	}
	out := *r
	return &out
}

func (m *mockTransferGateway) Transfer(
	_ context.Context,
	req *institutionbiz.TransferRequest,
) (*institutionbiz.TransferResult, error) {
	if req == nil || strings.TrimSpace(req.WxTransferNo) == "" || req.Amount <= 0 {
		return nil, fmt.Errorf("invalid transfer request")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls[req.WxTransferNo]++
	callNo := m.calls[req.WxTransferNo]

	openID := strings.ToLower(strings.TrimSpace(req.OpenID))
	payee := strings.ToLower(strings.TrimSpace(req.PayeeName))
	failOnce := strings.HasPrefix(openID, "fail_once") || strings.HasPrefix(payee, "fail_once")
	failAlways := !failOnce && (strings.HasPrefix(openID, "fail_") || strings.HasPrefix(payee, "fail_"))

	var result *institutionbiz.TransferResult
	switch {
	case failOnce && callNo == 1:
		result = &institutionbiz.TransferResult{
			State:      institutionbiz.TransferStateFailed,
			FailReason: "mock transfer failed on first attempt",
		}
	case failAlways || req.Amount == 422:
		result = &institutionbiz.TransferResult{
			State:      institutionbiz.TransferStateFailed,
			FailReason: "mock transfer failed",
		}
	default:
		result = &institutionbiz.TransferResult{
			TransferID: "mock-transfer-" + req.WxTransferNo,
			State:      institutionbiz.TransferStateSuccess,
		}
	}
	m.results[req.WxTransferNo] = cloneTransferResult(result)
	return cloneTransferResult(result), nil
}

// QueryTransfer 按商户转账单号查询当前 mock 转账状态。
func (m *mockTransferGateway) QueryTransfer(
	_ context.Context,
	wxTransferNo string,
) (*institutionbiz.TransferResult, error) {
	if strings.TrimSpace(wxTransferNo) == "" {
		return nil, fmt.Errorf("invalid wx_transfer_no")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if res, ok := m.results[wxTransferNo]; ok {
		return cloneTransferResult(res), nil
	}
	return &institutionbiz.TransferResult{
		State:      institutionbiz.TransferStateFailed,
		FailReason: "transfer not found",
	}, nil
}
