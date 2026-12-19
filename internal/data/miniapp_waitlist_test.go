package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
)

func waitlistCreateInput(userID, eventID, groupID uuid.UUID, playerID *uuid.UUID, requestID *string, name, phone string) *miniappbiz.WaitlistCreateInput {
	return &miniappbiz.WaitlistCreateInput{
		Waitlist: &waitbiz.Waitlist{
			EventID: eventID, GroupID: groupID, UserID: &userID, PlayerID: playerID,
			DanceType: eventbiz.DanceTypeClassical, Name: name, Phone: phone,
			Status: waitbiz.StatusWaiting, RequestID: requestID,
		},
	}
}

func TestMiniappWaitlistRepo_CreateUniqueAndIdempotent(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappWaitlistRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	userID := newTestMiniappUser(t, d, "13800138000")
	otherUser := newTestMiniappUser(t, d, "13900139000")
	player := newTestPlayer(t, d, "pwl00001")
	player2 := newTestPlayer(t, d, "pwl00002")

	req1 := "req-waitlist-1"
	created, err := repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, &player, &req1, "张小雨", "13800138000"))
	if err != nil {
		t.Fatalf("创建候补失败: %v", err)
	}
	if created.ID == uuid.Nil || created.PositionNo != 1 || created.Status != waitbiz.StatusWaiting ||
		created.UserID == nil || *created.UserID != userID || created.PlayerID == nil || *created.PlayerID != player ||
		created.Phone != "13800138000" || created.DanceType != eventbiz.DanceTypeClassical ||
		created.RequestID == nil || *created.RequestID != req1 {
		t.Fatalf("候补落库字段异常: %+v", created)
	}
	po, err := d.db.Waitlist.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("读取候补失败: %v", err)
	}
	if po.UserID == nil || *po.UserID != userID || po.PlayerID == nil || *po.PlayerID != player ||
		po.Phone != "13800138000" || po.PositionNo != 1 || po.Status != string(waitbiz.StatusWaiting) ||
		po.RequestID == nil || *po.RequestID != req1 {
		t.Fatalf("数据库候补字段异常: %+v", po)
	}

	// 同用户同 request_id 幂等返回已有候补，不新增记录
	dupReq, err := repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, &player, &req1, "张小雨", "13800138000"))
	if err != nil {
		t.Fatalf("同 request_id 重复提交失败: %v", err)
	}
	if dupReq.ID != created.ID {
		t.Fatalf("同 request_id 应返回同一候补: first=%s dup=%s", created.ID, dupReq.ID)
	}
	if cnt, _ := d.db.Waitlist.Query().Count(ctx); cnt != 1 {
		t.Fatalf("幂等重复不应新增候补，count=%d", cnt)
	}
	// 不同用户可复用同一 request_id（按 user_id 隔离）
	otherCreated, err := repo.CreateWaitlist(ctx, waitlistCreateInput(otherUser, eventID, groupID, &player2, &req1, "李四", "13900139000"))
	if err != nil || otherCreated.ID == created.ID {
		t.Fatalf("不同用户同 request_id 应创建新候补: res=%+v err=%v", otherCreated, err)
	}
	if otherCreated.PositionNo != 2 {
		t.Fatalf("队列序号应递增为 2，实际=%d", otherCreated.PositionNo)
	}

	// 同赛事/组别/选手重复 waiting 候补应被拒绝
	reqDup := "req-waitlist-dup"
	_, err = repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, &player, &reqDup, "张小雨", "13800138000"))
	if err != waitbiz.ErrWaitlistAlreadyExists {
		t.Fatalf("重复 waiting 候补应返回 ErrWaitlistAlreadyExists，实际=%v", err)
	}
	// 数据库部分唯一索引兜底：直接插入同单元 waiting 记录触发约束错误
	_, err = d.db.Waitlist.Create().
		SetEventID(eventID).SetGroupID(groupID).SetPlayerID(player).
		SetDanceType(eventbiz.DanceTypeClassical).SetName("直插").SetPhone("13800138000").
		SetStatus(string(waitbiz.StatusWaiting)).SetPositionNo(99).Save(ctx)
	if !ent.IsConstraintError(err) {
		t.Fatalf("数据库部分唯一索引应拦截重复 waiting，实际 err=%v", err)
	}

	// 取消（given_up）后释放防重，可重新排队且序号继续递增
	now := time.Now().UTC()
	created.Status = waitbiz.StatusGivenUp
	created.HandledAt = &now
	if _, err := repo.UpdateWaitlist(ctx, created); err != nil {
		t.Fatalf("更新候补状态失败: %v", err)
	}
	reqNew := "req-waitlist-new"
	recreated, err := repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, &player, &reqNew, "张小雨", "13800138000"))
	if err != nil {
		t.Fatalf("取消后重新候补失败: %v", err)
	}
	if recreated.PositionNo != 3 {
		t.Fatalf("waiting/notified 最大序号为 2，新候补应为 3，实际=%d", recreated.PositionNo)
	}
	// 无证件号候补不做重复判断（player_id 为空）
	noID1, err := repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, nil, nil, "无证件", "13800138000"))
	if err != nil {
		t.Fatalf("无证件候补失败: %v", err)
	}
	noID2, err := repo.CreateWaitlist(ctx, waitlistCreateInput(userID, eventID, groupID, nil, nil, "无证件", "13800138000"))
	if err != nil || noID2.ID == noID1.ID {
		t.Fatalf("无证件候补不应防重: first=%v second=%v err=%v", noID1, noID2, err)
	}
}

