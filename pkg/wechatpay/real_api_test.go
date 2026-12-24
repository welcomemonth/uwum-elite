package wechatpay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedAPIRequest struct {
	Method   string
	Path     string
	RawQuery string
	Body     map[string]any
}

func TestRealGatewayProfitSharingRequestFormatting(t *testing.T) {
	privKey, privPEM, pubPEM := generateTestKeyPEM(t)
	dir := t.TempDir()
	privPath := writeTempFile(t, dir, "apiclient_key.pem", privPEM)
	pubPath := writeTempFile(t, dir, "wechatpay_pub.pem", pubPEM)
	serial := "PUB_KEY_ID_TEST"

	var mu sync.Mutex
	var captured []capturedAPIRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyMap := map[string]any{}
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &bodyMap)
		}
		mu.Lock()
		captured = append(captured, capturedAPIRequest{
			Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Body: bodyMap,
		})
		mu.Unlock()

		status := http.StatusOK
		respBody := ""
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v3/profitsharing/receivers/add":
			if bodyMap["account"] == "bad_account" {
				status = http.StatusBadRequest
				respBody = `{"code":"PARAM_ERROR","message":"接收方参数错误"}`
			} else {
				respBody = `{"type":"PERSONAL_OPENID","account":"openid-1"}`
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v3/profitsharing/receivers/delete":
			respBody = `{"type":"PERSONAL_OPENID","account":"openid-1"}`
		case r.Method == http.MethodPost && r.URL.Path == "/v3/profitsharing/orders":
			respBody = `{"transaction_id":"TX-PS","out_order_no":"PS-1","order_id":"ORD-PS-1","state":"FINISHED",` +
				`"receivers":[{"amount":1000,"description":"返点","type":"PERSONAL_OPENID","account":"openid-1","result":"SUCCESS"}]}`
		case r.Method == http.MethodGet && r.URL.Path == "/v3/profitsharing/orders/PS-1":
			respBody = `{"transaction_id":"TX-PS","out_order_no":"PS-1","order_id":"ORD-PS-1","state":"FINISHED",` +
				`"receivers":[{"amount":1000,"description":"返点","type":"PERSONAL_OPENID","account":"openid-1","result":"SUCCESS"}]}`
		case r.Method == http.MethodPost && r.URL.Path == "/v3/profitsharing/orders/unfreeze":
			respBody = `{"transaction_id":"TX-PS","out_order_no":"PS-1","order_id":"ORD-PS-1","state":"FINISHED"}`
		default:
			status = http.StatusNotFound
			respBody = `{"code":"RESOURCE_NOT_EXISTS","message":"not found"}`
		}

		if status == http.StatusOK {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			nonce := "api-test-nonce"
			sig, err := SignNotifySignature(privKey, ts, nonce, []byte(respBody))
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set(HeaderTimestamp, ts)
			w.Header().Set(HeaderNonce, nonce)
			w.Header().Set(HeaderSignature, sig)
			w.Header().Set(HeaderSerial, serial)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, respBody)
	}))
	defer server.Close()

	cfg := &Config{
		MchID:             "1900000109",
		AppID:             "wx-test-appid",
		APIv3Key:          testAPIv3Key,
		MchCertSerialNo:   "MCH-SERIAL-01",
		MchPrivateKeyPath: privPath,
		PublicKeyPath:     pubPath,
		PublicKeyID:       serial,
		NotifyURL:         "https://example.com/notify",
		RefundNotifyURL:   "https://example.com/refund-notify",
		ProxyHost:         server.URL,
		SubMchID:          "SUB-MCH-1",
	}
	gw, err := NewRealGateway(cfg)
	if err != nil {
		t.Fatalf("创建真实网关失败: %v", err)
	}
	ctx := context.Background()

	// 添加/删除分账接收方必须携带 appid 与 sub_mchid。
	recv, err := gw.AddReceiver(ctx, &ProfitReceiverRequest{
		Type: "PERSONAL_OPENID", Account: "openid-1", Name: "张三", RelationType: "USER",
	})
	if err != nil || recv == nil || recv.Result != "SUCCESS" || recv.Account != "openid-1" {
		t.Fatalf("AddReceiver 结果异常: %+v err=%v", recv, err)
	}
	if err := gw.DeleteReceiver(ctx, &ProfitReceiverRequest{Type: "PERSONAL_OPENID", Account: "openid-1"}); err != nil {
		t.Fatalf("DeleteReceiver 失败: %v", err)
	}

	// 请求分账：携带 appid/receivers/unfreeze_unsplit。
	sharing, err := gw.RequestProfitSharing(ctx, &ProfitSharingRequest{
		TransactionID: "TX-PS", OutOrderNo: "PS-1", Description: "机构返点",
		UnfreezeUnsplit: true,
		Receivers: []ProfitReceiver{
			{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 1000, Description: "返点"},
		},
	})
	if err != nil || sharing == nil || sharing.OrderID != "ORD-PS-1" ||
		sharing.State != ProfitSharingStateFinished || len(sharing.Receivers) != 1 ||
		sharing.Receivers[0].Amount != 1000 || sharing.Receivers[0].Result != "SUCCESS" {
		t.Fatalf("RequestProfitSharing 结果异常: %+v err=%v", sharing, err)
	}

	// 查询分账结果：GET 必须带 transaction_id 查询参数。
	query, err := gw.QueryProfitSharing(ctx, "PS-1", "TX-PS")
	if err != nil || query == nil || query.OrderID != "ORD-PS-1" || query.TransactionID != "TX-PS" ||
		query.State != ProfitSharingStateFinished || len(query.Receivers) != 1 {
		t.Fatalf("QueryProfitSharing 结果异常: %+v err=%v", query, err)
	}

	// 完结分账：携带 transaction_id/out_order_no/description/sub_mchid。
	finish, err := gw.FinishProfitSharing(ctx, &FinishProfitSharingRequest{
		TransactionID: "TX-PS", OutOrderNo: "PS-1", Description: "完结分账",
	})
	if err != nil || finish == nil || finish.State != ProfitSharingStateFinished || finish.OrderID != "ORD-PS-1" {
		t.Fatalf("FinishProfitSharing 结果异常: %+v err=%v", finish, err)
	}

	// 业务错误响应映射为 APIError。
	_, err = gw.AddReceiver(ctx, &ProfitReceiverRequest{
		Type: "PERSONAL_OPENID", Account: "bad_account", RelationType: "USER",
	})
	if !IsAPIErrorCode(err, "PARAM_ERROR") {
		t.Fatalf("业务错误应映射 APIError PARAM_ERROR，实际: %v", err)
	}

	mu.Lock()
	reqs := append([]capturedAPIRequest(nil), captured...)
	mu.Unlock()
	if len(reqs) != 6 {
		t.Fatalf("期望记录 6 次请求，实际 %d: %+v", len(reqs), reqs)
	}

	// 1. AddReceiver
	add := reqs[0]
	if add.Method != http.MethodPost || add.Path != "/v3/profitsharing/receivers/add" {
		t.Fatalf("AddReceiver 请求方法与路径异常: %+v", add)
	}
	if add.Body["appid"] != cfg.AppID || add.Body["sub_mchid"] != cfg.SubMchID ||
		add.Body["type"] != "PERSONAL_OPENID" || add.Body["account"] != "openid-1" ||
		add.Body["name"] != "张三" || add.Body["relation_type"] != "USER" {
		t.Fatalf("AddReceiver 请求体异常: %+v", add.Body)
	}
	// 2. DeleteReceiver
	del := reqs[1]
	if del.Method != http.MethodPost || del.Path != "/v3/profitsharing/receivers/delete" {
		t.Fatalf("DeleteReceiver 请求方法与路径异常: %+v", del)
	}
	if del.Body["appid"] != cfg.AppID || del.Body["sub_mchid"] != cfg.SubMchID ||
		del.Body["type"] != "PERSONAL_OPENID" || del.Body["account"] != "openid-1" {
		t.Fatalf("DeleteReceiver 请求体应包含 appid: %+v", del.Body)
	}
	// 3. RequestProfitSharing
	orderReq := reqs[2]
	if orderReq.Method != http.MethodPost || orderReq.Path != "/v3/profitsharing/orders" {
		t.Fatalf("RequestProfitSharing 请求异常: %+v", orderReq)
	}
	if orderReq.Body["appid"] != cfg.AppID || orderReq.Body["transaction_id"] != "TX-PS" ||
		orderReq.Body["out_order_no"] != "PS-1" || orderReq.Body["unfreeze_unsplit"] != true ||
		orderReq.Body["sub_mchid"] != cfg.SubMchID {
		t.Fatalf("RequestProfitSharing 请求体异常: %+v", orderReq.Body)
	}
	receivers, ok := orderReq.Body["receivers"].([]any)
	if !ok || len(receivers) != 1 {
		t.Fatalf("RequestProfitSharing receivers 异常: %+v", orderReq.Body["receivers"])
	}
	firstReceiver, _ := receivers[0].(map[string]any)
	if firstReceiver["type"] != "PERSONAL_OPENID" || firstReceiver["account"] != "openid-1" ||
		firstReceiver["amount"] != float64(1000) || firstReceiver["description"] != "返点" {
		t.Fatalf("分账接收方请求体异常: %+v", firstReceiver)
	}
	// 4. QueryProfitSharing
	queryReq := reqs[3]
	if queryReq.Method != http.MethodGet || queryReq.Path != "/v3/profitsharing/orders/PS-1" {
		t.Fatalf("QueryProfitSharing 请求异常: %+v", queryReq)
	}
	if !strings.Contains(queryReq.RawQuery, "transaction_id=TX-PS") ||
		!strings.Contains(queryReq.RawQuery, "sub_mchid=SUB-MCH-1") {
		t.Fatalf("QueryProfitSharing 缺少 transaction_id/sub_mchid 查询参数: %q", queryReq.RawQuery)
	}
	// 5. FinishProfitSharing
	finishReq := reqs[4]
	if finishReq.Method != http.MethodPost || finishReq.Path != "/v3/profitsharing/orders/unfreeze" {
		t.Fatalf("FinishProfitSharing 请求异常: %+v", finishReq)
	}
	if finishReq.Body["transaction_id"] != "TX-PS" || finishReq.Body["out_order_no"] != "PS-1" ||
		finishReq.Body["description"] != "完结分账" || finishReq.Body["sub_mchid"] != cfg.SubMchID {
		t.Fatalf("FinishProfitSharing 请求体异常: %+v", finishReq.Body)
	}
	// 6. 错误响应请求
	badReq := reqs[5]
	if badReq.Body["appid"] != cfg.AppID || badReq.Body["account"] != "bad_account" {
		t.Fatalf("错误响应用例请求体异常: %+v", badReq.Body)
	}
}

