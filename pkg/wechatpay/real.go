package wechatpay

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-pay/gopay"
	wxpay "github.com/go-pay/gopay/wechat/v3"
)

// RealGateway 基于 gopay 微信支付 V3 客户端实现 Gateway。
type RealGateway struct {
	cfg       Config
	client    *wxpay.ClientV3
	tolerance time.Duration
	now       func() time.Time
}

var _ Gateway = (*RealGateway)(nil)

// NewRealGateway 创建真实网关：读取商户私钥与回调验签材料并初始化 gopay 客户端。
func NewRealGateway(cfg *Config) (*RealGateway, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	privateKeyPEM, err := os.ReadFile(cfg.MchPrivateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("%w: 读取商户私钥失败 %s: %v", ErrNotConfigured, cfg.MchPrivateKeyPath, err)
	}
	client, err := wxpay.NewClientV3(cfg.MchID, cfg.MchCertSerialNo, cfg.APIv3Key, string(privateKeyPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: 初始化 gopay 客户端失败: %v", ErrNotConfigured, err)
	}
	if cfg.ProxyHost != "" {
		client.SetProxyHost(cfg.ProxyHost)
	}
	if err := setupNotifyVerification(client, cfg); err != nil {
		return nil, err
	}
	return &RealGateway{
		cfg:       *cfg,
		client:    client,
		tolerance: cfg.notifyTolerance(),
		now:       cfg.now,
	}, nil
}

// setupNotifyVerification 按配置装载回调验签公钥（公钥模式 / 平台证书文件 / 自动获取）。
func setupNotifyVerification(client *wxpay.ClientV3, cfg *Config) error {
	switch {
	case cfg.PublicKeyPath != "":
		content, err := os.ReadFile(cfg.PublicKeyPath)
		if err != nil {
			return fmt.Errorf("%w: 读取微信支付公钥失败 %s: %v", ErrNotConfigured, cfg.PublicKeyPath, err)
		}
		if err := client.AutoVerifySignByPublicKey(content, cfg.PublicKeyID); err != nil {
			return fmt.Errorf("%w: 加载微信支付公钥失败: %v", ErrNotConfigured, err)
		}
	case cfg.PlatformCertPath != "":
		content, err := os.ReadFile(cfg.PlatformCertPath)
		if err != nil {
			return fmt.Errorf("%w: 读取微信平台证书失败 %s: %v", ErrNotConfigured, cfg.PlatformCertPath, err)
		}
		serial := strings.TrimSpace(cfg.PlatformCertSerialNo)
		if serial == "" {
			serial, err = parsePlatformCertSerial(content)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrNotConfigured, err)
			}
		}
		if err := client.AutoVerifySignByCert(content, serial); err != nil {
			return fmt.Errorf("%w: 加载微信平台证书失败: %v", ErrNotConfigured, err)
		}
	case cfg.AutoFetchPlatformCert:
		// gopay AutoVerifySign(true) 启动时立即拉取证书，并启动每 12 小时刷新协程。
		if err := client.AutoVerifySign(true); err != nil {
			return fmt.Errorf("wechatpay: 自动获取微信平台证书失败: %w", err)
		}
	default:
		return fmt.Errorf("%w: 缺少回调验签材料", ErrNotConfigured)
	}
	return nil
}

