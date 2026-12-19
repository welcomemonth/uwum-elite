package wechatpay

import (
	"errors"
	"fmt"
)

// 领域内可判定的错误哨兵，便于上层通过 errors.Is 分支处理。
var (
	// ErrNotConfigured 表示微信支付配置缺失或材料不可读。
	ErrNotConfigured = errors.New("wechatpay: 配置不完整")
	// ErrInvalidParam 表示入参不合法。
	ErrInvalidParam = errors.New("wechatpay: 参数不合法")
	// ErrInvalidAmount 表示金额不合法。
	ErrInvalidAmount = errors.New("wechatpay: 金额不合法")
	// ErrInvalidSignature 表示回调验签失败或缺少签名请求头。
	ErrInvalidSignature = errors.New("wechatpay: 回调验签失败")
	// ErrInvalidTimestamp 表示回调时间戳格式非法或超出允许偏差。
	ErrInvalidTimestamp = errors.New("wechatpay: 回调时间戳无效或已过期")
	// ErrSerialMismatch 表示回调请求头证书序列号未匹配到可信公钥。
	ErrSerialMismatch = errors.New("wechatpay: 回调证书序列号不匹配")
	// ErrDecryptFailed 表示回调解密失败。
	ErrDecryptFailed = errors.New("wechatpay: 回调资源解密失败")
	// ErrInvalidNotifyPayload 表示回调报文格式不符合预期。
	ErrInvalidNotifyPayload = errors.New("wechatpay: 回调报文格式错误")
	// ErrMerchantMismatch 表示回调资源中的商户号与配置不一致。
	ErrMerchantMismatch = errors.New("wechatpay: 回调商户号不匹配")
	// ErrAppIDMismatch 表示回调资源中的 appid 与配置不一致。
	ErrAppIDMismatch = errors.New("wechatpay: 回调 appid 不匹配")
	// ErrProfitSharingDisabled 表示分账能力开关未开启。
	ErrProfitSharingDisabled = errors.New("wechatpay: 分账能力未开启")
)

// APIError 表示微信支付接口返回的业务错误（或 mock 约定的失败）。
type APIError struct {
	Code       string // 微信业务错误码，如 PARAM_ERROR / ORDER_NOT_EXIST
	Message    string // 错误描述
	HTTPStatus int    // HTTP 状态码（mock 场景为模拟状态码）
	Raw        string // 原始响应体，便于排查
	Cause      error  // 可选底层错误
}

// Error 实现 error 接口。
func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("wechatpay api error: status=%d code=%s message=%s", e.HTTPStatus, e.Code, e.Message)
	}
	return fmt.Sprintf("wechatpay api error: code=%s message=%s", e.Code, e.Message)
}

// Unwrap 返回底层错误。
func (e *APIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// ErrorCode 提取错误中的微信业务错误码。
func ErrorCode(err error) (string, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code, true
	}
	return "", false
}

// IsAPIErrorCode 判断错误是否为指定业务错误码。
func IsAPIErrorCode(err error, code string) bool {
	got, ok := ErrorCode(err)
	return ok && got == code
}
