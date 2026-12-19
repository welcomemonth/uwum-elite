package wechatpay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mock 约定常量：测试与联调可依赖这些确定性规则。
const (
	// MockFailPrefix 前缀触发失败：out_trade_no / description / out_refund_no / out_bill_no / out_order_no 等以该前缀开头时返回失败。
	MockFailPrefix = "fail_"
	// MockFailAmount 特约金额（分）：金额等于 422 时触发 PARAM_ERROR 金额校验失败。
	MockFailAmount int64 = 422
	// MockSignType mock 调起支付参数签名类型。
	MockSignType = "RSA"
	// MockPaySign mock 调起支付参数 PaySign 固定值。
	MockPaySign = "MOCK-SIGN"
	// MockDefaultAppID mock 默认小程序 appid。
	MockDefaultAppID = "mock-miniapp-appid"
	// MockDefaultMchID mock 默认商户号。
	MockDefaultMchID = "mock-mch-id"
	// MockDefaultAPIv3Key mock 默认 APIv3 密钥（恰好 32 字节，仅用于本地 mock）。
	MockDefaultAPIv3Key = "mock-api-v3-key-0123456789012345"
	// MockNotifySerial mock 签名回调使用的证书序列号。
	MockNotifySerial = "MOCK-SERIAL-0001"
	// MockQueryFailPrefix 退款原因以该前缀开头时，QueryRefund 返回 SYSTEM_ERROR（看门狗查询失败场景）。
	MockQueryFailPrefix = "mock_query_fail_"
	// MockQuerySuccessPrefix 退款原因以该前缀开头时，QueryRefund 对 PROCESSING 退款返回 SUCCESS（看门狗补结账场景）。
	MockQuerySuccessPrefix = "mock_query_success_"
	// MockQueryClosedPrefix 退款原因以该前缀开头时，QueryRefund 返回 CLOSED（看门狗失败回退场景）。
	MockQueryClosedPrefix = "mock_query_closed_"
	// MockQueryAbnormalPrefix 退款原因以该前缀开头时，QueryRefund 返回 ABNORMAL。
	MockQueryAbnormalPrefix = "mock_query_abnormal_"
)

// MockPrepayID 按 out_trade_no 生成稳定的 mock prepay_id。
func MockPrepayID(outTradeNo string) string {
	return "mock-prepay-" + mockHash("prepay", outTradeNo)
}

// MockTransactionID 按 out_trade_no 生成稳定的 mock 微信支付订单号。
func MockTransactionID(outTradeNo string) string {
	return "mock-tx-" + mockHash("tx", outTradeNo)
}

// MockRefundID 按 out_refund_no 生成稳定的 mock 微信退款单号。
func MockRefundID(outRefundNo string) string {
	return "mock-refund-" + mockHash("refund", outRefundNo)
}

// MockTransferBillNo 按 out_bill_no 生成稳定的 mock 微信转账单号。
func MockTransferBillNo(outBillNo string) string {
	return "mock-transfer-" + mockHash("transfer", outBillNo)
}

// MockProfitOrderID 按 out_order_no 生成稳定的 mock 微信分账单号。
func MockProfitOrderID(outOrderNo string) string {
	return "mock-profit-" + mockHash("profit", outOrderNo)
}

func mockHash(prefix, value string) string {
	sum := sha256.Sum256([]byte(prefix + ":" + value))
	return hex.EncodeToString(sum[:])[:24]
}

type mockOrder struct {
	OutTradeNo    string
	PrepayID      string
	Description   string
	Amount        int64
	OpenID        string
	TimeExpire    time.Time
	State         string
	TransactionID string
	CreatedAt     time.Time
}

type mockRefund struct {
	result RefundResult
	reason string
}

type mockTransfer struct {
	result TransferResult
}

