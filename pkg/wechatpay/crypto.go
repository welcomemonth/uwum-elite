package wechatpay

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// randRead 便于测试替换随机源（默认 crypto/rand.Read）。
var randRead = rand.Read

// EncryptNotifyResource 使用 APIv3 密钥对回调 resource 执行 AES-256-GCM 加密，返回 base64 密文。
func EncryptNotifyResource(apiV3Key, nonce, associatedData string, plaintext []byte) (string, error) {
	gcm, err := newNotifyGCM(apiV3Key)
	if err != nil {
		return "", err
	}
	nonceBytes := []byte(nonce)
	if len(nonceBytes) != gcm.NonceSize() {
		return "", fmt.Errorf("wechatpay: AES-GCM nonce 长度必须为 %d 字节", gcm.NonceSize())
	}
	sealed := gcm.Seal(nil, nonceBytes, plaintext, []byte(associatedData))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptNotifyResource 使用 APIv3 密钥解密回调 resource（base64 密文）。
func DecryptNotifyResource(apiV3Key, nonce, associatedData, ciphertext string) ([]byte, error) {
	gcm, err := newNotifyGCM(apiV3Key)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 密文 base64 解码失败: %w", err)
	}
	nonceBytes := []byte(nonce)
	if len(nonceBytes) != gcm.NonceSize() {
		return nil, fmt.Errorf("wechatpay: AES-GCM nonce 长度必须为 %d 字节", gcm.NonceSize())
	}
	plain, err := gcm.Open(nil, nonceBytes, raw, []byte(associatedData))
	if err != nil {
		return nil, fmt.Errorf("wechatpay: AES-GCM 解密失败: %w", err)
	}
	return plain, nil
}

func newNotifyGCM(apiV3Key string) (cipher.AEAD, error) {
	key := []byte(apiV3Key)
	if len(key) != DefaultAPIv3KeyLen {
		return nil, fmt.Errorf("wechatpay: APIv3 密钥必须为 %d 字节", DefaultAPIv3KeyLen)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SignNotifySignature 按微信支付 V3 规则对 "时间戳\n随机串\n请求体\n" 做 SHA256-RSA 签名。
func SignNotifySignature(privateKey *rsa.PrivateKey, timestamp, nonce string, body []byte) (string, error) {
	if privateKey == nil {
		return "", fmt.Errorf("%w: 私钥为空", ErrInvalidParam)
	}
	sum := sha256.Sum256([]byte(timestamp + "\n" + nonce + "\n" + string(body) + "\n"))
	sig, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyNotifySignature 按微信支付 V3 规则验签；失败返回包装 ErrInvalidSignature 的错误。
func VerifyNotifySignature(publicKey *rsa.PublicKey, timestamp, nonce string, body []byte, signature string) error {
	if publicKey == nil {
		return fmt.Errorf("%w: 公钥为空", ErrInvalidSignature)
	}
	if strings.TrimSpace(signature) == "" {
		return fmt.Errorf("%w: 签名为空", ErrInvalidSignature)
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("%w: 签名 base64 解码失败: %v", ErrInvalidSignature, err)
	}
	sum := sha256.Sum256([]byte(timestamp + "\n" + nonce + "\n" + string(body) + "\n"))
	if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, sum[:], sig); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSignature, err)
	}
	return nil
}

// notifyResource 是回调报文中 resource 的加密描述。
type notifyResource struct {
	Algorithm      string `json:"algorithm"`
	OriginalType   string `json:"original_type,omitempty"`
	Ciphertext     string `json:"ciphertext"`
	AssociatedData string `json:"associated_data"`
	Nonce          string `json:"nonce"`
}

// rawNotifyEnvelope 是回调报文外层结构。
type rawNotifyEnvelope struct {
	ID           string          `json:"id"`
	CreateTime   string          `json:"create_time"`
	EventType    string          `json:"event_type"`
	Summary      string          `json:"summary"`
	ResourceType string          `json:"resource_type"`
	Resource     json.RawMessage `json:"resource"`
}