// Prepay 调用 gopay V3TransactionJsapi 预下单，并生成前端调起支付参数。
func (g *RealGateway) Prepay(ctx context.Context, req *PrepayRequest) (*PrepayResponse, error) {
	if err := validatePrepayRequest(req); err != nil {
		return nil, err
	}
	bm := make(gopay.BodyMap)
	bm.Set("appid", g.cfg.AppID)
	bm.Set("mchid", g.cfg.MchID)
	bm.Set("description", req.Description)
	bm.Set("out_trade_no", req.OutTradeNo)
	notifyURL := strings.TrimSpace(req.NotifyURL)
	if notifyURL == "" {
		notifyURL = g.cfg.NotifyURL
	}
	if notifyURL != "" {
		bm.Set("notify_url", notifyURL)
	}
	if req.Attach != "" {
		bm.Set("attach", req.Attach)
	}
	if !req.TimeExpire.IsZero() {
		bm.Set("time_expire", formatWeChatTime(req.TimeExpire))
	}
	currency := req.Currency
	if currency == "" {
		currency = "CNY"
	}
	bm.Set("amount", gopay.BodyMap{"total": req.Amount, "currency": currency})
	bm.Set("payer", gopay.BodyMap{"openid": req.OpenID})

	rsp, err := g.client.V3TransactionJsapi(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: JSAPI 预下单失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil || strings.TrimSpace(rsp.Response.PrepayId) == "" {
		return nil, fmt.Errorf("wechatpay: JSAPI 预下单返回空 prepay_id")
	}
	prepayID := rsp.Response.PrepayId
	params, err := g.PayParams(ctx, prepayID)
	if err != nil {
		return nil, err
	}
	return &PrepayResponse{PrepayID: prepayID, PayParams: params}, nil
}

// PayParams 使用 gopay PaySignOfJSAPI 生成调起支付参数。
func (g *RealGateway) PayParams(_ context.Context, prepayID string) (*PayParams, error) {
	prepayID = strings.TrimSpace(prepayID)
	if prepayID == "" {
		return nil, fmt.Errorf("%w: prepay_id 不能为空", ErrInvalidParam)
	}
	jsapi, err := g.client.PaySignOfJSAPI(g.cfg.AppID, prepayID)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 生成 JSAPI 支付签名失败: %w", err)
	}
	return &PayParams{
		AppID:     jsapi.AppId,
		TimeStamp: jsapi.TimeStamp,
		NonceStr:  jsapi.NonceStr,
		Package:   jsapi.Package,
		SignType:  jsapi.SignType,
		PaySign:   jsapi.PaySign,
	}, nil
}

// QueryOrder 按商户订单号查单。
func (g *RealGateway) QueryOrder(ctx context.Context, outTradeNo string) (*OrderQueryResult, error) {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return nil, fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	rsp, err := g.client.V3TransactionQueryOrder(ctx, wxpay.OutTradeNo, outTradeNo)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 查询订单失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 查询订单返回为空")
	}
	r := rsp.Response
	result := &OrderQueryResult{
		OutTradeNo:     r.OutTradeNo,
		TransactionID:  r.TransactionId,
		TradeState:     r.TradeState,
		TradeStateDesc: r.TradeStateDesc,
		TradeType:      r.TradeType,
		SuccessTime:    r.SuccessTime,
	}
	if r.Amount != nil {
		result.AmountTotal = int64(r.Amount.Total)
	}
	if r.Payer != nil {
		result.PayerOpenID = r.Payer.Openid
	}
	return result, nil
}

// CloseOrder 关闭未支付订单。
func (g *RealGateway) CloseOrder(ctx context.Context, outTradeNo string) error {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if outTradeNo == "" {
		return fmt.Errorf("%w: out_trade_no 不能为空", ErrInvalidParam)
	}
	rsp, err := g.client.V3TransactionCloseOrder(ctx, outTradeNo)
	if err != nil {
		return fmt.Errorf("wechatpay: 关闭订单失败: %w", err)
	}
	return checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error)
}

