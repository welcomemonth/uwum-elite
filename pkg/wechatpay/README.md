# pkg/wechatpay

基于 `github.com/go-pay/gopay@v1.5.123`（wechat/v3）封装微信支付基础设施，供 T13-T16 复用。

## 文件

- `config.go`：环境变量读取（`Config` / `LoadConfigFromEnv` / `Validate`）
- `types.go`：领域入参/出参、`PaymentGateway` / `RefundGateway` / `TransferGateway` / `ProfitSharingGateway` / `Gateway`
- `real.go`：`RealGateway`，封装 gopay V3 预下单、查单、关单、退款、退款查询、商家转账、分账、回调验签解密
- `mock.go`：`MockGateway`，确定性、并发安全的本地实现与回调构造辅助
- `crypto.go`：AES-256-GCM 加解密、SHA256-RSA 签名/验签、`BuildSignedNotify` 回调构造
- `gateway.go`：`NewGateway` / `NewGatewayFromEnv`
- `profit_sharing.go`：`NewProfitSharingGateway` 分账开关包装（关闭时返回 `ErrProfitSharingDisabled`）

## 配置方式

行为开关（`mock`、回调地址、`auto_fetch_cert`、`profit_sharing_enabled`、转账场景等）读取
`config.yaml` 的 `wechat_pay` 段（示例见 `deploy/config.yaml`）；真实支付所需的凭据组整体从环境变量读取：
`WECHAT_MCHID`、`WECHAT_APPID`、`WECHAT_MCH_SERIAL_NO`、`WECHAT_PAY_API_V3_KEY`、
`WECHAT_PAY_PRIVATE_KEY_FILE`、`WECHAT_PAY_PUBLIC_KEY_FILE`、`WECHAT_PAY_PUBLIC_KEY_ID`
（兼容旧变量名 `WECHAT_PAY_MCH_ID` / `WECHAT_PAY_APP_ID` / `WECHAT_PAY_MCH_CERT_SERIAL_NO` /
`WECHAT_PAY_MCH_PRIVATE_KEY_PATH`，新变量名优先）。
回调地址留空时自动使用 `server.dashboard_base_url` 拼接 `/v1/payments/wechat/notify` 与
`/v1/payments/wechat/refund-notify`。完整占位见仓库根目录 `.env.example`。

### 环境变量（凭证组，与 .env 一致）

| 变量 | 说明 |
|---|---|
| `WECHAT_APPID` | 小程序 AppID（JSAPI 支付与登录共用；兼容旧 `WECHAT_PAY_APP_ID`） |
| `WECHAT_MCHID` | 商户号（兼容旧 `WECHAT_PAY_MCH_ID`） |
| `WECHAT_MCH_SERIAL_NO` | 商户 API 证书序列号（兼容旧 `WECHAT_PAY_MCH_CERT_SERIAL_NO`） |
| `WECHAT_PAY_API_V3_KEY` | APIv3 密钥，32 字节 |
| `WECHAT_PAY_PRIVATE_KEY_FILE` | 商户私钥 `apiclient_key.pem` 路径（兼容旧 `WECHAT_PAY_MCH_PRIVATE_KEY_PATH`） |
| `WECHAT_PAY_PUBLIC_KEY_FILE` / `WECHAT_PAY_PUBLIC_KEY_ID` | 微信支付公钥及公钥 ID（推荐） |
| `WECHAT_PAY_PLATFORM_CERT_PATH` / `WECHAT_PAY_PLATFORM_CERT_SERIAL_NO` | 平台证书模式（与公钥模式二选一） |

### config.yaml `wechat_pay` 行为开关

| 配置项 | 说明 |
|---|---|
| `mock` | `true` 强制使用 `MockGateway`（本地/联调），生产改 `false` |
| `auto_fetch_cert` | 启动时自动获取平台证书（gopay 定期刷新） |
| `notify_url` / `refund_notify_url` | 留空自动用 `server.dashboard_base_url` 拼接 `/v1/payments/wechat/notify`、`/refund-notify` |
| `transfer_notify_url` | 商家转账回调地址（当前无回调处理路由，默认留空） |
| `transfer_scene_id` / `sub_mch_id` / `proxy_host` | 转账场景 ID（默认 `1000`）、服务商子商户号、代理域名 |
| `profit_sharing_enabled` | 分账能力开关，默认 `false` |
| `refund_watchdog_enable_mock` | mock 网关下是否启用退款看门狗 |

