package wechatpay

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const testAPIv3Key = "0123456789abcdef0123456789abcdef"

func TestEncryptDecryptNotifyResource(t *testing.T) {
	plain := []byte(`{"out_trade_no":"ORD-1","amount":{"total":100}}`)
	nonce := "abcdef123456"
	ad := "transaction"

	cipherText, err := EncryptNotifyResource(testAPIv3Key, nonce, ad, plain)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if cipherText == "" || strings.Contains(cipherText, "ORD-1") {
		t.Fatalf("密文异常: %s", cipherText)
	}
	got, err := DecryptNotifyResource(testAPIv3Key, nonce, ad, cipherText)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if string(got) != string(plain) {
		t.Fatalf("明文不一致: got %s want %s", got, plain)
	}

	// 篡改密文。
	raw, _ := base64.StdEncoding.DecodeString(cipherText)
	raw[len(raw)-1] ^= 0xff
	tampered := base64.StdEncoding.EncodeToString(raw)
	if _, err := DecryptNotifyResource(testAPIv3Key, nonce, ad, tampered); err == nil {
		t.Fatalf("篡改密文应解密失败")
	}
	// 错误密钥。
	if _, err := DecryptNotifyResource("ffffffffffffffffffffffffffffffff", nonce, ad, cipherText); err == nil {
		t.Fatalf("错误密钥应解密失败")
	}
	// 错误 associated_data。
	if _, err := DecryptNotifyResource(testAPIv3Key, nonce, "refund", cipherText); err == nil {
		t.Fatalf("错误 associated_data 应解密失败")
	}
	// 错误 nonce 长度。
	if _, err := EncryptNotifyResource(testAPIv3Key, "short", ad, plain); err == nil {
		t.Fatalf("错误 nonce 长度应失败")
	}
	if _, err := DecryptNotifyResource(testAPIv3Key, "short", ad, cipherText); err == nil {
		t.Fatalf("错误 nonce 长度解密应失败")
	}
	// 错误密钥长度。
	if _, err := EncryptNotifyResource("short-key", nonce, ad, plain); err == nil {
		t.Fatalf("错误 APIv3 密钥长度应失败")
	}
}

func TestSignVerifyNotify(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	body := []byte(`{"id":"ev-1","resource":{}}`)
	ts := "1700000000"
	nonce := "nonce-123"

	sig, err := SignNotifySignature(key, ts, nonce, body)
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	if err := VerifyNotifySignature(&key.PublicKey, ts, nonce, body, sig); err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	// 篡改 body。
	if err := VerifyNotifySignature(&key.PublicKey, ts, nonce, append(body, ' '), sig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改 body 应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 篡改时间戳/nonce。
	if err := VerifyNotifySignature(&key.PublicKey, "1700000001", nonce, body, sig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改时间戳应返回 ErrInvalidSignature，实际: %v", err)
	}
	if err := VerifyNotifySignature(&key.PublicKey, ts, "other", body, sig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改 nonce 应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 错误公钥。
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if err := VerifyNotifySignature(&other.PublicKey, ts, nonce, body, sig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("错误公钥应返回 ErrInvalidSignature，实际: %v", err)
	}
	// 非法 base64 签名。
	if err := VerifyNotifySignature(&key.PublicKey, ts, nonce, body, "!!!"); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("非法签名应返回 ErrInvalidSignature，实际: %v", err)
	}
	if err := VerifyNotifySignature(nil, ts, nonce, body, sig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("空公钥应返回 ErrInvalidSignature，实际: %v", err)
	}
}

func TestBuildSignedNotifyOptions(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	ts := time.Unix(1700000000, 0)
	resource := &PayNotifyData{
		OutTradeNo:    "ORD-B1",
		TransactionID: "TX-B1",
		TradeState:    TradeStateSuccess,
		Amount:        &NotifyAmount{Total: 1234},
	}
	signed, err := BuildSignedNotify(
		testAPIv3Key, key, "SERIAL-1",
		"TRANSACTION.SUCCESS", "encrypt-resource", "transaction",
		resource,
		WithNotifyID("EV-B1"),
		WithNotifyTimestamp(ts),
		WithNotifyNonce("fixed-nonce"),
		WithNotifyAssociatedData("custom-ad"),
	)
	if err != nil {
		t.Fatalf("构造签名回调失败: %v", err)
	}
	if signed.Serial != "SERIAL-1" || signed.Timestamp != "1700000000" || signed.Nonce != "fixed-nonce" {
		t.Fatalf("签名元数据异常: %+v", signed)
	}
	if signed.Headers.Get(HeaderSerial) != "SERIAL-1" ||
		signed.Headers.Get(HeaderTimestamp) != "1700000000" ||
		signed.Headers.Get(HeaderNonce) != "fixed-nonce" ||
		signed.Headers.Get(HeaderSignature) == "" {
		t.Fatalf("请求头异常: %+v", signed.Headers)
	}
	if err := VerifyNotifySignature(&key.PublicKey, signed.Timestamp, signed.Nonce, signed.Body, signed.Headers.Get(HeaderSignature)); err != nil {
		t.Fatalf("构造的回调验签失败: %v", err)
	}

	var envelope rawNotifyEnvelope
	if err := json.Unmarshal(signed.Body, &envelope); err != nil {
		t.Fatalf("解析回调报文失败: %v", err)
	}
	if envelope.ID != "EV-B1" || envelope.EventType != "TRANSACTION.SUCCESS" || envelope.ResourceType != "encrypt-resource" {
		t.Fatalf("信封字段异常: %+v", envelope)
	}
	var res notifyResource
	if err := json.Unmarshal(envelope.Resource, &res); err != nil {
		t.Fatalf("解析 resource 失败: %v", err)
	}
	if res.Algorithm != "AEAD_AES_256_GCM" || res.OriginalType != "transaction" || res.AssociatedData != "custom-ad" || len(res.Nonce) != 12 {
		t.Fatalf("resource 加密描述异常: %+v", res)
	}
	plain, err := DecryptNotifyResource(testAPIv3Key, res.Nonce, res.AssociatedData, res.Ciphertext)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	var decoded PayNotifyData
	if err := json.Unmarshal(plain, &decoded); err != nil {
		t.Fatalf("解密结果反序列化失败: %v", err)
	}
	if decoded.OutTradeNo != "ORD-B1" || decoded.Amount.Total != 1234 {
		t.Fatalf("解密结果异常: %+v", decoded)
	}

	// 默认 associated_data 取 originalType。
	def, err := BuildSignedNotify(testAPIv3Key, key, "SERIAL-1", "REFUND.SUCCESS", "encrypt-resource", "refund", &RefundNotifyData{OutRefundNo: "R1", RefundID: "RF1"})
	if err != nil {
		t.Fatalf("默认构造失败: %v", err)
	}
	var env2 rawNotifyEnvelope
	_ = json.Unmarshal(def.Body, &env2)
	var res2 notifyResource
	_ = json.Unmarshal(env2.Resource, &res2)
	if res2.AssociatedData != "refund" {
		t.Fatalf("默认 associated_data 应为 refund，实际 %s", res2.AssociatedData)
	}

	// 空私钥报错。
	if _, err := BuildSignedNotify(testAPIv3Key, nil, "S", "E", "R", "O", resource); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("空私钥应返回 ErrInvalidParam，实际: %v", err)
	}
	// 错误 APIv3 密钥长度报错。
	if _, err := BuildSignedNotify("bad-key", key, "S", "E", "R", "O", resource); err == nil {
		t.Fatalf("错误密钥长度应报错")
	}
}