// MockGateway 是确定性、并发安全的本地 mock 网关。
//
// 行为约定：
//   - prepay_id / transaction_id / refund_id / transfer_bill_no / order_id 按单号哈希稳定生成；
//   - 单号或描述以 fail_ 开头、或金额为 422 分时触发 APIError；
//   - QueryOrder 未设置状态时恒返回 NOTPAY（与系统 API 文档 mock 口径一致）；
//   - Refund 默认返回 PROCESSING，Transfer 默认返回 SUCCESS，分账默认 FINISHED；
//   - Transfer 收款人 openid/user_name 以 fail_once 开头：同一 out_bill_no 首次 FAIL、重试 SUCCESS；
//     以其他 fail_ 开头始终 FAIL；
//   - VerifyAndDecryptNotify 同时支持：
//     1) 明文回调（直接 resource JSON 或 {"resource": {...}} 明文信封，无需验签，供本地/脚本联调）；
//     2) BuildPayNotify / BuildRefundNotify 生成的合法签名加密回调（完整执行时间戳/序列号/验签/AES-GCM）。
type MockGateway struct {
	cfg       Config
	now       func() time.Time
	tolerance time.Duration

	signOnce sync.Once
	privKey  *rsa.PrivateKey
	signErr  error

	mu            sync.RWMutex
	orders        map[string]*mockOrder
	refunds       map[string]*mockRefund
	transfers     map[string]*mockTransfer
	transferCalls map[string]int
	receivers     map[string]*ProfitReceiverResult
	profits       map[string]*ProfitSharingResult
}

var _ Gateway = (*MockGateway)(nil)

// NewMockGateway 创建 mock 网关；空配置会填充 mock 默认值。
func NewMockGateway(cfg *Config) *MockGateway {
	if cfg == nil {
		cfg = &Config{}
	}
	c := *cfg
	if strings.TrimSpace(c.MchID) == "" {
		c.MchID = MockDefaultMchID
	}
	if strings.TrimSpace(c.AppID) == "" {
		c.AppID = MockDefaultAppID
	}
	if strings.TrimSpace(c.APIv3Key) == "" {
		c.APIv3Key = MockDefaultAPIv3Key
	}
	nowFn := c.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &MockGateway{
		cfg:           c,
		now:           nowFn,
		tolerance:     c.notifyTolerance(),
		orders:        make(map[string]*mockOrder),
		refunds:       make(map[string]*mockRefund),
		transfers:     make(map[string]*mockTransfer),
		transferCalls: make(map[string]int),
		receivers:     make(map[string]*ProfitReceiverResult),
		profits:       make(map[string]*ProfitSharingResult),
	}
}

// Config 返回 mock 网关生效的配置副本。
func (m *MockGateway) Config() Config {
	return m.cfg
}

// Reset 清空 mock 状态（并发安全），便于测试间隔离。
func (m *MockGateway) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orders = make(map[string]*mockOrder)
	m.refunds = make(map[string]*mockRefund)
	m.transfers = make(map[string]*mockTransfer)
	m.transferCalls = make(map[string]int)
	m.receivers = make(map[string]*ProfitReceiverResult)
	m.profits = make(map[string]*ProfitSharingResult)
}

// mockTriggerFailure 检查约定的失败触发条件。
func mockTriggerFailure(primary, secondary string, amounts ...int64) error {
	if strings.HasPrefix(primary, MockFailPrefix) || (secondary != "" && strings.HasPrefix(secondary, MockFailPrefix)) {
		return &APIError{
			Code:       APIErrorCodeMockFailure,
			Message:    "mock: 单号或描述以 fail_ 前缀触发失败",
			HTTPStatus: 400,
		}
	}
	for _, amount := range amounts {
		if amount == MockFailAmount {
			return &APIError{
				Code:       APIErrorCodeParamError,
				Message:    "mock: 金额 422 触发校验失败",
				HTTPStatus: 400,
			}
		}
	}
	return nil
}

// Prepay 返回稳定 prepay_id 与 mock 调起支付参数。
func (m *MockGateway) Prepay(ctx context.Context, req *PrepayRequest) (*PrepayResponse, error) {
	if err := validatePrepayRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.OutTradeNo, req.Description, req.Amount); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	order, ok := m.orders[req.OutTradeNo]
	if !ok {
		order = &mockOrder{
			OutTradeNo:  req.OutTradeNo,
			PrepayID:    MockPrepayID(req.OutTradeNo),
			Description: req.Description,
			Amount:      req.Amount,
			OpenID:      req.OpenID,
			TimeExpire:  req.TimeExpire,
			State:       TradeStateNotPay,
			CreatedAt:   m.now(),
		}
		m.orders[req.OutTradeNo] = order
	} else if order.Amount != req.Amount || order.OpenID != req.OpenID {
		m.mu.Unlock()
		return nil, &APIError{
			Code:       "INVALID_REQUEST",
			Message:    "mock: 同一商户订单号的金额或 openid 不一致",
			HTTPStatus: 400,
		}
	}
	prepayID := order.PrepayID
	m.mu.Unlock()
	params, err := m.PayParams(ctx, prepayID)
	if err != nil {
		return nil, err
	}
	return &PrepayResponse{PrepayID: prepayID, PayParams: params}, nil
}

