package data

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

const (
	mockFailTemplate  = "mock_fail"
	aliyunSMSEndpoint = "https://dysmsapi.aliyuncs.com/"
)

// NewNotificationSender 根据环境变量创建短信发送器：
//   - SMS_MOCK=1 或三项密钥均未配置：mock 发送器（只写日志，template=mock_fail 模拟失败）
//   - 三项密钥（SMS_ACCESS_KEY_ID / SMS_ACCESS_KEY_SECRET / SMS_SIGN_NAME）齐全：阿里云短信
//   - 只配置部分密钥：返回启动错误
func NewNotificationSender() (messagebiz.Sender, error) {
	accessKeyID := strings.TrimSpace(os.Getenv("SMS_ACCESS_KEY_ID"))
	accessKeySecret := strings.TrimSpace(os.Getenv("SMS_ACCESS_KEY_SECRET"))
	signName := strings.TrimSpace(os.Getenv("SMS_SIGN_NAME"))
	if os.Getenv("SMS_MOCK") == "1" || (accessKeyID == "" && accessKeySecret == "" && signName == "") {
		return &mockSender{}, nil
	}
	if accessKeyID == "" || accessKeySecret == "" || signName == "" {
		return nil, fmt.Errorf("SMS_ACCESS_KEY_ID / SMS_ACCESS_KEY_SECRET / SMS_SIGN_NAME 必须同时配置")
	}
	return &aliyunSMSSender{
		accessKeyID:     accessKeyID,
		accessKeySecret: accessKeySecret,
		signName:        signName,
		client:          &http.Client{Timeout: 5 * time.Second},
	}, nil
}

type mockSender struct{}

func (s *mockSender) Send(ctx context.Context, msg *messagebiz.MessageLog) error {
	if msg == nil {
		return fmt.Errorf("message is nil")
	}
	template := ""
	if msg.Template != nil {
		template = *msg.Template
	}
	if template == mockFailTemplate {
		return fmt.Errorf("mock sms send failed")
	}
	slog.InfoContext(ctx, "sms.mock",
		"scene", msg.Scene,
		"target_type", msg.TargetType,
		"target_id", msg.TargetID.String(),
		"phone", mask.Phone(msg.Phone),
		"template", template,
	)
	return nil
}

type aliyunSMSSender struct {
	accessKeyID     string
	accessKeySecret string
	signName        string
	client          *http.Client
}

func (s *aliyunSMSSender) Send(ctx context.Context, msg *messagebiz.MessageLog) error {
	if msg == nil {
		return fmt.Errorf("message is nil")
	}
	templateCode := ""
	if msg.Template != nil {
		templateCode = strings.TrimSpace(*msg.Template)
	}
	if templateCode == "" {
		return fmt.Errorf("sms template code is empty")
	}
	params := map[string]string{
		"AccessKeyId":      s.accessKeyID,
		"Action":           "SendSms",
		"Format":           "JSON",
		"PhoneNumbers":     msg.Phone,
		"RegionId":         "cn-hangzhou",
		"SignName":         s.signName,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   randomNonce(),
		"SignatureVersion": "1.0",
		"TemplateCode":     templateCode,
		// 当前 message_logs 不存模板变量，模板正文需静态化；后续可扩展模板参数存储
		"TemplateParam": "{}",
		"Timestamp":     time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":       "2017-05-25",
	}
	canonical := canonicalQuery(params)
	stringToSign := "GET&%2F&" + percentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(s.accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	endpoint := aliyunSMSEndpoint + "?" + canonical + "&Signature=" + percentEncode(signature)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var payload struct {
		Code      string `json:"Code"`
		Message   string `json:"Message"`
		RequestId string `json:"RequestId"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return err
	}
	if payload.Code != "OK" {
		return fmt.Errorf("aliyun sms error %s: %s", payload.Code, payload.Message)
	}
	return nil
}

// canonicalQuery 按阿里云 RPC 规范排序并编码查询参数。
func canonicalQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, percentEncode(k)+"="+percentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

// percentEncode 按阿里云 POP 签名规范编码。
func percentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func randomNonce() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