// Refund 调用 gopay V3Refund 申请退款。
func (g *RealGateway) Refund(ctx context.Context, req *RefundRequest) (*RefundResult, error) {
	if err := validateRefundRequest(req); err != nil {
		return nil, err
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", req.OutTradeNo)
	bm.Set("out_refund_no", req.OutRefundNo)
	notifyURL := strings.TrimSpace(req.NotifyURL)
	if notifyURL == "" {
		notifyURL = g.cfg.RefundNotifyURL
	}
	if notifyURL != "" {
		bm.Set("notify_url", notifyURL)
	}
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		bm.Set("reason", reason)
	}
	currency := req.Currency
	if currency == "" {
		currency = "CNY"
	}
	bm.Set("amount", gopay.BodyMap{
		"refund":   req.Refund,
		"total":    req.Amount,
		"currency": currency,
	})
	rsp, err := g.client.V3Refund(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 申请退款失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 申请退款返回为空")
	}
	r := rsp.Response
	result := &RefundResult{
		RefundID:            r.RefundId,
		OutRefundNo:         r.OutRefundNo,
		OutTradeNo:          r.OutTradeNo,
		TransactionID:       r.TransactionId,
		Status:              r.Status,
		CreateTime:          r.CreateTime,
		SuccessTime:         r.SuccessTime,
		UserReceivedAccount: r.UserReceivedAccount,
	}
	if r.Amount != nil {
		result.AmountTotal = int64(r.Amount.Total)
		result.AmountRefund = int64(r.Amount.Refund)
	}
	return result, nil
}

// QueryRefund 按商户退款单号查询退款。
func (g *RealGateway) QueryRefund(ctx context.Context, outRefundNo string) (*RefundResult, error) {
	outRefundNo = strings.TrimSpace(outRefundNo)
	if outRefundNo == "" {
		return nil, fmt.Errorf("%w: out_refund_no 不能为空", ErrInvalidParam)
	}
	rsp, err := g.client.V3RefundQuery(ctx, outRefundNo, nil)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 查询退款失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 查询退款返回为空")
	}
	r := rsp.Response
	result := &RefundResult{
		RefundID:            r.RefundId,
		OutRefundNo:         r.OutRefundNo,
		OutTradeNo:          r.OutTradeNo,
		TransactionID:       r.TransactionId,
		Status:              r.Status,
		CreateTime:          r.CreateTime,
		SuccessTime:         r.SuccessTime,
		UserReceivedAccount: r.UserReceivedAccount,
	}
	if r.Amount != nil {
		result.AmountTotal = int64(r.Amount.Total)
		result.AmountRefund = int64(r.Amount.Refund)
	}
	return result, nil
}

// Transfer 调用 gopay V3TransferBills 发起商家转账。
func (g *RealGateway) Transfer(ctx context.Context, req *TransferRequest) (*TransferResult, error) {
	if err := validateTransferRequest(req); err != nil {
		return nil, err
	}
	sceneID := strings.TrimSpace(req.TransferSceneID)
	if sceneID == "" {
		sceneID = strings.TrimSpace(g.cfg.TransferSceneID)
	}
	if sceneID == "" {
		sceneID = DefaultTransferSceneID
	}
	appID := strings.TrimSpace(req.AppID)
	if appID == "" {
		appID = g.cfg.AppID
	}
	bm := make(gopay.BodyMap)
	bm.Set("appid", appID)
	bm.Set("out_bill_no", req.OutBillNo)
	bm.Set("transfer_scene_id", sceneID)
	bm.Set("openid", req.OpenID)
	bm.Set("transfer_amount", req.Amount)
	bm.Set("transfer_remark", req.Remark)
	notifyURL := strings.TrimSpace(req.NotifyURL)
	if notifyURL == "" {
		notifyURL = g.cfg.TransferNotifyURL
	}
	if notifyURL != "" {
		bm.Set("notify_url", notifyURL)
	}
	reportInfos := req.TransferSceneReportInfos
	if len(reportInfos) == 0 {
		reportInfos = g.cfg.TransferSceneReportInfos
	}
	// 微信商家转账要求按转账场景传入对应的报备信息，缺失会返回 PARAM_ERROR。
	if len(reportInfos) == 0 {
		return nil, fmt.Errorf("%w: 商家转账场景 %s 未配置 transfer_scene_report_infos（转账场景报备信息）", ErrInvalidParam, sceneID)
	}
	infos := make([]gopay.BodyMap, 0, len(reportInfos))
	for _, info := range reportInfos {
		infoType := strings.TrimSpace(info.InfoType)
		infoContent := strings.TrimSpace(info.InfoContent)
		if infoType == "" || infoContent == "" {
			return nil, fmt.Errorf("%w: 转账场景报备信息 info_type 与 info_content 均不能为空", ErrInvalidParam)
		}
		infos = append(infos, gopay.BodyMap{
			"info_type":    infoType,
			"info_content": infoContent,
		})
	}
	bm.Set("transfer_scene_report_infos", infos)
	if userName := strings.TrimSpace(req.UserName); userName != "" {
		// 真实接口要求敏感字段使用平台公钥加密。
		cipherText, err := g.client.V3EncryptText(userName)
		if err != nil {
			return nil, fmt.Errorf("wechatpay: 加密收款人姓名失败: %w", err)
		}
		bm.Set("user_name", cipherText)
	}
	rsp, err := g.client.V3TransferBills(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 发起商家转账失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 发起商家转账返回为空")
	}
	r := rsp.Response
	result := &TransferResult{
		OutBillNo:      r.OutBillNo,
		TransferBillNo: r.TransferBillNo,
		State:          r.State,
		FailReason:     r.FailReason,
		CreateTime:     r.CreateTime,
		PackageInfo:    r.PackageInfo,
		Amount:         req.Amount,
	}
	if result.OutBillNo == "" {
		result.OutBillNo = req.OutBillNo
	}
	return result, nil
}

