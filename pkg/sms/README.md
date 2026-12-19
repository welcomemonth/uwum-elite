# pkg/sms

可复用的短信发送包（阿里云短信 V3 RPC 签名 + 本地 mock），不依赖 `internal` 包，供通知派发与抽签等后续业务场景直接调用。

## 环境变量

| 变量 | 说明 |
|---|---|
| `SMS_ACCESS_KEY_ID` | 阿里云 AccessKey ID |
| `SMS_ACCESS_KEY_SECRET` | 阿里云 AccessKey Secret |
| `SMS_SIGN_NAME` | 已审核短信签名 |
| `SMS_MOCK` | `=1` 强制本地 mock（只写 `sms.mock` 日志，手机号脱敏；模板码 `mock_fail` 模拟失败） |

- 三项密钥齐全且未开启 mock：调用阿里云 `SendSms`。
- 三项密钥只配置 1–2 项：`New` / `NewFromEnv` 返回 `ErrPartialConfig`，调用方应启动失败。
- 三项密钥均未配置：返回 `ErrNotConfigured` 态并回退 mock 发送器（短信能力关闭，不阻断其他功能）。

## 用法

```go
sender, err := sms.NewFromEnv()
if err != nil { return err }
err = sender.Send(ctx, &sms.Request{
    Phone: "13800138000",
    Template: "SMS_123456",
    Params: map[string]string{"name": "张三", "event": "2027 国舞菁英"},
    Scene: "lottery_remind",
})
```

- `Params` 以 JSON 序列化写入阿里云 `TemplateParam`；空参数为 `{}`。
- 发送日志默认由 mock 输出 `sms.mock` 结构化日志，手机号统一使用 `pkg/mask` 脱敏。
- 当前抽签业务按要求暂不发送/入队短信通知，后续接入可直接复用本包。