// SignedNotify 是构造好的回调请求（可直接写入 http.Request）。
type SignedNotify struct {
	Headers   http.Header
	Body      []byte
	Timestamp string
	Nonce     string
	Serial    string
}

// NotifyBuildOption 定制签名回调构造。
type NotifyBuildOption func(*notifyBuildOptions)

type notifyBuildOptions struct {
	id             string
	timestamp      time.Time
	nonce          string
	associatedData string
}

// WithNotifyID 指定回调通知 ID。
func WithNotifyID(id string) NotifyBuildOption {
	return func(o *notifyBuildOptions) { o.id = id }
}

// WithNotifyTimestamp 指定回调时间戳（同时用于 create_time 与签名头）。
func WithNotifyTimestamp(t time.Time) NotifyBuildOption {
	return func(o *notifyBuildOptions) { o.timestamp = t }
}

// WithNotifyNonce 指定签名请求头 Wechatpay-Nonce。
func WithNotifyNonce(nonce string) NotifyBuildOption {
	return func(o *notifyBuildOptions) { o.nonce = nonce }
}

// WithNotifyAssociatedData 指定 AES-GCM associated_data。
func WithNotifyAssociatedData(ad string) NotifyBuildOption {
	return func(o *notifyBuildOptions) { o.associatedData = ad }
}