// QueryTransfer 按商户转账单号查询转账单。
func (g *RealGateway) QueryTransfer(ctx context.Context, outBillNo string) (*TransferResult, error) {
	outBillNo = strings.TrimSpace(outBillNo)
	if outBillNo == "" {
		return nil, fmt.Errorf("%w: out_bill_no 不能为空", ErrInvalidParam)
	}
	rsp, err := g.client.V3TransferBillsMerchantQuery(ctx, outBillNo)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 查询商家转账失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 查询商家转账返回为空")
	}
	r := rsp.Response
	return &TransferResult{
		OutBillNo:      r.OutBillNo,
		TransferBillNo: r.TransferBillNo,
		State:          r.State,
		FailReason:     r.FailReason,
		CreateTime:     r.CreateTime,
		Amount:         int64(r.TransferAmount),
	}, nil
}

// AddReceiver 添加分账接收方。
func (g *RealGateway) AddReceiver(ctx context.Context, req *ProfitReceiverRequest) (*ProfitReceiverResult, error) {
	if err := validateReceiverRequest(req); err != nil {
		return nil, err
	}
	bm := g.receiverBodyMap(req)
	rsp, err := g.client.V3ProfitShareAddReceiver(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 添加分账接收方失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	result := &ProfitReceiverResult{Type: req.Type, Account: req.Account, Result: "SUCCESS"}
	if rsp.Response != nil {
		if rsp.Response.Type != "" {
			result.Type = rsp.Response.Type
		}
		if rsp.Response.Account != "" {
			result.Account = rsp.Response.Account
		}
	}
	return result, nil
}

// DeleteReceiver 删除分账接收方。
func (g *RealGateway) DeleteReceiver(ctx context.Context, req *ProfitReceiverRequest) error {
	if err := validateReceiverRequest(req); err != nil {
		return err
	}
	bm := g.receiverBodyMap(req)
	rsp, err := g.client.V3ProfitShareDeleteReceiver(ctx, bm)
	if err != nil {
		return fmt.Errorf("wechatpay: 删除分账接收方失败: %w", err)
	}
	return checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error)
}

