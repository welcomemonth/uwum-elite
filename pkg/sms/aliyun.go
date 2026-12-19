package sms

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type aliyunSender struct {
	accessKeyID     string
	accessKeySecret string
	signName        string
	endpoint        string
	client          *http.Client
	now             func() time.Time
}

func newAliyunSender(cfg *Config) *aliyunSender {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &aliyunSender{
		accessKeyID:     strings.TrimSpace(cfg.AccessKeyID),
		accessKeySecret: strings.TrimSpace(cfg.AccessKeySecret),
		signName:        strings.TrimSpace(cfg.SignName),
		endpoint:        endpoint,
		client:          client,
		now:             nowFn,
	}
}

func (s *aliyunSender) Send(ctx context.Context, req *Request) error {
	if err := req.Validate(); err != nil {
		return err
	}
	templateCode := strings.TrimSpace(req.Template)
	if templateCode == "" {
		return fmt.Errorf("%w: sms template code is empty", ErrInvalidRequest)
	}
	templateParam, err := templateParamJSON(req.Params)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	params := map[string]string{
		"AccessKeyId":      s.accessKeyID,
		"Action":           "SendSms",
		"Format":           "JSON",
		"PhoneNumbers":     strings.TrimSpace(req.Phone),
		"RegionId":         "cn-hangzhou",
		"SignName":         s.signName,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   fmt.Sprintf("%d", now.UnixNano()),
		"SignatureVersion": "1.0",
		"TemplateCode":     templateCode,
		"TemplateParam":    templateParam,
		"Timestamp":        now.Format("2006-01-02T15:04:05Z"),
		"Version":          "2017-05-25",
	}
	canonical := canonicalQuery(params)
	stringToSign := "GET&%2F&" + percentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(s.accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	separator := "?"
	if strings.Contains(s.endpoint, "?") {
		separator = "&"
	}
	requestURL := s.endpoint + separator + canonical + "&Signature=" + percentEncode(signature)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSendFailed, err)
	}
	resp, err := s.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSendFailed, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: http status %d", ErrSendFailed, resp.StatusCode)
	}
	var payload struct {
		Code      string `json:"Code"`
		Message   string `json:"Message"`
		RequestId string `json:"RequestId"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return fmt.Errorf("%w: 解析响应失败: %v", ErrSendFailed, err)
	}
	if payload.Code != "OK" {
		return fmt.Errorf("%w: aliyun sms error %s: %s", ErrSendFailed, payload.Code, payload.Message)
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