// PayParams 按 prepay_id 生成 mock 调起支付参数（paySign 固定 MOCK-SIGN）。
func (m *MockGateway) PayParams(_ context.Context, prepayID string) (*PayParams, error) {
	prepayID = strings.TrimSpace(prepayID)
	if prepayID == "" {
		return nil, fmt.Errorf("%w: prepay_id 不能为空", ErrInvalidParam)
	}
	return &PayParams{
		AppID:     m.cfg.AppID,
		TimeStamp: strconv.FormatInt(m.now().Unix(), 10),
		NonceStr:  "mock-nonce-" + mockHash("nonce", prepayID),
		Package:   "prepay_id=" + prepayID,
		SignType:  MockSignType,
		PaySign:   MockPaySign,
	}, nil
}

// QueryOrder 查询 mock 订单；默认/未知订单返回 NOTPAY。
func (m *MockGateway) QueryOrder(_ context.Context, outTradeNo string) (*OrderQueryResult, error) {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	order, ok := m.orders[outTradeNo]
	if !ok || order.State == "" || order.State == TradeStateNotPay {
		return &OrderQueryResult{OutTradeNo: outTradeNo, TradeState: TradeStateNotPay}, nil
	}
	txID := order.TransactionID
	if order.State == TradeStateSuccess && txID == "" {
		txID = MockTransactionID(outTradeNo)
	}
	return &OrderQueryResult{
		OutTradeNo:     outTradeNo,
		TransactionID:  txID,
		TradeState:     order.State,
		TradeStateDesc: tradeStateDesc(order.State),
		TradeType:      "JSAPI",
		AmountTotal:    order.Amount,
		PayerOpenID:    order.OpenID,
	}, nil
}

// CloseOrder 关闭订单；已支付订单返回 ORDERPAID。
func (m *MockGateway) CloseOrder(ctx context.Context, outTradeNo string) error {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	order, ok := m.orders[outTradeNo]
	if ok && order.State == TradeStateSuccess {
		return &APIError{Code: APIErrorCodeOrderPaid, Message: "订单已支付，不能关闭", HTTPStatus: 400}
	}
	if !ok {
		order = &mockOrder{
			OutTradeNo: outTradeNo,
			PrepayID:   MockPrepayID(outTradeNo),
			State:      TradeStateClosed,
			CreatedAt:  m.now(),
		}
		m.orders[outTradeNo] = order
		return nil
	}
	order.State = TradeStateClosed
	order.TransactionID = ""
	return nil
}

// MarkOrderPaid 将已预下单订单置为 SUCCESS，并返回可直接构造回调的支付数据。
func (m *MockGateway) MarkOrderPaid(outTradeNo string) (*PayNotifyData, error) {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	order, ok := m.orders[outTradeNo]
	if !ok {
		return nil, &APIError{Code: APIErrorCodeOrderNotFound, Message: "订单不存在", HTTPStatus: 404}
	}
	if order.State == TradeStateClosed {
		return nil, &APIError{Code: "ORDER_CLOSED", Message: "订单已关闭", HTTPStatus: 400}
	}
	order.State = TradeStateSuccess
	order.TransactionID = MockTransactionID(outTradeNo)
	successTime := m.now().UTC().Format(time.RFC3339)
	return &PayNotifyData{
		AppID:          m.cfg.AppID,
		MchID:          m.cfg.MchID,
		OutTradeNo:     outTradeNo,
		TransactionID:  order.TransactionID,
		TradeType:      "JSAPI",
		TradeState:     TradeStateSuccess,
		TradeStateDesc: "支付成功",
		SuccessTime:    successTime,
		Payer:          &NotifyPayer{OpenID: order.OpenID},
		Amount: &NotifyAmount{
			Total:      order.Amount,
			PayerTotal: order.Amount,
			Currency:   "CNY",
		},
	}, nil
}