// RequestProfitSharing 请求分账。
func (g *RealGateway) RequestProfitSharing(ctx context.Context, req *ProfitSharingRequest) (*ProfitSharingResult, error) {
	if err := validateProfitSharingRequest(req); err != nil {
		return nil, err
	}
	receivers := make([]gopay.BodyMap, 0, len(req.Receivers))
	for _, r := range req.Receivers {
		item := gopay.BodyMap{
			"type":    r.Type,
			"account": r.Account,
			"amount":  r.Amount,
		}
		if r.Description != "" {
			item.Set("description", r.Description)
		}
		receivers = append(receivers, item)
	}
	bm := make(gopay.BodyMap)
	bm.Set("appid", g.cfg.AppID)
	bm.Set("transaction_id", req.TransactionID)
	bm.Set("out_order_no", req.OutOrderNo)
	bm.Set("receivers", receivers)
	bm.Set("unfreeze_unsplit", req.UnfreezeUnsplit)
	if sub := firstNonEmpty(req.SubMchID, g.cfg.SubMchID); sub != "" {
		bm.Set("sub_mchid", sub)
	}
	rsp, err := g.client.V3ProfitShareOrder(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 请求分账失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 请求分账返回为空")
	}
	r := rsp.Response
	return &ProfitSharingResult{
		TransactionID: firstNonEmpty(r.TransactionId, req.TransactionID),
		OutOrderNo:    firstNonEmpty(r.OutOrderNo, req.OutOrderNo),
		OrderID:       r.OrderId,
		State:         r.State,
		Receivers:     toProfitReceiverResults(r.Receivers),
	}, nil
}

// QueryProfitSharing 按商户分账单号与微信支付订单号查询分账结果。
func (g *RealGateway) QueryProfitSharing(ctx context.Context, outOrderNo, transactionID string) (*ProfitSharingResult, error) {
	outOrderNo = strings.TrimSpace(outOrderNo)
	transactionID = strings.TrimSpace(transactionID)
	if outOrderNo == "" || transactionID == "" {
		return nil, fmt.Errorf("%w: out_order_no/transaction_id 不能为空", ErrInvalidParam)
	}
	bm := make(gopay.BodyMap)
	bm.Set("transaction_id", transactionID)
	if sub := strings.TrimSpace(g.cfg.SubMchID); sub != "" {
		bm.Set("sub_mchid", sub)
	}
	rsp, err := g.client.V3ProfitShareOrderQuery(ctx, outOrderNo, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 查询分账结果失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 查询分账结果返回为空")
	}
	r := rsp.Response
	return &ProfitSharingResult{
		TransactionID: r.TransactionId,
		OutOrderNo:    firstNonEmpty(r.OutOrderNo, outOrderNo),
		OrderID:       r.OrderId,
		State:         r.State,
		Receivers:     toProfitReceiverResults(r.Receivers),
	}, nil
}

// FinishProfitSharing 完结分账（解冻剩余资金）。
func (g *RealGateway) FinishProfitSharing(ctx context.Context, req *FinishProfitSharingRequest) (*ProfitSharingResult, error) {
	if err := validateFinishProfitSharingRequest(req); err != nil {
		return nil, err
	}
	bm := make(gopay.BodyMap)
	bm.Set("transaction_id", req.TransactionID)
	bm.Set("out_order_no", req.OutOrderNo)
	if req.Description != "" {
		bm.Set("description", req.Description)
	}
	if sub := firstNonEmpty(req.SubMchID, g.cfg.SubMchID); sub != "" {
		bm.Set("sub_mchid", sub)
	}
	rsp, err := g.client.V3ProfitShareOrderUnfreeze(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 完结分账失败: %w", err)
	}
	if err := checkGopayResponse(rsp.Code, rsp.ErrResponse, rsp.Error); err != nil {
		return nil, err
	}
	if rsp.Response == nil {
		return nil, fmt.Errorf("wechatpay: 完结分账返回为空")
	}
	r := rsp.Response
	return &ProfitSharingResult{
		TransactionID: firstNonEmpty(r.TransactionId, req.TransactionID),
		OutOrderNo:    firstNonEmpty(r.OutOrderNo, req.OutOrderNo),
		OrderID:       r.OrderId,
		State:         r.State,
		Receivers:     toProfitReceiverResults(r.Receivers),
	}, nil
}

