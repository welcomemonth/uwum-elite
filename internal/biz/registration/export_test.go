package registration

import (
	"context"
	"testing"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

type fakeRegistrationExportRepo struct {
	rows          []*RegistrationExportRow
	calls         int
	gotEventID    uuid.UUID
	gotIncludeCan bool
}

func (r *fakeRegistrationExportRepo) ListRegistrationExports(_ context.Context, eventID uuid.UUID, includeCanceled bool) ([]*RegistrationExportRow, error) {
	r.calls++
	r.gotEventID = eventID
	r.gotIncludeCan = includeCanceled
	return r.rows, nil
}

func TestRegistrationExportUsecase_ValidatesEventAndPassesParams(t *testing.T) {
	ctx := context.Background()
	eventID := uuid.New()
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {ID: eventID, Name: "2027 导出测试赛"},
	}}
	repo := &fakeRegistrationExportRepo{rows: []*RegistrationExportRow{
		{PlayerName: "张小雨", Completed: 6, Total: 8, MissingItems: []string{"express_address", "special_req"}},
	}}
	uc := NewRegistrationExportUsecase(repo, events)

	rows, err := uc.ExportRegistrations(ctx, eventID, true)
	if err != nil {
		t.Fatalf("导出查询失败: %v", err)
	}
	if repo.calls != 1 || repo.gotEventID != eventID || !repo.gotIncludeCan {
		t.Fatalf("参数未透传: calls=%d event=%v includeCanceled=%v", repo.calls, repo.gotEventID, repo.gotIncludeCan)
	}
	if len(rows) != 1 || rows[0].PlayerName != "张小雨" {
		t.Fatalf("导出结果异常: %+v", rows)
	}

	// 赛事不存在时直接返回领域错误且不查询仓储
	missing := uuid.New()
	if _, err := uc.ExportRegistrations(ctx, missing, false); err != eventbiz.ErrEventNotFound {
		t.Fatalf("赛事不存在应返回 ErrEventNotFound，实际=%v", err)
	}
	if repo.calls != 1 {
		t.Fatalf("赛事不存在不应查询导出仓储，calls=%d", repo.calls)
	}
}