真实模式要求：`MchID/AppID/APIv3Key(32字节)/MchCertSerialNo/MchPrivateKeyPath/NotifyURL/RefundNotifyURL` 必填，且三种回调验签材料任选其一；`app.env=dev` 且材料缺失/不可读时回退 mock，`prod` 缺配置直接启动失败。

### 服务接入（T13）

`internal/data/wechatpay.go` 的 `NewWechatPayGateway()` 读取 `NewWechatPayConfig()`（`wechat_pay` 开关 + `.env` 凭据组）并注册进 Wire：`wechat_pay.mock=true`（或旧 `WECHAT_PAY_MOCK=1`）显式启用 mock；仅 `app.env=dev`（或旧 `APP_ENV=dev`）且支付材料缺失/不可读时自动回退 mock；staging/prod 缺配置直接启动失败，不静默降级。后台模拟支付回调接口仅在 `WECHAT_PAY_MOCK=1` 或 `APP_ENV=dev` 时开放，真实模式返回 `PAYMENT_MOCK_NOTIFY_DISABLED`。预下单接口读取 `WECHAT_PAY_NOTIFY_URL` 作为 `notify_url` 默认值，`prepay_id` 持久化在 `orders.prepay_id`，重复预下单复用并调用 `PayParams` 重新生成调起参数。

### 分账与商家转账接入（T16）

- 分账：`pkg/wechatpay` 提供 `ProfitSharingGateway`（添加/删除接收方、请求分账、查询分账、完结分账），真实实现调用 gopay `V3ProfitShare*`，mock 实现为确定性内存实现；`internal/data/wechatpay.go` 的 `NewProfitSharingGateway` 按 `wechat_pay.profit_sharing_enabled=true`（或旧 `WECHAT_PAY_PROFIT_SHARING_ENABLED=1`）装配，默认关闭并返回 `ErrProfitSharingDisabled`。`internal/biz/payment.ProfitSharingUsecase` 统一抛 `PROFIT_SHARING_DISABLED` 错误、写结构化日志（`profit_sharing.*`）与操作审计（`admin.profit_sharing.*`，`target_type=profit_sharing`），不新增表。
- 口径：**机构返点默认采用站内佣金 + 提现，不默认接入微信支付分账 API**；分账能力仅按配置开关预留，供后续按需启用。
- 提现商家转账：`internal/data/transfer_gateway.go` 的 `NewTransferGateway` 已切换为 `wechatpay.Gateway` 适配器（mock/真实随 `wechat_pay.mock` 与真实凭据切换）：`wx_transfer_no` 作为 `out_bill_no`（失败重试复用幂等），`transfer_bill_no` 映射为 `wx_transfer_id`，真实模式收款人姓名由 gopay 平台公钥加密上传。mock 模式保持 `fail_once`（同一单号首次 FAIL、重试 SUCCESS）与 `fail_`（始终 FAIL）收款人约定。

### 退款看门狗（T19）

`internal/biz/refund.RunRefundWatchdog` 由调度器 `refund_watchdog` 任务周期执行（`scheduler.refund_watchdog_minutes`，默认 10 分钟）：扫描 `processing/approved` 且超过窗口未回调的工单，调用 `QueryRefund(ctx, out_refund_no)`（`out_refund_no = ticket_no`）查单；`SUCCESS` 幂等补结账（同事务推进订单/报名/名额、退款流水、佣金冲正与通知入队）、`CLOSED/ABNORMAL` 回退 `refund_failed` 与订单 `paid` 以支持重试、`PROCESSING` 等待下轮、查询/落库失败仅输出 `refund.*` 告警并跳过，不阻断同批其他工单。mock 网关默认跳过看门狗；测试/联调可设置 `REFUND_WATCHDOG_ENABLE_MOCK=1` 显式开启，并使用退款原因前缀约定 `mock_query_success_` / `mock_query_closed_` / `mock_query_abnormal_` / `mock_query_fail_` 模拟 `QueryRefund` 结果。

### 退款接入（T15）