// VerifyAndDecryptNotify 校验时间戳、证书序列号与 RSA 签名后，使用 APIv3 密钥 AES-GCM 解密 resource。
func (g *RealGateway) VerifyAndDecryptNotify(headers http.Header, rawBody []byte) (*NotifyEnvelope, error) {
	if len(strings.TrimSpace(string(rawBody))) == 0 {
		return nil, fmt.Errorf("%w: 回调报文为空", ErrInvalidNotifyPayload)
	}
	pubKeyMap := g.client.WxPublicKeyMap()
	timestamp, serial, err := extractAndVerifyNotifyHeaders(headers, rawBody, g.now(), g.tolerance, func(serial string) *rsa.PublicKey {
		return pubKeyMap[serial]
	})
	if err != nil {
		return nil, err
	}
	raw, res, err := parseEncryptedEnvelope(rawBody)
	if err != nil {
		return nil, err
	}
	plain, err := DecryptNotifyResource(g.cfg.APIv3Key, res.Nonce, res.AssociatedData, res.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecryptFailed, err)
	}
	if !json.Valid(plain) || len(strings.TrimSpace(string(plain))) == 0 {
		return nil, fmt.Errorf("%w: 解密结果不是合法 JSON", ErrInvalidNotifyPayload)
	}
	if err := checkResourceMerchant(plain, &g.cfg); err != nil {
		return nil, err
	}
	resourceCopy := append(json.RawMessage(nil), plain...)
	return &NotifyEnvelope{
		ID:           raw.ID,
		CreateTime:   raw.CreateTime,
		EventType:    raw.EventType,
		Summary:      raw.Summary,
		ResourceType: raw.ResourceType,
		OriginalType: res.OriginalType,
		Resource:     resourceCopy,
		RawBody:      append([]byte(nil), rawBody...),
		Serial:       serial,
		Timestamp:    timestamp,
	}, nil
}

// receiverBodyMap 构造添加/删除分账接收方请求体（appid 为微信 V3 必填字段）。
func (g *RealGateway) receiverBodyMap(req *ProfitReceiverRequest) gopay.BodyMap {
	bm := make(gopay.BodyMap)
	bm.Set("appid", g.cfg.AppID)
	bm.Set("type", req.Type)
	bm.Set("account", req.Account)
	if req.Name != "" {
		bm.Set("name", req.Name)
	}
	if req.RelationType != "" {
		bm.Set("relation_type", req.RelationType)
	}
	if req.CustomRelation != "" {
		bm.Set("custom_relation", req.CustomRelation)
	}
	if sub := firstNonEmpty(req.SubMchID, g.cfg.SubMchID); sub != "" {
		bm.Set("sub_mchid", sub)
	}
	return bm
}

// checkGopayResponse 将 gopay 返回的非成功状态映射为 APIError。
func checkGopayResponse(httpStatus int, errResp wxpay.ErrResponse, raw string) error {
	if httpStatus == wxpay.Success || httpStatus == 0 {
		return nil
	}
	code := strings.TrimSpace(errResp.Code)
	if code == "" {
		code = "WECHATPAY_ERROR"
	}
	message := strings.TrimSpace(errResp.Message)
	if message == "" {
		message = strings.TrimSpace(raw)
	}
	return &APIError{
		Code:       code,
		Message:    message,
		HTTPStatus: httpStatus,
		Raw:        raw,
	}
}

// toProfitReceiverResults 转换 gopay 分账接收方结果。
func toProfitReceiverResults(list []*wxpay.ProfitSharingReceiver) []ProfitReceiverResult {
	if len(list) == 0 {
		return nil
	}
	out := make([]ProfitReceiverResult, 0, len(list))
	for _, r := range list {
		if r == nil {
			continue
		}
		out = append(out, ProfitReceiverResult{
			Type:        r.Type,
			Account:     r.Account,
			Amount:      int64(r.Amount),
			Description: r.Description,
			Result:      r.Result,
			FailReason:  r.FailReason,
		})
	}
	return out
}

// formatWeChatTime 将时间格式化为微信要求的东八区 RFC3339（无小数秒）。
func formatWeChatTime(t time.Time) string {
	cst := time.FixedZone("CST", 8*60*60)
	return t.In(cst).Format("2006-01-02T15:04:05-07:00")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
