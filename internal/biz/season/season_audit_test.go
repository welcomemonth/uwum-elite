package season

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type fakeAuditRecorder struct {
	entries []audit.Entry
}

func (r *fakeAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

func TestSeasonUsecase_RecordsAuditEntries(t *testing.T) {
	repo := newFakeSeasonRepo()
	rec := &fakeAuditRecorder{}
	uc := NewSeasonUsecase(repo, rec)
	adminID := uuid.New()
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: adminID, Access: auth.AccessAdmin})

	created, err := uc.CreateSeason(ctx, &Season{Name: "2027 赛季"})
	if err != nil {
		t.Fatalf("创建赛季失败: %v", err)
	}
	if _, err := uc.UpdateSeason(ctx, &Season{ID: created.ID, Name: "2027 新赛季"}); err != nil {
		t.Fatalf("更新赛季失败: %v", err)
	}
	if err := uc.DeleteSeason(ctx, created.ID); err != nil {
		t.Fatalf("删除赛季失败: %v", err)
	}
	if len(rec.entries) != 3 {
		t.Fatalf("应记录 3 条审计，实际=%d", len(rec.entries))
	}
	wantActions := []string{audit.ActionSeasonCreate, audit.ActionSeasonUpdate, audit.ActionSeasonDelete}
	for i, entry := range rec.entries {
		if entry.Action != wantActions[i] {
			t.Fatalf("第 %d 条 action 异常: %s", i, entry.Action)
		}
		if entry.TargetType != "season" || entry.TargetID != created.ID.String() {
			t.Fatalf("第 %d 条目标异常: %+v", i, entry)
		}
		if entry.AdminID == nil || *entry.AdminID != adminID {
			t.Fatalf("第 %d 条应取上下文管理员: %+v", i, entry.AdminID)
		}
		if entry.Detail == nil {
			t.Fatalf("第 %d 条 detail 不应为空", i)
		}
	}
	updateDetail, err := audit.EncodeDetail(rec.entries[1].Detail)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(updateDetail, `"before"`) || !contains(updateDetail, `"after"`) ||
		!contains(updateDetail, "2027 新赛季") {
		t.Fatalf("更新审计应含前后值: %s", updateDetail)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