// BuildSignedNotify 构造一份合法签名的加密回调（AES-256-GCM 加密 resource + RSA-SHA256 签名）。
// 主要用于单元测试 fixture 与 e2e 脚本生成合法回调请求；生产回调由微信平台产生。
func BuildSignedNotify(apiV3Key string, privateKey *rsa.PrivateKey, serial, eventType, resourceType, originalType string, resource any, opts ...NotifyBuildOption) (*SignedNotify, error) {
	if privateKey == nil {
		return nil, fmt.Errorf("%w: 回调签名私钥为空", ErrInvalidParam)
	}
	options := &notifyBuildOptions{
		timestamp: time.Now(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(options)
		}
	}
	if options.timestamp.IsZero() {
		options.timestamp = time.Now()
	}
	plaintext, err := json.Marshal(resource)
	if err != nil {
		return nil, fmt.Errorf("wechatpay: 序列化回调资源失败: %w", err)
	}
	resourceNonce, err := randomAlphaNum(12)
	if err != nil {
		return nil, err
	}
	associatedData := options.associatedData
	if associatedData == "" {
		associatedData = originalType
	}
	if associatedData == "" {
		associatedData = "transaction"
	}
	ciphertext, err := EncryptNotifyResource(apiV3Key, resourceNonce, associatedData, plaintext)
	if err != nil {
		return nil, err
	}
	id := options.id
	if id == "" {
		id = "EV-" + mockHash("notify-id", string(plaintext)+strconv.FormatInt(options.timestamp.UnixNano(), 10))
	}
	envelope := rawNotifyEnvelope{
		ID:           id,
		CreateTime:   options.timestamp.UTC().Format(time.RFC3339),
		EventType:    eventType,
		Summary:      "wechatpay notify",
		ResourceType: resourceType,
		Resource: mustJSON(notifyResource{
			Algorithm:      "AEAD_AES_256_GCM",
			OriginalType:   originalType,
			Ciphertext:     ciphertext,
			AssociatedData: associatedData,
			Nonce:          resourceNonce,
		}),
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	headerNonce := options.nonce
	if headerNonce == "" {
		headerNonce, err = randomHex(16)
		if err != nil {
			return nil, err
		}
	}
	timestamp := strconv.FormatInt(options.timestamp.Unix(), 10)
	signature, err := SignNotifySignature(privateKey, timestamp, headerNonce, body)
	if err != nil {
		return nil, err
	}
	headers := make(http.Header)
	headers.Set(HeaderTimestamp, timestamp)
	headers.Set(HeaderNonce, headerNonce)
	headers.Set(HeaderSignature, signature)
	headers.Set(HeaderSerial, serial)
	return &SignedNotify{
		Headers:   headers,
		Body:      body,
		Timestamp: timestamp,
		Nonce:     headerNonce,
		Serial:    serial,
	}, nil
}

// extractAndVerifyNotifyHeaders 统一校验回调头：存在性、时间戳偏差、证书序列号、RSA 签名。
func extractAndVerifyNotifyHeaders(headers http.Header, rawBody []byte, now time.Time, tolerance time.Duration, lookup func(serial string) *rsa.PublicKey) (timestamp, serial string, err error) {
	if headers == nil {
		return "", "", fmt.Errorf("%w: 缺少回调请求头", ErrInvalidSignature)
	}
	timestamp = strings.TrimSpace(headers.Get(HeaderTimestamp))
	nonce := strings.TrimSpace(headers.Get(HeaderNonce))
	signature := strings.TrimSpace(headers.Get(HeaderSignature))
	serial = strings.TrimSpace(headers.Get(HeaderSerial))
	if timestamp == "" || nonce == "" || signature == "" || serial == "" {
		return "", "", fmt.Errorf("%w: 缺少 Wechatpay-* 签名请求头", ErrInvalidSignature)
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return "", "", fmt.Errorf("%w: 时间戳格式非法", ErrInvalidTimestamp)
	}
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if time.Duration(diff)*time.Second > tolerance {
		return "", "", fmt.Errorf("%w: 时间戳偏差超过 %s", ErrInvalidTimestamp, tolerance)
	}
	pubKey := lookup(serial)
	if pubKey == nil {
		return "", "", fmt.Errorf("%w: serial=%s", ErrSerialMismatch, serial)
	}
	if err := VerifyNotifySignature(pubKey, timestamp, nonce, rawBody, signature); err != nil {
		return "", "", err
	}
	return timestamp, serial, nil
}

// parseEncryptedEnvelope 解析真实加密回调报文外层与 resource 描述。
func parseEncryptedEnvelope(rawBody []byte) (*rawNotifyEnvelope, *notifyResource, error) {
	var raw rawNotifyEnvelope
	if err := json.Unmarshal(rawBody, &raw); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidNotifyPayload, err)
	}
	if len(strings.TrimSpace(string(raw.Resource))) == 0 {
		return nil, nil, fmt.Errorf("%w: 缺少 resource", ErrInvalidNotifyPayload)
	}
	var res notifyResource
	if err := json.Unmarshal(raw.Resource, &res); err != nil {
		return nil, nil, fmt.Errorf("%w: resource 格式错误: %v", ErrInvalidNotifyPayload, err)
	}
	if res.Ciphertext == "" || res.Nonce == "" {
		return nil, nil, fmt.Errorf("%w: resource 缺少密文或 nonce", ErrInvalidNotifyPayload)
	}
	if res.Algorithm != "" && res.Algorithm != "AEAD_AES_256_GCM" {
		return nil, nil, fmt.Errorf("%w: 不支持的加密算法 %s", ErrInvalidNotifyPayload, res.Algorithm)
	}
	return &raw, &res, nil
}

// checkResourceMerchant 校验解密后资源中的 mchid/appid 与配置一致（字段存在时）。
func checkResourceMerchant(resource []byte, cfg *Config) error {
	if cfg == nil {
		return nil
	}
	var probe struct {
		AppID   string `json:"appid"`
		MchID   string `json:"mchid"`
		SpMchID string `json:"sp_mchid"`
	}
	if err := json.Unmarshal(resource, &probe); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidNotifyPayload, err)
	}
	if probe.AppID != "" && cfg.AppID != "" && probe.AppID != cfg.AppID {
		return fmt.Errorf("%w: appid=%s", ErrAppIDMismatch, probe.AppID)
	}
	mchID := probe.MchID
	if mchID == "" {
		mchID = probe.SpMchID
	}
	if mchID != "" && cfg.MchID != "" && mchID != cfg.MchID {
		return fmt.Errorf("%w: mchid=%s", ErrMerchantMismatch, mchID)
	}
	return nil
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := randRead(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func randomAlphaNum(n int) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, n)
	if _, err := randRead(buf); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}
