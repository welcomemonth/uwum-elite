package wechatpay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// 微信交易状态枚举（与微信支付 V3 保持一致）。
const (
	TradeStateSuccess  = "SUCCESS"
	TradeStateRefund   = "REFUND"
	TradeStateNotPay   = "NOTPAY"
	TradeStateClosed   = "CLOSED"
	TradeStateRevoked  = "REVOKED"
	TradeStatePaying   = "USERPAYING"
	TradeStatePayError = "PAYERROR"
)

// 退款状态枚举。
const (
	RefundStatusSuccess    = "SUCCESS"
	RefundStatusProcessing = "PROCESSING"
	RefundStatusClosed     = "CLOSED"
	RefundStatusAbnormal   = "ABNORMAL"
)

// 商家转账状态枚举。
const (
	TransferStateAccepted       = "ACCEPTED"
	TransferStateProcessing     = "PROCESSING"
	TransferStateWaitingConfirm = "WAIT_USER_CONFIRM"
	TransferStateTransfering    = "TRANSFERING"
	TransferStateSuccess        = "SUCCESS"
	TransferStateFailed         = "FAIL"
	TransferStateCanceling      = "CANCELING"
	TransferStateCancelled      = "CANCELLED"
)

// 分账订单状态枚举。
const (
	ProfitSharingStateProcessing = "PROCESSING"
	ProfitSharingStateFinished   = "FINISHED"
)

// 回调请求头名称。
const (
	HeaderTimestamp = "Wechatpay-Timestamp"
	HeaderNonce     = "Wechatpay-Nonce"
	HeaderSignature = "Wechatpay-Signature"
	HeaderSerial    = "Wechatpay-Serial"
)

// 常用业务错误码。
const (
	APIErrorCodeParamError      = "PARAM_ERROR"
	APIErrorCodeOrderNotFound   = "ORDER_NOT_EXIST"
	APIErrorCodeOrderPaid       = "ORDERPAID"
	APIErrorCodeResourceMissing = "RESOURCE_NOT_EXISTS"
	APIErrorCodeMockFailure     = "MOCK_FAILURE"
)

// PrepayRequest 是 JSAPI/小程序预下单入参。
type PrepayRequest struct {
	OutTradeNo  string    // 商户订单号
	Description string    // 商品描述
	Amount      int64     // 金额（分）
	OpenID      string    // 用户 openid（JSAPI/小程序必填）
	NotifyURL   string    // 支付回调地址；为空时使用配置 WECHAT_PAY_NOTIFY_URL
	TimeExpire  time.Time // 订单失效时间；零值表示不传，格式化为东八区 RFC3339
	Attach      string    // 可选附加数据
	Currency    string    // 可选币种，默认 CNY
}

// PayParams 是小程序/JSAPI 调起微信支付所需参数（字段为微信协议的 camelCase）。
type PayParams struct {
	AppID     string `json:"appId,omitempty"`
	TimeStamp string `json:"timeStamp"`
	NonceStr  string `json:"nonceStr"`
	Package   string `json:"package"`
	SignType  string `json:"signType"`
	PaySign   string `json:"paySign"`
}

// PrepayResponse 是预下单结果：prepay_id 及前端调起支付所需参数。
type PrepayResponse struct {
	PrepayID  string
	PayParams *PayParams
}

// OrderQueryResult 是查单结果。
type OrderQueryResult struct {
	OutTradeNo     string
	TransactionID  string
	TradeState     string
	TradeStateDesc string
	TradeType      string
	AmountTotal    int64
	PayerOpenID    string
	SuccessTime    string
}

// RefundRequest 是申请退款入参。
type RefundRequest struct {
	OutTradeNo  string // 原商户订单号
	OutRefundNo string // 商户退款单号（幂等键）
	Amount      int64  // 原订单总额（分），对应 amount.total
	Refund      int64  // 本次退款金额（分），对应 amount.refund
	Reason      string // 可选退款原因
	NotifyURL   string // 退款回调地址；为空时使用配置 WECHAT_PAY_REFUND_NOTIFY_URL
	Currency    string // 可选币种，默认 CNY
}

// RefundResult 是申请退款/查询退款结果。
type RefundResult struct {
	RefundID            string
	OutRefundNo         string
	OutTradeNo          string
	TransactionID       string
	Status              string
	AmountTotal         int64
	AmountRefund        int64
	CreateTime          string
	SuccessTime         string
	UserReceivedAccount string
}

