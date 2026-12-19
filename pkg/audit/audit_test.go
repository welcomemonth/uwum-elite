package audit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type fakeRecorder struct {
	entries []Entry
	err     error
}

func (r *fakeRecorder) Record(_ context.Context, e Entry) error {
	if r.err != nil {
		return r.err
	}
	r.entries = append(r.entries, e)
	return nil
}

func TestEntryConstructionExtractsAdminFromContext(t *testing.T) {
	adminID := uuid.New()
	ctx := auth.NewContext(context.Background(), &auth.Auth{
		UserID: adminID,
		Access: auth.AccessAdmin,
	})
	entry := NewEntry(ctx, ActionSeasonCreate, "season", "s-1", map[string]any{"name": "2027"})
	if entry.AdminID == nil || *entry.AdminID != adminID {
		t.Fatalf("应从上下文提取管理员 ID，实际=%v", entry.AdminID)
	}
	if entry.Action != ActionSeasonCreate || entry.TargetType != "season" || entry.TargetID != "s-1" {
		t.Fatalf("条目字段异常: %+v", entry)
	}
	if AdminID(context.Background()) != nil {
		t.Fatal("无认证上下文应返回 nil 管理员")
	}
}

func TestRecordNilRecorderAndContextFill(t *testing.T) {
	if err := Record(context.Background(), nil, Entry{Action: ActionSeasonCreate}); err != nil {
		t.Fatalf("nil Recorder 应安全返回: %v", err)
	}
	Emit(context.Background(), nil, Entry{Action: ActionSeasonCreate})

	adminID := uuid.New()
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: adminID, Access: auth.AccessSuperAdmin})
	rec := &fakeRecorder{}
	entry := Entry{Action: ActionAdminLogin, TargetType: "admin", TargetID: adminID.String()}
	if err := Record(ctx, rec, entry); err != nil {
		t.Fatalf("记录失败: %v", err)
	}
	if len(rec.entries) != 1 {
		t.Fatalf("应记录 1 条，实际=%d", len(rec.entries))
	}
	got := rec.entries[0]
	if got.AdminID == nil || *got.AdminID != adminID {
		t.Fatalf("Recorder 调用前应补齐上下文管理员: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("应补齐 CreatedAt")
	}
}

func TestRecordExplicitAdminAndErrorPropagation(t *testing.T) {
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: uuid.New(), Access: auth.AccessAdmin})
	explicit := uuid.New()
	rec := &fakeRecorder{}
	if err := Record(ctx, rec, Entry{AdminID: &explicit, Action: ActionSeasonDelete}); err != nil {
		t.Fatal(err)
	}
	if len(rec.entries) != 1 || rec.entries[0].AdminID == nil || *rec.entries[0].AdminID != explicit {
		t.Fatalf("显式 AdminID 不应被上下文覆盖: %+v", rec.entries)
	}
	// 空 action 返回错误
	if err := Record(context.Background(), rec, Entry{}); err == nil {
		t.Fatal("空 action 应返回错误")
	}
	// Emit 忽略 Recorder 错误
	bad := &fakeRecorder{err: errors.New("db down")}
	Emit(context.Background(), bad, Entry{Action: ActionSeasonCreate})
}

func TestEncodeDetailJSONAndMask(t *testing.T) {
	created := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	detail := Change(
		map[string]any{"name": "旧名称", "status": "upcoming"},
		map[string]any{
			"name":              "新名称 13812345678",
			"contact_phone":     "13812345678",
			"id_card":           "11010119900101123X",
			"password":          "secret123",
			"token":             "abcdef",
			"token_regenerated": true,
			"note":              "证件号 110101199001011234 需核对",
			"order_no":          "2026010112345612345678",
			"at":                created,
		},
	)
	encoded, err := EncodeDetail(detail)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(encoded), &parsed); err != nil {
		t.Fatalf("detail 不是合法 JSON: %v (%s)", err, encoded)
	}
	after := parsed["after"].(map[string]any)
	if after["name"] != "新名称 138****5678" {
		t.Fatalf("自由文本手机号未脱敏: %v", after["name"])
	}
	if after["contact_phone"] != "138****5678" {
		t.Fatalf("手机号字段未脱敏: %v", after["contact_phone"])
	}
	if after["id_card"] != "***" || after["password"] != "***" || after["token"] != "***" {
		t.Fatalf("敏感字段未屏蔽: %v", after)
	}
	if after["token_regenerated"] != true {
		t.Fatalf("布尔标记应保留: %v", after["token_regenerated"])
	}
	if after["note"] != "证件号 110***********1234 需核对" {
		t.Fatalf("自由文本证件号未脱敏: %v", after["note"])
	}
	if after["order_no"] != "2026010112345612345678" {
		t.Fatalf("长订单号不应被误伤: %v", after["order_no"])
	}
	before := parsed["before"].(map[string]any)
	if before["name"] != "旧名称" {
		t.Fatalf("before 内容异常: %v", before)
	}
	if encodedEmpty, err := EncodeDetail(nil); err != nil || encodedEmpty != "" {
		t.Fatalf("nil detail 应返回空串: %q %v", encodedEmpty, err)
	}
	if _, err := EncodeDetail(make(chan int)); err == nil {
		t.Fatal("不可序列化 detail 应返回错误")
	}
}