`internal/data/wechatpay.go` 注册 `NewRefundGateway` / `NewRefundOptions`：同意退款时调用 `RefundGateway.Refund`，以工单号 `ticket_no` 作为 `out_refund_no`（重试复用同一单号幂等），受理成功后把微信 `refund_id` 持久化到 `refund_tickets.refund_id`（部分唯一）。退款回调地址由 `WECHAT_PAY_REFUND_NOTIFY_URL` 配置，路由 `POST /v1/payments/wechat/refund-notify` 免登录并验签解密后处理：`SUCCESS` 同事务推进工单/订单/报名/名额、写/补齐退款流水、接入 T09 佣金冲正并入队 `message_logs(scene=refund_result)`；`CLOSED/ABNORMAL` 回退 `refund_failed`/订单 `paid`、流水 `failed` 并允许重试，迟到的成功回调仍以成功为准。后台 `complete` 模拟入口仅在 `WECHAT_PAY_MOCK=1` 或 `APP_ENV=dev` 时开放。

## 接口速览

```go
gw, err := wechatpay.NewGatewayFromEnv() // 返回 Gateway（含全部子接口）
// 也可按需注入更小的接口：PaymentGateway / RefundGateway / TransferGateway / ProfitSharingGateway
```

- 支付：`Prepay(ctx, *PrepayRequest)` 返回 `PrepayResponse{PrepayID, PayParams}`；`PayParams(ctx, prepayID)` 复用已持久化 `prepay_id` 重新生成调起参数；`QueryOrder(ctx, outTradeNo)`；`CloseOrder(ctx, outTradeNo)`。
  - `PrepayRequest.TimeExpire` 为 `time.Time`，真实实现格式化为东八区 RFC3339（`2027-01-01T11:40:00+08:00`）。
  - `PayParams` JSON 字段为 camelCase：`timeStamp/nonceStr/package/signType/paySign`（另含 `appId`）。
- 退款：`Refund(ctx, *RefundRequest)`（`Amount` 原订单总额、`Refund` 本次退款金额，均分）；`QueryRefund(ctx, outRefundNo)`。
- 回调：`VerifyAndDecryptNotify(headers http.Header, rawBody []byte) (*NotifyEnvelope, error)`；校验 `Wechatpay-Timestamp` 偏差 ≤5 分钟、`Wechatpay-Serial` 与已加载公钥序列号匹配、RSA 签名，再 AES-256-GCM 解密并校验 `appid/mchid`（字段存在时）。`NotifyEnvelope` 含 `Resource json.RawMessage`、`RawBody`，可用 `env.PayResource()` / `env.RefundResource()` 解码。
- 商家转账：`Transfer(ctx, *TransferRequest)`（`OutBillNo` 即 DB `wx_transfer_no` / 微信 `out_bill_no`，返回 `TransferBillNo` 即 `wx_transfer_id` 与 `State`）；`QueryTransfer(ctx, outBillNo)`。
- 分账：`AddReceiver` / `DeleteReceiver`（请求体携带 `appid`）、`RequestProfitSharing`、`QueryProfitSharing(ctx, outOrderNo, transactionID)`（查询参数携带 `transaction_id`）、`FinishProfitSharing`。通过 `NewProfitSharingGateway(gw, cfg.ProfitSharingEnabled)` 按开关包装；机构返点默认仍走站内佣金+提现，分账能力按配置开关预留。

## 回调签名辅助

```go
// 构造一份合法签名加密回调（测试 fixture / 生成工具）
signed, err := wechatpay.BuildSignedNotify(apiV3Key, rsaPrivateKey, serial,
    "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", &payNotifyData)
// signed.Headers / signed.Body 可直接写入 http.Request
```

`MockGateway` 提供 `BuildPayNotify` / `BuildRefundNotify`（使用进程内动态生成的临时 RSA 密钥，不落盘、不提交仓库），以及 `MarkOrderPaid` / `MarkRefundSuccess` / `SetOrderState` / `SetRefundStatus` / `SetTransferState` / `Reset`。

## Mock 行为约定