// PayNotifyData 是支付回调 resource 解密后的业务对象。
type PayNotifyData struct {
	AppID          string        `json:"appid,omitempty"`
	MchID          string        `json:"mchid,omitempty"`
	OutTradeNo     string        `json:"out_trade_no"`
	TransactionID  string        `json:"transaction_id"`
	TradeType      string        `json:"trade_type,omitempty"`
	TradeState     string        `json:"trade_state"`
	TradeStateDesc string        `json:"trade_state_desc,omitempty"`
	BankType       string        `json:"bank_type,omitempty"`
	Attach         string        `json:"attach,omitempty"`
	SuccessTime    string        `json:"success_time,omitempty"`
	Payer          *NotifyPayer  `json:"payer,omitempty"`
	Amount         *NotifyAmount `json:"amount,omitempty"`
}

// NotifyPayer 是回调中的付款人信息。
type NotifyPayer struct {
	OpenID string `json:"openid,omitempty"`
}

// NotifyAmount 是支付回调金额信息。
type NotifyAmount struct {
	Total      int64  `json:"total"`
	PayerTotal int64  `json:"payer_total,omitempty"`
	Currency   string `json:"currency,omitempty"`
}

// RefundNotifyData 是退款回调 resource 解密后的业务对象。
type RefundNotifyData struct {
	MchID               string              `json:"mchid,omitempty"`
	OutTradeNo          string              `json:"out_trade_no"`
	TransactionID       string              `json:"transaction_id,omitempty"`
	OutRefundNo         string              `json:"out_refund_no"`
	RefundID            string              `json:"refund_id"`
	RefundStatus        string              `json:"refund_status"`
	SuccessTime         string              `json:"success_time,omitempty"`
	UserReceivedAccount string              `json:"user_received_account,omitempty"`
	Amount              *RefundNotifyAmount `json:"amount,omitempty"`
}

// RefundNotifyAmount 是退款回调金额信息。
type RefundNotifyAmount struct {
	Total       int64 `json:"total,omitempty"`
	Refund      int64 `json:"refund,omitempty"`
	PayerTotal  int64 `json:"payer_total,omitempty"`
	PayerRefund int64 `json:"payer_refund,omitempty"`
}

// NotifyEnvelope 是回调验签解密后的信封，Resource 为解密后的资源 JSON。
type NotifyEnvelope struct {
	ID           string          // 微信通知 ID
	CreateTime   string          // 通知创建时间
	EventType    string          // 事件类型，如 TRANSACTION.SUCCESS / REFUND.SUCCESS
	Summary      string          // 摘要
	ResourceType string          // 资源类型，如 encrypt-resource
	OriginalType string          // 原始业务类型，如 transaction / refund
	Resource     json.RawMessage // 解密后的资源对象
	RawBody      []byte          // 原始回调报文，便于落库 raw_callback
	Serial       string          // 回调头 Wechatpay-Serial
	Timestamp    string          // 回调头 Wechatpay-Timestamp
}

// Decode 将 Resource 解码到 v。
func (e *NotifyEnvelope) Decode(v any) error {
	if e == nil || len(e.Resource) == 0 {
		return fmt.Errorf("%w: 回调资源为空", ErrInvalidNotifyPayload)
	}
	if err := json.Unmarshal(e.Resource, v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidNotifyPayload, err)
	}
	return nil
}

// PayResource 将 Resource 解码为支付回调对象。
func (e *NotifyEnvelope) PayResource() (*PayNotifyData, error) {
	out := new(PayNotifyData)
	if err := e.Decode(out); err != nil {
		return nil, err
	}
	return out, nil
}

// RefundResource 将 Resource 解码为退款回调对象。
func (e *NotifyEnvelope) RefundResource() (*RefundNotifyData, error) {
	out := new(RefundNotifyData)
	if err := e.Decode(out); err != nil {
		return nil, err
	}
	return out, nil
}

