package waitlist

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

func TestListWaitlistExports_EnrichAndMaskIDCard(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	notifiedAt := now.Add(time.Minute)
	handledAt := now.Add(2 * time.Minute)
	hash := "9f2c0c8d1f4e5a6b7c8d9e0f1a2b3c4d"
	f.players.items[f.player1].IDCardHash = &hash
	inst := "小天鹅舞蹈"

	w1 := &Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.groupID, PlayerID: &f.player1,
		Name: "张三", Institution: &inst, Phone: "13800000001", Status: StatusNotified,
		PositionNo: 1, DanceType: eventbiz.DanceTypeClassical,
		NotifiedAt: &notifiedAt, CreatedAt: now,
	}
	w2 := &Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.groupID,
		Name: "无证件", Phone: "13800000002", Status: StatusRemoved,
		PositionNo: 2, DanceType: eventbiz.DanceTypeFolk,
		HandledAt: &handledAt, CreatedAt: now,
	}
	f.waits.items[w1.ID] = w1
	f.waits.items[w2.ID] = w2

	rows, err := f.uc.ListWaitlistExports(ctx, biz.ListUnlimited())
	if err != nil {
		t.Fatalf("候补导出查询失败: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("导出条数异常: %d", len(rows))
	}
	byPos := map[int]*WaitlistExportRow{}
	for _, r := range rows {
		byPos[r.PositionNo] = r
	}
	r1 := byPos[1]
	if r1 == nil || r1.Name != "张三" || r1.EventName != "赛事" || r1.Level != eventbiz.LevelU11 ||
		r1.DanceType != eventbiz.DanceTypeClassical || r1.Status != StatusNotified {
		t.Fatalf("候补导出聚合字段异常: %+v", r1)
	}
	if r1.IDCardMasked != mask.IDCardRegisteredMask {
		t.Fatalf("有证件号哈希应返回全掩码占位，实际=%q", r1.IDCardMasked)
	}
	if r1.Institution == nil || *r1.Institution != inst || r1.NotifiedAt == nil || r1.HandledAt != nil {
		t.Fatalf("候补导出可空字段异常: %+v", r1)
	}
	r2 := byPos[2]
	if r2 == nil || r2.IDCardMasked != "" || r2.EventName != "赛事" || r2.Level != eventbiz.LevelU11 {
		t.Fatalf("无证件候补导出异常: %+v", r2)
	}
	if r2.HandledAt == nil || !r2.HandledAt.Equal(handledAt) {
		t.Fatalf("处理时间未带出: %+v", r2)
	}

	// 选手不存在时降级为空掩码而不中断整份导出
	f2 := newFixture(eventbiz.EventStatusRegistering)
	delete(f2.players.items, f2.player2)
	w := &Waitlist{
		ID: uuid.New(), EventID: f2.eventID, GroupID: f2.groupID, PlayerID: &f2.player2,
		Name: "异常选手", Phone: "13800000003", Status: StatusWaiting,
		PositionNo: 1, DanceType: eventbiz.DanceTypeClassical, CreatedAt: now,
	}
	f2.waits.items[w.ID] = w
	rows, err = f2.uc.ListWaitlistExports(ctx, biz.ListUnlimited())
	if err != nil {
		t.Fatalf("选手缺失不应导致导出失败: %v", err)
	}
	if len(rows) != 1 || rows[0].IDCardMasked != "" {
		t.Fatalf("选手缺失应降级为空掩码: %+v", rows)
	}
}