func TestRealGatewayTransferRequestFormatting(t *testing.T) {
	privKey, privPEM, pubPEM := generateTestKeyPEM(t)
	dir := t.TempDir()
	privPath := writeTempFile(t, dir, "apiclient_key.pem", privPEM)
	pubPath := writeTempFile(t, dir, "wechatpay_pub.pem", pubPEM)
	serial := "PUB_KEY_ID_TEST"

	var mu sync.Mutex
	var captured []capturedAPIRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyMap := map[string]any{}
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &bodyMap)
		}
		mu.Lock()
		captured = append(captured, capturedAPIRequest{
			Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Body: bodyMap,
		})
		mu.Unlock()

		status := http.StatusOK
		respBody := ""
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v3/fund-app/mch-transfer/transfer-bills":
			respBody = `{"out_bill_no":"WD-1","transfer_bill_no":"TXB-1","create_time":"2027-01-01T10:00:00+08:00","state":"SUCCESS"}`
		case r.Method == http.MethodGet && r.URL.Path == "/v3/fund-app/mch-transfer/transfer-bills/out-bill-no/WD-1":
			respBody = `{"out_bill_no":"WD-1","transfer_bill_no":"TXB-1","state":"ACCEPTED","transfer_amount":900,"transfer_remark":"提现","fail_reason":""}`
		default:
			status = http.StatusNotFound
			respBody = `{"code":"RESOURCE_NOT_EXISTS","message":"not found"}`
		}
		if status == http.StatusOK {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			nonce := "api-test-nonce"
			sig, err := SignNotifySignature(privKey, ts, nonce, []byte(respBody))
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set(HeaderTimestamp, ts)
			w.Header().Set(HeaderNonce, nonce)
			w.Header().Set(HeaderSignature, sig)
			w.Header().Set(HeaderSerial, serial)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, respBody)
	}))
	defer server.Close()

	cfg := &Config{
		MchID:             "1900000109",
		AppID:             "wx-test-appid",
		APIv3Key:          testAPIv3Key,
		MchCertSerialNo:   "MCH-SERIAL-01",
		MchPrivateKeyPath: privPath,
		PublicKeyPath:     pubPath,
		PublicKeyID:       serial,
		NotifyURL:         "https://example.com/notify",
		RefundNotifyURL:   "https://example.com/refund-notify",
		TransferNotifyURL: "https://example.com/transfer-notify",
		TransferSceneID:   "1005",
		TransferSceneReportInfos: []TransferSceneReportInfo{
			{InfoType: "岗位类型", InfoContent: "兼职"},
			{InfoType: "报酬说明", InfoContent: "赛事推荐佣金"},
		},
		ProxyHost:            server.URL,
		ProfitSharingEnabled: true,
	}
	gw, err := NewRealGateway(cfg)
	if err != nil {
		t.Fatalf("创建真实网关失败: %v", err)
	}
	ctx := context.Background()

	tr, err := gw.Transfer(ctx, &TransferRequest{
		OutBillNo: "WD-1", OpenID: "openid-1", Amount: 900, Remark: "机构提现",
	})
	if err != nil || tr == nil || tr.TransferBillNo != "TXB-1" || tr.State != TransferStateSuccess || tr.Amount != 900 {
		t.Fatalf("Transfer 结果异常: %+v err=%v", tr, err)
	}
	q, err := gw.QueryTransfer(ctx, "WD-1")
	if err != nil || q == nil || q.TransferBillNo != "TXB-1" || q.State != TransferStateAccepted || q.Amount != 900 {
		t.Fatalf("QueryTransfer 结果异常: %+v err=%v", q, err)
	}

	mu.Lock()
	reqs := append([]capturedAPIRequest(nil), captured...)
	mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("期望记录 2 次请求，实际 %d: %+v", len(reqs), reqs)
	}
	createReq := reqs[0]
	if createReq.Method != http.MethodPost || createReq.Path != "/v3/fund-app/mch-transfer/transfer-bills" {
		t.Fatalf("Transfer 请求异常: %+v", createReq)
	}
	if createReq.Body["appid"] != cfg.AppID || createReq.Body["out_bill_no"] != "WD-1" ||
		createReq.Body["openid"] != "openid-1" || createReq.Body["transfer_amount"] != float64(900) ||
		createReq.Body["transfer_remark"] != "机构提现" || createReq.Body["transfer_scene_id"] != "1005" ||
		createReq.Body["notify_url"] != cfg.TransferNotifyURL {
		t.Fatalf("Transfer 请求体异常: %+v", createReq.Body)
	}
	reportInfos, ok := createReq.Body["transfer_scene_report_infos"].([]any)
	if !ok || len(reportInfos) != 2 {
		t.Fatalf("Transfer 应携带 transfer_scene_report_infos: %+v", createReq.Body)
	}
	first, _ := reportInfos[0].(map[string]any)
	if first["info_type"] != "岗位类型" || first["info_content"] != "兼职" {
		t.Fatalf("转账场景报备信息异常: %+v", reportInfos)
	}
	if _, hasName := createReq.Body["user_name"]; hasName {
		t.Fatalf("未传收款人姓名时不应携带 user_name: %+v", createReq.Body)
	}
	queryReq := reqs[1]
	if queryReq.Method != http.MethodGet || queryReq.Path != "/v3/fund-app/mch-transfer/transfer-bills/out-bill-no/WD-1" {
		t.Fatalf("QueryTransfer 请求异常: %+v", queryReq)
	}
}