// TransferRequest 是商家转账入参。
// OutBillNo 对应微信字段 out_bill_no，也对应数据库 institution_withdrawals.wx_transfer_no，
// 重试时复用同一单号即天然幂等。
type TransferRequest struct {
	OutBillNo       string
	OpenID          string
	Amount          int64 // 金额（分）
	Remark          string
	TransferSceneID string // 为空时依次取配置 / DefaultTransferSceneID
	// TransferSceneReportInfos 是转账场景报备信息；为空时使用配置中的场景报备信息。
	TransferSceneReportInfos []TransferSceneReportInfo
	UserName                 string // 可选收款用户姓名，真实模式使用平台公钥加密上传
	NotifyURL                string // 可选；为空时使用配置 WECHAT_PAY_TRANSFER_NOTIFY_URL
	AppID                    string // 可选；收款 openid 所属 AppID，为空时使用配置 AppID
}

// TransferSceneReportInfo 是转账场景报备信息项，对应微信 transfer_scene_report_infos。
type TransferSceneReportInfo struct {
	InfoType    string
	InfoContent string
}

// TransferResult 是商家转账/查询结果。
type TransferResult struct {
	OutBillNo      string
	TransferBillNo string // 微信转账单号，对应数据库 wx_transfer_id
	State          string
	FailReason     string
	CreateTime     string
	PackageInfo    string
	Amount         int64
}

// ProfitReceiverRequest 是添加/删除分账接收方入参。
type ProfitReceiverRequest struct {
	Type           string
	Account        string
	Name           string
	RelationType   string
	CustomRelation string
	SubMchID       string
}

// ProfitReceiver 是请求分账时的接收方明细。
type ProfitReceiver struct {
	Type        string
	Account     string
	Amount      int64
	Description string
}

// ProfitReceiverResult 是接收方操作或分账结果。
type ProfitReceiverResult struct {
	Type        string `json:"type"`
	Account     string `json:"account"`
	Amount      int64  `json:"amount,omitempty"`
	Description string `json:"description,omitempty"`
	Result      string `json:"result,omitempty"`
	FailReason  string `json:"fail_reason,omitempty"`
}

// ProfitSharingRequest 是请求分账入参。
type ProfitSharingRequest struct {
	TransactionID   string
	OutOrderNo      string
	Description     string
	Receivers       []ProfitReceiver
	UnfreezeUnsplit bool
	SubMchID        string
}

// FinishProfitSharingRequest 是完结分账（解冻剩余资金）入参。
type FinishProfitSharingRequest struct {
	TransactionID string
	OutOrderNo    string
	Description   string
	SubMchID      string
}

// ProfitSharingResult 是分账请求/查询/完结结果。
type ProfitSharingResult struct {
	TransactionID string
	OutOrderNo    string
	OrderID       string
	State         string
	Receivers     []ProfitReceiverResult
}

// NotifyVerifier 抽象回调验签与解密。
type NotifyVerifier interface {
	// VerifyAndDecryptNotify 校验回调签名（时间戳、序列号、RSA 签名）并解密 resource。
	VerifyAndDecryptNotify(headers http.Header, rawBody []byte) (*NotifyEnvelope, error)
}

// PaymentGateway 抽象支付预下单、查单、关单及回调验签。
type PaymentGateway interface {
	NotifyVerifier
	// Prepay 发起 JSAPI/小程序预下单，返回 prepay_id 与调起支付参数。
	Prepay(ctx context.Context, req *PrepayRequest) (*PrepayResponse, error)
	// PayParams 根据已有 prepay_id 重新生成调起支付参数（供幂等复用）。
	PayParams(ctx context.Context, prepayID string) (*PayParams, error)
	// QueryOrder 按商户订单号查单。
	QueryOrder(ctx context.Context, outTradeNo string) (*OrderQueryResult, error)
	// CloseOrder 关闭未支付订单。
	CloseOrder(ctx context.Context, outTradeNo string) error
}

// RefundGateway 抽象退款申请、查询及退款回调验签。
type RefundGateway interface {
	NotifyVerifier
	// Refund 申请退款（同一 out_refund_no 幂等）。
	Refund(ctx context.Context, req *RefundRequest) (*RefundResult, error)
	// QueryRefund 按商户退款单号查询退款。
	QueryRefund(ctx context.Context, outRefundNo string) (*RefundResult, error)
}

// TransferGateway 抽象微信商家转账（供 T10/T16 提现打款使用）。
type TransferGateway interface {
	// Transfer 发起转账（同一 OutBillNo 幂等，返回 transfer_bill_no/state）。
	Transfer(ctx context.Context, req *TransferRequest) (*TransferResult, error)
	// QueryTransfer 按商户转账单号查询转账单。
	QueryTransfer(ctx context.Context, outBillNo string) (*TransferResult, error)
}

