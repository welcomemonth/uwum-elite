package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
)

// TestMiniappPublicConversions 验证公开 DTO 转换字段完整且不包含管理端内部字段。
func TestMiniappPublicConversions(t *testing.T) {
	now := time.Now().UTC()
	eventID := uuid.New()
	seasonID := uuid.New()
	groupID := uuid.New()
	ev := &eventbiz.Event{
		ID: eventID, SeasonID: seasonID, Name: "2027 上海甲级赛", Level: eventbiz.EventLevelGradeA,
		City: "上海", Venue: "舞蹈中心", Fee: 98000, CoverPath: "events/1/cover.jpg",
		EventDate: &now,
		Timeline: eventbiz.EventTimeline{
			RegStartAt: &now, RegEndAt: &now, LotteryAt: &now, MaterialCheckAt: &now, StartAt: &now,
		},
		Status:     eventbiz.EventStatusRegistering,
		ScoreRules: "internal", PrizeRules: "internal", ExcludeFromPrize: true,
		RefundPolicy: "退费政策", WorkDurationLimit: "≤3 分钟", ProcessDesc: "流程", HonorDesc: "荣誉",
	}

	summary := convertPublicEventSummary(&miniappbiz.EventSummary{
		Event: ev, SeasonName: "2027 赛季", DisplayStatus: miniappbiz.DisplayStatusRegistering,
		CoverURL: "/static/events/1/cover.jpg", RegisteredByMe: true,
		GroupSummary: []*miniappbiz.GroupSummary{
			{Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical, Registered: 37, Quota: 40, Remaining: 3},
		},
	})
	if summary == nil || summary.Id != eventID.String() || summary.SeasonName != "2027 赛季" {
		t.Fatalf("赛事摘要转换异常: %+v", summary)
	}
	if summary.Fee != 98000 || summary.CoverUrl != "/static/events/1/cover.jpg" || !summary.RegisteredByMe {
		t.Fatalf("赛事摘要公开字段异常: %+v", summary)
	}
	if summary.Status != miniappbiz.DisplayStatusRegistering || len(summary.GroupSummary) != 1 {
		t.Fatalf("赛事摘要状态/组别异常: %+v", summary)
	}
	if g := summary.GroupSummary[0]; g.Registered != 37 || g.Remaining != 3 || g.Quota != 40 {
		t.Fatalf("组别摘要转换异常: %+v", g)
	}

	detail := convertPublicEventDetail(&miniappbiz.EventDetail{
		Event: ev, SeasonName: "2027 赛季", DisplayStatus: miniappbiz.DisplayStatusRegistering,
		CoverURL: "/static/events/1/cover.jpg", RegisteredByMe: true,
		Groups: []*eventbiz.EventGroup{
			{
				ID: groupID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
				BirthYearFrom: 2016, BirthYearTo: 2018, Quota: 40, Taken: 37, Enabled: true,
			},
		},
	})
	if detail == nil || detail.Timeline == nil || detail.Timeline.RegStartAt == nil || detail.Timeline.StartAt == nil {
		t.Fatalf("赛事详情时间线转换异常: %+v", detail)
	}
	if detail.Fee != 98000 || detail.RefundPolicy != "退费政策" || detail.WorkDurationLimit != "≤3 分钟" ||
		detail.ProcessDesc != "流程" || detail.HonorDesc != "荣誉" {
		t.Fatalf("赛事详情公开文案转换异常: %+v", detail)
	}
	if len(detail.Groups) != 1 {
		t.Fatalf("赛事详情组别数量异常: %+v", detail.Groups)
	}
	g := detail.Groups[0]
	if g.GroupId != groupID.String() || g.Registered != 37 || g.Remaining != 3 || !g.Enabled ||
		g.BirthYearFrom != 2016 || g.BirthYearTo != 2018 {
		t.Fatalf("赛事详情组别转换异常: %+v", g)
	}

	options := convertConfigOptions([]miniappbiz.Option{{Value: "U11", Label: "U11（2016-2018）"}})
	if len(options) != 1 || options[0].Value != "U11" || options[0].Label != "U11（2016-2018）" {
		t.Fatalf("配置选项转换异常: %+v", options)
	}
}