func TestMiniappWaitlistRepo_ListByUserPermissionAndPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappWaitlistRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 10)
	user1 := newTestMiniappUser(t, d, "13800138000")
	user2 := newTestMiniappUser(t, d, "13900139000")

	ids := make([]uuid.UUID, 0, 3)
	for i := 0; i < 3; i++ {
		req := "req-page-" + string(rune('a'+i))
		w, err := repo.CreateWaitlist(ctx, waitlistCreateInput(user1, eventID, groupID, nil, &req, "用户一", "13800138000"))
		if err != nil {
			t.Fatalf("创建用户1候补失败: %v", err)
		}
		ids = append(ids, w.ID)
	}
	other, err := repo.CreateWaitlist(ctx, waitlistCreateInput(user2, eventID, groupID, nil, nil, "用户二", "13900139000"))
	if err != nil {
		t.Fatalf("创建用户2候补失败: %v", err)
	}

	page1, total, err := repo.ListByUser(ctx, user1, 0, 2)
	if err != nil {
		t.Fatalf("分页查询失败: %v", err)
	}
	if total != 3 || len(page1) != 2 {
		t.Fatalf("第一页应返回 total=3 len=2，实际 total=%d len=%d", total, len(page1))
	}
	for _, w := range page1 {
		if w.UserID == nil || *w.UserID != user1 {
			t.Fatalf("权限过滤失效，返回了非本人候补: %+v", w)
		}
	}
	page2, total2, err := repo.ListByUser(ctx, user1, 2, 2)
	if err != nil {
		t.Fatalf("第二页查询失败: %v", err)
	}
	if total2 != 3 || len(page2) != 1 {
		t.Fatalf("第二页应返回 total=3 len=1，实际 total=%d len=%d", total2, len(page2))
	}
	seen := map[uuid.UUID]bool{}
	for _, w := range append(page1, page2...) {
		seen[w.ID] = true
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("分页结果缺少候补 %s", id)
		}
	}
	otherList, otherTotal, err := repo.ListByUser(ctx, user2, 0, 10)
	if err != nil || otherTotal != 1 || len(otherList) != 1 || otherList[0].ID != other.ID {
		t.Fatalf("用户2候补列表异常: list=%+v total=%d err=%v", otherList, otherTotal, err)
	}
	// 不同用户互不可见
	for _, w := range otherList {
		if w.UserID == nil || *w.UserID != user2 {
			t.Fatalf("用户2返回了非本人记录: %+v", w)
		}
	}
}