// ProfitSharingGateway 抽象分账能力（预留，机构返点默认走站内佣金+提现）。
type ProfitSharingGateway interface {
	AddReceiver(ctx context.Context, req *ProfitReceiverRequest) (*ProfitReceiverResult, error)
	DeleteReceiver(ctx context.Context, req *ProfitReceiverRequest) error
	RequestProfitSharing(ctx context.Context, req *ProfitSharingRequest) (*ProfitSharingResult, error)
	QueryProfitSharing(ctx context.Context, outOrderNo, transactionID string) (*ProfitSharingResult, error)
	FinishProfitSharing(ctx context.Context, req *FinishProfitSharingRequest) (*ProfitSharingResult, error)
}

// Gateway 汇总任一实现（真实或 mock）需要提供的全部能力。
type Gateway interface {
	PaymentGateway
	RefundGateway
	TransferGateway
	ProfitSharingGateway
}

// validatePrepayRequest 校验预下单入参。
func validatePrepayRequest(req *PrepayRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 预下单参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OutTradeNo) == "" {
		return fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.Description) == "" {
		return fmt.Errorf("%w: description 不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OpenID) == "" {
		return fmt.Errorf("%w: openid 不能为空", ErrInvalidParam)
	}
	if req.Amount <= 0 {
		return fmt.Errorf("%w: 支付金额必须大于 0", ErrInvalidAmount)
	}
	return nil
}

// validateRefundRequest 校验退款入参。
func validateRefundRequest(req *RefundRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 退款参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OutTradeNo) == "" {
		return fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OutRefundNo) == "" {
		return fmt.Errorf("%w: out_refund_no 不能为空", ErrInvalidParam)
	}
	if req.Amount <= 0 || req.Refund <= 0 {
		return fmt.Errorf("%w: 退款金额必须大于 0", ErrInvalidAmount)
	}
	if req.Refund > req.Amount {
		return fmt.Errorf("%w: 退款金额不能超过原订单金额", ErrInvalidAmount)
	}
	return nil
}

// validateTransferRequest 校验商家转账入参。
func validateTransferRequest(req *TransferRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 转账参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OutBillNo) == "" {
		return fmt.Errorf("%w: out_bill_no 不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.OpenID) == "" {
		return fmt.Errorf("%w: openid 不能为空", ErrInvalidParam)
	}
	if req.Amount <= 0 {
		return fmt.Errorf("%w: 转账金额必须大于 0", ErrInvalidAmount)
	}
	return nil
}

// validateReceiverRequest 校验分账接收方入参。
func validateReceiverRequest(req *ProfitReceiverRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 分账接收方参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.Type) == "" || strings.TrimSpace(req.Account) == "" {
		return fmt.Errorf("%w: 分账接收方 type/account 不能为空", ErrInvalidParam)
	}
	return nil
}

// validateProfitSharingRequest 校验分账请求入参。
func validateProfitSharingRequest(req *ProfitSharingRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 分账请求参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.TransactionID) == "" || strings.TrimSpace(req.OutOrderNo) == "" {
		return fmt.Errorf("%w: transaction_id/out_order_no 不能为空", ErrInvalidParam)
	}
	if len(req.Receivers) == 0 {
		return fmt.Errorf("%w: 分账接收方不能为空", ErrInvalidParam)
	}
	for _, r := range req.Receivers {
		if strings.TrimSpace(r.Type) == "" || strings.TrimSpace(r.Account) == "" {
			return fmt.Errorf("%w: 分账接收方 type/account 不能为空", ErrInvalidParam)
		}
		if r.Amount <= 0 {
			return fmt.Errorf("%w: 分账金额必须大于 0", ErrInvalidAmount)
		}
	}
	return nil
}

// validateFinishProfitSharingRequest 校验完结分账入参。
func validateFinishProfitSharingRequest(req *FinishProfitSharingRequest) error {
	if req == nil {
		return fmt.Errorf("%w: 完结分账参数不能为空", ErrInvalidParam)
	}
	if strings.TrimSpace(req.TransactionID) == "" || strings.TrimSpace(req.OutOrderNo) == "" {
		return fmt.Errorf("%w: transaction_id/out_order_no 不能为空", ErrInvalidParam)
	}
	return nil
}