// SetOrderState 直接设置订单交易状态（测试用）；订单不存在时自动创建记录。
func (m *MockGateway) SetOrderState(outTradeNo, state string) error {
	outTradeNo = strings.TrimSpace(outTradeNo)
	state = strings.TrimSpace(state)
	if outTradeNo == "" || state == "" {
		return fmt.Errorf("%w: out_trade_no/state 不能为空", ErrInvalidParam)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	order, ok := m.orders[outTradeNo]
	if !ok {
		order = &mockOrder{
			OutTradeNo: outTradeNo,
			PrepayID:   MockPrepayID(outTradeNo),
			CreatedAt:  m.now(),
		}
		m.orders[outTradeNo] = order
	}
	order.State = state
	if state == TradeStateSuccess {
		order.TransactionID = MockTransactionID(outTradeNo)
	} else {
		order.TransactionID = ""
	}
	return nil
}

// Refund 受理 mock 退款；默认 PROCESSING，同一 out_refund_no 幂等。
func (m *MockGateway) Refund(ctx context.Context, req *RefundRequest) (*RefundResult, error) {
	if err := validateRefundRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.OutTradeNo, req.OutRefundNo, req.Amount, req.Refund); err != nil {
		return nil, err
	}
	if req.Reason != "" {
		if err := mockTriggerFailure("", req.Reason); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.refunds[req.OutRefundNo]; ok {
		result := existing.result
		return &result, nil
	}
	result := RefundResult{
		RefundID:      MockRefundID(req.OutRefundNo),
		OutRefundNo:   req.OutRefundNo,
		OutTradeNo:    req.OutTradeNo,
		TransactionID: MockTransactionID(req.OutTradeNo),
		Status:        RefundStatusProcessing,
		AmountTotal:   req.Amount,
		AmountRefund:  req.Refund,
		CreateTime:    m.now().UTC().Format(time.RFC3339),
	}
	m.refunds[req.OutRefundNo] = &mockRefund{result: result, reason: req.Reason}
	out := result
	return &out, nil
}

// QueryRefund 按商户退款单号查询 mock 退款。
func (m *MockGateway) QueryRefund(_ context.Context, outRefundNo string) (*RefundResult, error) {
	outRefundNo = strings.TrimSpace(outRefundNo)
	if outRefundNo == "" {
		return nil, fmt.Errorf("%w: out_refund_no 不能为空", ErrInvalidParam)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	refund, ok := m.refunds[outRefundNo]
	if !ok {
		return nil, &APIError{Code: APIErrorCodeResourceMissing, Message: "退款单不存在", HTTPStatus: 404}
	}
	reason := refund.reason
	if strings.HasPrefix(reason, MockQueryFailPrefix) {
		return nil, &APIError{Code: "SYSTEM_ERROR", Message: "mock: 查询退款失败", HTTPStatus: 500}
	}
	result := refund.result
	if result.Status == RefundStatusProcessing {
		switch {
		case strings.HasPrefix(reason, MockQuerySuccessPrefix):
			result.Status = RefundStatusSuccess
			result.SuccessTime = m.now().UTC().Format(time.RFC3339)
		case strings.HasPrefix(reason, MockQueryClosedPrefix):
			result.Status = RefundStatusClosed
		case strings.HasPrefix(reason, MockQueryAbnormalPrefix):
			result.Status = RefundStatusAbnormal
		}
	}
	return &result, nil
}

// MarkRefundSuccess 将退款置为 SUCCESS 并返回退款回调数据。
func (m *MockGateway) MarkRefundSuccess(outRefundNo string) (*RefundNotifyData, error) {
	outRefundNo = strings.TrimSpace(outRefundNo)
	if outRefundNo == "" {
		return nil, fmt.Errorf("%w: out_refund_no 不能为空", ErrInvalidParam)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	refund, ok := m.refunds[outRefundNo]
	if !ok {
		return nil, &APIError{Code: APIErrorCodeResourceMissing, Message: "退款单不存在", HTTPStatus: 404}
	}
	refund.result.Status = RefundStatusSuccess
	refund.result.SuccessTime = m.now().UTC().Format(time.RFC3339)
	result := refund.result
	return &RefundNotifyData{
		MchID:         m.cfg.MchID,
		OutTradeNo:    result.OutTradeNo,
		TransactionID: result.TransactionID,
		OutRefundNo:   result.OutRefundNo,
		RefundID:      result.RefundID,
		RefundStatus:  RefundStatusSuccess,
		SuccessTime:   result.SuccessTime,
		Amount: &RefundNotifyAmount{
			Total:       result.AmountTotal,
			Refund:      result.AmountRefund,
			PayerTotal:  result.AmountTotal,
			PayerRefund: result.AmountRefund,
		},
	}, nil
}

// SetRefundStatus 直接设置退款状态（测试用）；退款单不存在时自动创建记录。
func (m *MockGateway) SetRefundStatus(outRefundNo, status string) error {
	outRefundNo = strings.TrimSpace(outRefundNo)
	status = strings.TrimSpace(status)
	if outRefundNo == "" || status == "" {
		return fmt.Errorf("%w: out_refund_no/status 不能为空", ErrInvalidParam)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	refund, ok := m.refunds[outRefundNo]
	if !ok {
		refund = &mockRefund{result: RefundResult{
			RefundID:    MockRefundID(outRefundNo),
			OutRefundNo: outRefundNo,
			CreateTime:  m.now().UTC().Format(time.RFC3339),
		}}
		m.refunds[outRefundNo] = refund
	}
	refund.result.Status = status
	return nil
}

// Transfer 发起 mock 商家转账；默认 SUCCESS，同一 out_bill_no 幂等。
// 收款人 openid/user_name 以 fail_once 开头时同一单号首次 FAIL、重试 SUCCESS；
// 以其他 fail_ 开头始终 FAIL（用于验证提现失败重试必须复用同一 out_bill_no）。
func (m *MockGateway) Transfer(ctx context.Context, req *TransferRequest) (*TransferResult, error) {
	if err := validateTransferRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.OutBillNo, req.Remark, req.Amount); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.transferCalls[req.OutBillNo]++
	callNo := m.transferCalls[req.OutBillNo]
	openID := strings.ToLower(strings.TrimSpace(req.OpenID))
	userName := strings.ToLower(strings.TrimSpace(req.UserName))
	failOnce := strings.HasPrefix(openID, "fail_once") || strings.HasPrefix(userName, "fail_once")
	failAlways := !failOnce && (strings.HasPrefix(openID, "fail_") || strings.HasPrefix(userName, "fail_"))
	if existing, ok := m.transfers[req.OutBillNo]; ok {
		// fail_once 首次失败结果允许重试覆盖；其他情况保持幂等返回已有结果
		if !(failOnce && existing.result.State == TransferStateFailed) {
			result := existing.result
			return &result, nil
		}
	}
	result := TransferResult{
		OutBillNo:      req.OutBillNo,
		TransferBillNo: MockTransferBillNo(req.OutBillNo),
		State:          TransferStateSuccess,
		CreateTime:     m.now().UTC().Format(time.RFC3339),
		Amount:         req.Amount,
	}
	switch {
	case failOnce && callNo == 1:
		result.State = TransferStateFailed
		result.FailReason = "mock: 收款账户首次转账失败"
	case failAlways:
		result.State = TransferStateFailed
		result.FailReason = "mock: 收款账户触发转账失败"
	}
	stored := &mockTransfer{result: result}
	m.transfers[req.OutBillNo] = stored
	out := result
	return &out, nil
}

// QueryTransfer 按商户转账单号查询 mock 转账单。
func (m *MockGateway) QueryTransfer(_ context.Context, outBillNo string) (*TransferResult, error) {
	outBillNo = strings.TrimSpace(outBillNo)
	if outBillNo == "" {
		return nil, fmt.Errorf("%w: out_bill_no 不能为空", ErrInvalidParam)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	transfer, ok := m.transfers[outBillNo]
	if !ok {
		return nil, &APIError{Code: APIErrorCodeResourceMissing, Message: "转账单不存在", HTTPStatus: 404}
	}
	result := transfer.result
	return &result, nil
}

// SetTransferState 直接设置转账状态/失败原因（测试用）；转账单不存在时自动创建记录。
func (m *MockGateway) SetTransferState(outBillNo, state, failReason string) error {
	outBillNo = strings.TrimSpace(outBillNo)
	state = strings.TrimSpace(state)
	if outBillNo == "" || state == "" {
		return fmt.Errorf("%w: out_bill_no/state 不能为空", ErrInvalidParam)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	transfer, ok := m.transfers[outBillNo]
	if !ok {
		transfer = &mockTransfer{result: TransferResult{
			OutBillNo:      outBillNo,
			TransferBillNo: MockTransferBillNo(outBillNo),
			CreateTime:     m.now().UTC().Format(time.RFC3339),
		}}
		m.transfers[outBillNo] = transfer
	}
	transfer.result.State = state
	transfer.result.FailReason = failReason
	return nil
}

// AddReceiver 添加 mock 分账接收方。
func (m *MockGateway) AddReceiver(_ context.Context, req *ProfitReceiverRequest) (*ProfitReceiverResult, error) {
	if err := validateReceiverRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.Account, req.Name); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	result := &ProfitReceiverResult{Type: req.Type, Account: req.Account, Result: "SUCCESS"}
	m.receivers[receiverKey(req.Type, req.Account)] = result
	out := *result
	return &out, nil
}

// DeleteReceiver 删除 mock 分账接收方（幂等）。
func (m *MockGateway) DeleteReceiver(_ context.Context, req *ProfitReceiverRequest) error {
	if err := validateReceiverRequest(req); err != nil {
		return err
	}
	if err := mockTriggerFailure(req.Account, req.Name); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.receivers, receiverKey(req.Type, req.Account))
	return nil
}

// RequestProfitSharing 请求 mock 分账；默认直接 FINISHED，同一 out_order_no 幂等。
func (m *MockGateway) RequestProfitSharing(ctx context.Context, req *ProfitSharingRequest) (*ProfitSharingResult, error) {
	if err := validateProfitSharingRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.OutOrderNo, req.Description); err != nil {
		return nil, err
	}
	amounts := make([]int64, 0, len(req.Receivers))
	for _, r := range req.Receivers {
		if strings.HasPrefix(r.Description, MockFailPrefix) {
			return nil, &APIError{Code: APIErrorCodeMockFailure, Message: "mock: 分账接收方描述以 fail_ 前缀触发失败", HTTPStatus: 400}
		}
		amounts = append(amounts, r.Amount)
	}
	if err := mockTriggerFailure("", "", amounts...); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.profits[req.OutOrderNo]; ok {
		return copyProfitSharingResult(existing), nil
	}
	receivers := make([]ProfitReceiverResult, 0, len(req.Receivers))
	for _, r := range req.Receivers {
		receivers = append(receivers, ProfitReceiverResult{
			Type:        r.Type,
			Account:     r.Account,
			Amount:      r.Amount,
			Description: r.Description,
			Result:      "SUCCESS",
		})
	}
	result := &ProfitSharingResult{
		TransactionID: req.TransactionID,
		OutOrderNo:    req.OutOrderNo,
		OrderID:       MockProfitOrderID(req.OutOrderNo),
		State:         ProfitSharingStateFinished,
		Receivers:     receivers,
	}
	m.profits[req.OutOrderNo] = result
	return copyProfitSharingResult(result), nil
}

// QueryProfitSharing 查询 mock 分账结果（需同时匹配 out_order_no 与 transaction_id）。
func (m *MockGateway) QueryProfitSharing(_ context.Context, outOrderNo, transactionID string) (*ProfitSharingResult, error) {
	outOrderNo = strings.TrimSpace(outOrderNo)
	transactionID = strings.TrimSpace(transactionID)
	if outOrderNo == "" || transactionID == "" {
		return nil, fmt.Errorf("%w: out_order_no/transaction_id 不能为空", ErrInvalidParam)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result, ok := m.profits[outOrderNo]
	if !ok || (result.TransactionID != "" && result.TransactionID != transactionID) {
		return nil, &APIError{Code: APIErrorCodeResourceMissing, Message: "分账单不存在", HTTPStatus: 404}
	}
	return copyProfitSharingResult(result), nil
}

// FinishProfitSharing 完结 mock 分账（解冻剩余资金）。
func (m *MockGateway) FinishProfitSharing(ctx context.Context, req *FinishProfitSharingRequest) (*ProfitSharingResult, error) {
	if err := validateFinishProfitSharingRequest(req); err != nil {
		return nil, err
	}
	if err := mockTriggerFailure(req.OutOrderNo, req.Description); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.profits[req.OutOrderNo]; ok {
		existing.TransactionID = req.TransactionID
		existing.State = ProfitSharingStateFinished
		return copyProfitSharingResult(existing), nil
	}
	result := &ProfitSharingResult{
		TransactionID: req.TransactionID,
		OutOrderNo:    req.OutOrderNo,
		OrderID:       MockProfitOrderID(req.OutOrderNo),
		State:         ProfitSharingStateFinished,
	}
	m.profits[req.OutOrderNo] = result
	return copyProfitSharingResult(result), nil
}

// BuildPayNotify 使用 mock 内置临时 RSA 密钥构造一份合法签名加密的支付回调。
// 密钥在进程内懒生成，不落盘、不提交仓库。
func (m *MockGateway) BuildPayNotify(data *PayNotifyData, opts ...NotifyBuildOption) (*SignedNotify, error) {
	if data == nil {
		return nil, fmt.Errorf("%w: 支付回调数据不能为空", ErrInvalidParam)
	}
	priv, err := m.signingKey()
	if err != nil {
		return nil, err
	}
	payload := *data
	if payload.AppID == "" {
		payload.AppID = m.cfg.AppID
	}
	if payload.MchID == "" {
		payload.MchID = m.cfg.MchID
	}
	if payload.Payer == nil {
		payload.Payer = &NotifyPayer{}
	}
	eventType := "TRANSACTION.SUCCESS"
	if payload.TradeState != "" && payload.TradeState != TradeStateSuccess {
		eventType = "TRANSACTION." + payload.TradeState
	}
	opts = withDefaultNotifyTimestamp(m.now(), opts)
	return BuildSignedNotify(m.cfg.APIv3Key, priv, MockNotifySerial, eventType, "encrypt-resource", "transaction", &payload, opts...)
}

// BuildRefundNotify 使用 mock 内置临时 RSA 密钥构造一份合法签名加密的退款回调。
func (m *MockGateway) BuildRefundNotify(data *RefundNotifyData, opts ...NotifyBuildOption) (*SignedNotify, error) {
	if data == nil {
		return nil, fmt.Errorf("%w: 退款回调数据不能为空", ErrInvalidParam)
	}
	priv, err := m.signingKey()
	if err != nil {
		return nil, err
	}
	payload := *data
	if payload.MchID == "" {
		payload.MchID = m.cfg.MchID
	}
	eventType := "REFUND.SUCCESS"
	if payload.RefundStatus != "" && payload.RefundStatus != RefundStatusSuccess {
		eventType = "REFUND." + payload.RefundStatus
	}
	opts = withDefaultNotifyTimestamp(m.now(), opts)
	return BuildSignedNotify(m.cfg.APIv3Key, priv, MockNotifySerial, eventType, "encrypt-resource", "refund", &payload, opts...)
}

// withDefaultNotifyTimestamp 将 mock 时钟作为默认时间戳，调用方传入的 WithNotifyTimestamp 可覆盖。
func withDefaultNotifyTimestamp(now time.Time, opts []NotifyBuildOption) []NotifyBuildOption {
	out := make([]NotifyBuildOption, 0, len(opts)+1)
	out = append(out, WithNotifyTimestamp(now))
	out = append(out, opts...)
	return out
}

func (m *MockGateway) signingKey() (*rsa.PrivateKey, error) {
	m.signOnce.Do(func() {
		m.privKey, m.signErr = rsa.GenerateKey(rand.Reader, 2048)
	})
	if m.signErr != nil {
		return nil, fmt.Errorf("wechatpay: 生成 mock 签名密钥失败: %w", m.signErr)
	}
	return m.privKey, nil
}

// VerifyAndDecryptNotify 支持 mock 明文回调与 mock 签名加密回调两种形态。
func (m *MockGateway) VerifyAndDecryptNotify(headers http.Header, rawBody []byte) (*NotifyEnvelope, error) {
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return nil, fmt.Errorf("%w: 回调报文为空", ErrInvalidNotifyPayload)
	}
	env, enc, err := parseMockEnvelope(rawBody)
	if err != nil {
		return nil, err
	}
	if enc == nil {
		// 明文模式：直接接受 resource JSON 或 {"resource": {...}} 明文信封。
		env.RawBody = append([]byte(nil), rawBody...)
		return env, nil
	}
	// 签名加密模式：完整执行时间戳/序列号/验签/AES-GCM 校验。
	priv, err := m.signingKey()
	if err != nil {
		return nil, err
	}
	timestamp, serial, err := extractAndVerifyNotifyHeaders(headers, rawBody, m.now(), m.tolerance, func(serial string) *rsa.PublicKey {
		if serial != MockNotifySerial {
			return nil
		}
		return &priv.PublicKey
	})
	if err != nil {
		return nil, err
	}
	plain, err := DecryptNotifyResource(m.cfg.APIv3Key, enc.Nonce, enc.AssociatedData, enc.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecryptFailed, err)
	}
	if !json.Valid(plain) || len(bytes.TrimSpace(plain)) == 0 {
		return nil, fmt.Errorf("%w: 解密结果不是合法 JSON", ErrInvalidNotifyPayload)
	}
	env.Resource = append(json.RawMessage(nil), plain...)
	env.OriginalType = enc.OriginalType
	env.RawBody = append([]byte(nil), rawBody...)
	env.Serial = serial
	env.Timestamp = timestamp
	return env, nil
}

// parseMockEnvelope 解析 mock 回调：明文 resource / 明文信封 / 加密信封。
func parseMockEnvelope(rawBody []byte) (*NotifyEnvelope, *notifyResource, error) {
	var raw rawNotifyEnvelope
	if err := json.Unmarshal(rawBody, &raw); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidNotifyPayload, err)
	}
	rawResource := bytes.TrimSpace(raw.Resource)
	if len(rawResource) == 0 {
		// 直接是 resource JSON 对象。
		if !isJSONObject(rawBody) {
			return nil, nil, fmt.Errorf("%w: resource 必须是 JSON 对象", ErrInvalidNotifyPayload)
		}
		return &NotifyEnvelope{Resource: append(json.RawMessage(nil), bytes.TrimSpace(rawBody)...)}, nil, nil
	}
	if !isJSONObject(rawResource) {
		return nil, nil, fmt.Errorf("%w: resource 必须是 JSON 对象", ErrInvalidNotifyPayload)
	}
	env := &NotifyEnvelope{
		ID:           raw.ID,
		CreateTime:   raw.CreateTime,
		EventType:    raw.EventType,
		Summary:      raw.Summary,
		ResourceType: raw.ResourceType,
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(rawResource, &probe); err != nil {
		return nil, nil, fmt.Errorf("%w: resource 解析失败: %v", ErrInvalidNotifyPayload, err)
	}
	if _, hasCipher := probe["ciphertext"]; hasCipher {
		var enc notifyResource
		if err := json.Unmarshal(rawResource, &enc); err != nil {
			return nil, nil, fmt.Errorf("%w: resource 加密结构解析失败: %v", ErrInvalidNotifyPayload, err)
		}
		if enc.Ciphertext == "" || enc.Nonce == "" {
			return nil, nil, fmt.Errorf("%w: resource 缺少密文或 nonce", ErrInvalidNotifyPayload)
		}
		if enc.Algorithm != "" && enc.Algorithm != "AEAD_AES_256_GCM" {
			return nil, nil, fmt.Errorf("%w: 不支持的加密算法 %s", ErrInvalidNotifyPayload, enc.Algorithm)
		}
		return env, &enc, nil
	}
	// 明文信封：resource 为明文对象。
	env.Resource = append(json.RawMessage(nil), rawResource...)
	return env, nil, nil
}

func isJSONObject(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return false
	}
	return m != nil
}

func receiverKey(typ, account string) string {
	return typ + ":" + account
}

func copyProfitSharingResult(src *ProfitSharingResult) *ProfitSharingResult {
	if src == nil {
		return nil
	}
	out := *src
	if src.Receivers != nil {
		out.Receivers = append([]ProfitReceiverResult(nil), src.Receivers...)
	}
	return &out
}

func tradeStateDesc(state string) string {
	switch state {
	case TradeStateSuccess:
		return "支付成功"
	case TradeStateClosed:
		return "订单已关闭"
	case TradeStateRefund:
		return "转入退款"
	case TradeStateRevoked:
		return "已撤销"
	case TradeStatePayError:
		return "支付失败"
	case TradeStatePaying:
		return "用户支付中"
	default:
		return "未支付"
	}
}