- 稳定性：`prepay_id = MockPrepayID(out_trade_no)`、`transaction_id = MockTransactionID(out_trade_no)`、`refund_id = MockRefundID(out_refund_no)`、`transfer_bill_no = MockTransferBillNo(out_bill_no)`、分账 `order_id = MockProfitOrderID(out_order_no)`，均为哈希生成的稳定值；`PaySign` 固定 `MOCK-SIGN`、`SignType=RSA`、`Package=prepay_id=<prepay_id>`。
- 失败触发：单号/描述（`reason`、`remark`、接收方 `Description` 等）以 `fail_` 开头返回 `APIError{Code:"MOCK_FAILURE", HTTPStatus:400}`；金额（支付/退款/转账/分账接收方金额）等于 `422` 分返回 `APIError{Code:"PARAM_ERROR", HTTPStatus:400}`。可用 `wechatpay.IsAPIErrorCode(err, ...)` 判断。商家转账收款人 `openid`/`user_name` 以 `fail_once` 开头：同一 `out_bill_no` 首次返回 `FAIL`、重试 `SUCCESS`；以其他 `fail_` 开头始终 `FAIL`。
- 状态默认：`QueryOrder` 未知/未支付返回 `NOTPAY`（与系统 API 文档一致）；`Refund` 返回 `PROCESSING`；`Transfer` 返回 `SUCCESS`；分账请求返回 `FINISHED`。订单/退款/转账/分账状态可通过 `Set*`/`Mark*` 方法在单测中配置；`Reset()` 清空全部状态，均并发安全。
- 回调：`VerifyAndDecryptNotify` 同时支持
  1. **明文 mock 回调**（不做验签解密，直接接受 resource JSON 或 `{"resource": {...}}` 明文信封），供本地联调与 e2e 脚本直接 curl；
  2. `BuildPayNotify` / `BuildRefundNotify` 生成的签名加密回调，完整执行时间戳/序列号/验签/AES-GCM 校验，篡改 body、错误序列号、过期时间戳分别返回 `ErrInvalidSignature` / `ErrSerialMismatch` / `ErrInvalidTimestamp`。
- 真实回调请求头：`Wechatpay-Timestamp`、`Wechatpay-Nonce`、`Wechatpay-Signature`、`Wechatpay-Serial`。

## gopay v3 适配说明

- 锁定版本：`github.com/go-pay/gopay v1.5.123`（Go 1.25.7 兼容；gopay 仅引入 wechat/v3 及其依赖，实际模块版本见 go.mod）。
- 回调验签公钥加载适配：
  - 微信支付公钥模式调用 `client.AutoVerifySignByPublicKey(content, publicKeyID)`，`publicKeyID` 需保留 `PUB_KEY_ID_` 前缀；
  - 平台证书模式调用 `client.AutoVerifySignByCert(content, serial)`，序列号缺省时由本包从自签/平台证书的 PEM 中解析并转大写十六进制；
  - 自动获取模式调用 `client.AutoVerifySign(true)`，由 gopay 启动时拉取并每 12 小时刷新。加载后的公钥表通过 `client.WxPublicKeyMap()` 暴露（key 为证书序列号），本包用其做 `Wechatpay-Serial` 白名单并校验 RSA-SHA256 签名。
- 回调解密使用标准库 `crypto/aes` + `cipher.NewGCM` 实现 AES-256-GCM（与 gopay `V3DecryptNotifyCipherTextToBytes` 等价的算法规格，便于直接校验 nonce/associated_data 与 base64 错误）；解密后校验 resource 中存在的 `appid`/`mchid` 与配置一致。
- 业务接口直接调用 gopay：`V3TransactionJsapi`、`PaySignOfJSAPI`、`V3TransactionQueryOrder`、`V3TransactionCloseOrder`、`V3Refund`、`V3RefundQuery`、`V3TransferBills`、`V3TransferBillsMerchantQuery`、`V3ProfitShareAddReceiver`、`V3ProfitShareDeleteReceiver`、`V3ProfitShareOrder`、`V3ProfitShareOrderQuery`、`V3ProfitShareOrderUnfreeze`。
- e2e 脚本联调：mock 模式下可直接 `curl -X POST` 发送明文 resource JSON（支付/退款字段与解密后的 resource 一致），无需签名头；若需验证真实验签链路，可在 Go 测试/脚本中用 `BuildSignedNotify` 或 `MockGateway.BuildPayNotify/BuildRefundNotify` 生成完整 `Wechatpay-*` 请求头与加密 body。
