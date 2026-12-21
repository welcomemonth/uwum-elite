package data

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
)

func lotSessionBase(name, token string, groups []*lotbiz.LotteryGroup, entries []*lotbiz.LotteryEntry) *lotbiz.LotterySession {
	return &lotbiz.LotterySession{
		LinkToken:           token,
		EventName:           name,
		Source:              lotbiz.SourceExcel,
		RemindBeforeMinutes: 120,
		Groups:              groups,
		Entries:             entries,
	}
}

func lotGroup(genre, age, letter string, size int) *lotbiz.LotteryGroup {
	return &lotbiz.LotteryGroup{Genre: genre, AgeGroup: age, Letter: letter, Size: size}
}

func lotEntry(playerID uuid.UUID, genre, age, name string) *lotbiz.LotteryEntry {
	return &lotbiz.LotteryEntry{PlayerID: playerID, Genre: genre, AgeGroup: age, NameSnapshot: name}
}

func TestLotteryRepo_CreateSessionCreatesLinkAndCascades(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90001")
	p2 := newTestPlayer(t, d, "no90002")
	token := "lotterytoken00000001"

	created, err := repo.CreateSession(ctx, lotSessionBase("独立抽签", token,
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)},
		[]*lotbiz.LotteryEntry{
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三"),
			lotEntry(p2, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "李四"),
		}))
	if err != nil {
		t.Fatalf("创建抽签会话失败: %v", err)
	}
	if created.ID == uuid.Nil || created.LinkID == uuid.Nil || created.LinkToken != token {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if len(created.Groups) != 1 || len(created.Entries) != 2 {
		t.Fatalf("分组/条目数量异常: %d/%d", len(created.Groups), len(created.Entries))
	}
	// public_links 同步创建
	link, err := NewPublicLinkRepo(d).FindByID(ctx, created.LinkID)
	if err != nil {
		t.Fatalf("关联 public_link 未创建: %v", err)
	}
	if link.Token != token || link.Kind != linkbiz.KindLottery || link.AuthPolicy != linkbiz.AuthPolicyWechatOAuth || link.Status != linkbiz.StatusActive {
		t.Fatalf("关联 public_link 内容异常: %+v", link)
	}

	// 读取：带分组/条目与 link token
	got, err := repo.FindSessionByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("查询会话失败: %v", err)
	}
	if got.LinkToken != token || len(got.Groups) != 1 || len(got.Entries) != 2 {
		t.Fatalf("查询结果异常: %+v", got)
	}

	// token 冲突：映射为 publiclink.ErrPublicLinkTokenConflict 且不残留会话
	p3 := newTestPlayer(t, d, "no90003")
	_, err = repo.CreateSession(ctx, lotSessionBase("冲突", token,
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)},
		[]*lotbiz.LotteryEntry{lotEntry(p3, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "王五")}))
	if err != linkbiz.ErrPublicLinkTokenConflict {
		t.Fatalf("token 冲突应返回 ErrPublicLinkTokenConflict，实际=%v", err)
	}
	if n, _ := d.db.LotterySession.Query().Count(ctx); n != 1 {
		t.Fatalf("冲突后不应残留会话，实际=%d", n)
	}

	// 条目唯一冲突（同选手同舞种）→ ErrLotteryEntryDuplicate，且整体回滚
	token2 := "lotterytoken00000002"
	_, err = repo.CreateSession(ctx, lotSessionBase("重复条目", token2,
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)},
		[]*lotbiz.LotteryEntry{
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三"),
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三重复"),
		}))
	if err != lotbiz.ErrLotteryEntryDuplicate {
		t.Fatalf("重复条目应返回 ErrLotteryEntryDuplicate，实际=%v", err)
	}
	if n, _ := d.db.LotterySession.Query().Count(ctx); n != 1 {
		t.Fatalf("冲突后不应残留会话，实际=%d", n)
	}
	if _, err := NewPublicLinkRepo(d).FindByToken(ctx, token2); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("冲突后不应残留 public_link，实际=%v", err)
	}

	// 更新设置：仅更新设置字段，不可变字段不被改写
	now := time.Now().UTC()
	venue := "新场馆"
	upd, err := repo.UpdateSession(ctx, &lotbiz.LotterySession{
		ID:                  created.ID,
		LinkID:              uuid.New(),
		EventName:           "被篡改",
		Source:              lotbiz.SourceEvent,
		RemindBeforeMinutes: 60,
		StartAt:             &now,
		CompetitionVenue:    &venue,
	})
	if err != nil {
		t.Fatalf("更新会话失败: %v", err)
	}
	if upd.RemindBeforeMinutes != 60 || upd.CompetitionVenue == nil || *upd.CompetitionVenue != venue || upd.StartAt == nil {
		t.Fatalf("设置未更新: %+v", upd)
	}
	if upd.LinkID != created.LinkID || upd.EventName != "独立抽签" || upd.Source != lotbiz.SourceExcel {
		t.Fatalf("不可变字段被改写: %+v", upd)
	}

	// 删除会话：级联删除分组/条目与关联 public_link
	if err := repo.DeleteSession(ctx, created.ID); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
	if _, err := repo.FindSessionByID(ctx, created.ID); err != lotbiz.ErrLotterySessionNotFound {
		t.Fatalf("删除后应不存在，实际=%v", err)
	}
	if n, _ := d.db.LotteryGroup.Query().Count(ctx); n != 0 {
		t.Fatalf("分组应级联删除，剩余=%d", n)
	}
	if n, _ := d.db.LotteryEntry.Query().Count(ctx); n != 0 {
		t.Fatalf("条目应级联删除，剩余=%d", n)
	}
	if _, err := NewPublicLinkRepo(d).FindByID(ctx, created.LinkID); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("关联 public_link 应删除，实际=%v", err)
	}
}

func TestLotteryRepo_DrawEntry(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90011")
	p2 := newTestPlayer(t, d, "no90012")
	p3 := newTestPlayer(t, d, "no90013")
	p4 := newTestPlayer(t, d, "no90014")

	created, err := repo.CreateSession(ctx, lotSessionBase("抽签", "lotterytoken00000011",
		[]*lotbiz.LotteryGroup{
			lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 2),
			lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "B", 1),
		},
		[]*lotbiz.LotteryEntry{
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三"),
			lotEntry(p2, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "李四"),
			lotEntry(p3, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "王五"),
			lotEntry(p4, eventbiz.DanceTypeFolk, eventbiz.LevelU11, "赵六"),
		}))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*lotbiz.LotteryEntry{}
	for _, e := range created.Entries {
		byName[e.NameSnapshot] = e
	}
	now := time.Now().UTC()
	userID := uuid.New()
	letterA := "A"
	letterB := "B"
	letterZ := "Z"

	// 手动抽 A 组第 1 人
	got, err := repo.DrawEntry(ctx, created.ID, byName["张三"].ID, &letterA, &userID, nil, now)
	if err != nil {
		t.Fatalf("手动抽签失败: %v", err)
	}
	if got.GroupLetter == nil || *got.GroupLetter != "A" || got.SlotNo == nil || *got.SlotNo < 1 || *got.SlotNo > 2 ||
		got.DrawnAt == nil || got.AutoDrawn || got.DrawnByUserID == nil || *got.DrawnByUserID != userID {
		t.Fatalf("抽签结果异常: %+v", got)
	}
	firstSlot := *got.SlotNo

	// A 组第 2 人
	second, err := repo.DrawEntry(ctx, created.ID, byName["李四"].ID, &letterA, nil, nil, now)
	if err != nil {
		t.Fatalf("第二人抽签失败: %v", err)
	}
	if second.SlotNo == nil || *second.SlotNo == firstSlot || *second.SlotNo < 1 || *second.SlotNo > 2 {
		t.Fatalf("第二人槽位异常: %v (first=%d)", second.SlotNo, firstSlot)
	}

	// A 组已满
	_, err = repo.DrawEntry(ctx, created.ID, byName["王五"].ID, &letterA, nil, nil, now)
	if err != lotbiz.ErrLotteryNoSlot {
		t.Fatalf("组满应返回 ErrLotteryNoSlot，实际=%v", err)
	}
	// 重复抽签
	_, err = repo.DrawEntry(ctx, created.ID, byName["张三"].ID, &letterA, nil, nil, now)
	if err != lotbiz.ErrLotteryEntryAlreadyDrawn {
		t.Fatalf("重复抽签应返回 ErrLotteryEntryAlreadyDrawn，实际=%v", err)
	}
	// 指定不存在的字母组
	_, err = repo.DrawEntry(ctx, created.ID, byName["王五"].ID, &letterZ, nil, nil, now)
	if err != lotbiz.ErrLotteryGroupNotFound {
		t.Fatalf("不存在字母组应返回 ErrLotteryGroupNotFound，实际=%v", err)
	}
	// 无对应分组（folk 没有组）
	_, err = repo.DrawEntry(ctx, created.ID, byName["赵六"].ID, nil, nil, nil, now)
	if err != lotbiz.ErrLotteryNoSlot {
		t.Fatalf("无可用分组应返回 ErrLotteryNoSlot，实际=%v", err)
	}
	// 王五改抽 B 组
	third, err := repo.DrawEntry(ctx, created.ID, byName["王五"].ID, &letterB, nil, nil, now)
	if err != nil {
		t.Fatalf("B 组抽签失败: %v", err)
	}
	if third.GroupLetter == nil || *third.GroupLetter != "B" || third.SlotNo == nil || *third.SlotNo != 1 {
		t.Fatalf("B 组抽签结果异常: %+v", third)
	}

	// 会话不存在/条目不存在
	_, err = repo.DrawEntry(ctx, uuid.New(), byName["张三"].ID, &letterA, nil, nil, now)
	if err != lotbiz.ErrLotterySessionNotFound {
		t.Fatalf("会话不存在应返回 ErrLotterySessionNotFound，实际=%v", err)
	}
	_, err = repo.DrawEntry(ctx, created.ID, uuid.New(), &letterA, nil, nil, now)
	if err != lotbiz.ErrLotteryEntryNotFound {
		t.Fatalf("条目不存在应返回 ErrLotteryEntryNotFound，实际=%v", err)
	}
}

func TestLotteryRepo_AutoDrawAndRollback(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90021")
	p2 := newTestPlayer(t, d, "no90022")
	now := time.Now().UTC()

	// 容量足够：自动分配两条
	s1, err := repo.CreateSession(ctx, lotSessionBase("自动抽签", "lotterytoken00000021",
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 2)},
		[]*lotbiz.LotteryEntry{
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三"),
			lotEntry(p2, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "李四"),
		}))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := repo.AutoDraw(ctx, s1.ID, now)
	if err != nil {
		t.Fatalf("自动分配失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("应返回 2 条条目，实际=%d", len(entries))
	}
	slots := make([]int, 0, 2)
	for _, e := range entries {
		if e.SlotNo == nil || e.GroupLetter == nil || *e.GroupLetter != "A" || e.DrawnAt == nil || !e.AutoDrawn {
			t.Fatalf("自动分配结果异常: %+v", e)
		}
		slots = append(slots, *e.SlotNo)
	}
	sort.Ints(slots)
	if slots[0] != 1 || slots[1] != 2 {
		t.Fatalf("槽位应覆盖 1、2，实际=%v", slots)
	}

	// 容量不足：整笔回滚，所有条目保持未抽状态
	s2, err := repo.CreateSession(ctx, lotSessionBase("容量不足", "lotterytoken00000022",
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 1)},
		[]*lotbiz.LotteryEntry{
			lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三"),
			lotEntry(p2, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "李四"),
		}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.AutoDraw(ctx, s2.ID, now)
	if err != lotbiz.ErrLotteryNoSlot {
		t.Fatalf("容量不足应返回 ErrLotteryNoSlot，实际=%v", err)
	}
	got2, _ := repo.FindSessionByID(ctx, s2.ID)
	for _, e := range got2.Entries {
		if e.SlotNo != nil || e.GroupLetter != nil {
			t.Fatalf("容量不足回滚后条目不应分配槽位: %+v", e)
		}
	}
}

func TestLotteryRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90031")
	for i, token := range []string{"lotterytoken00000031", "lotterytoken00000032", "lotterytoken00000033"} {
		if _, err := repo.CreateSession(ctx, lotSessionBase("抽签"+string(rune('A'+i)), token,
			[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)},
			[]*lotbiz.LotteryEntry{lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三")})); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListSessions(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	if len(list[0].Groups) != 1 || len(list[0].Entries) != 1 {
		t.Fatalf("列表应带分组/条目: %+v", list[0])
	}
	if _, err := repo.FindSessionByID(ctx, uuid.New()); err != lotbiz.ErrLotterySessionNotFound {
		t.Fatalf("不存在应返回 ErrLotterySessionNotFound，实际=%v", err)
	}
}

func TestLotteryRepo_ListDueAutoDrawSessionsAndLinkStatus(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90101")
	p2 := newTestPlayer(t, d, "no90102")
	p3 := newTestPlayer(t, d, "no90103")
	p4 := newTestPlayer(t, d, "no90104")
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)

	groups := []*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)}
	// S1：已截止且未抽完（active 链接）-> 命中
	base1 := lotSessionBase("到期未抽完", "lotterytoken00000101", groups,
		[]*lotbiz.LotteryEntry{lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三")})
	base1.EndAt = &past
	s1, err := repo.CreateSession(ctx, base1)
	if err != nil {
		t.Fatal(err)
	}
	// S2：已截止但已全部抽完 -> 不命中
	base2 := lotSessionBase("到期已抽完", "lotterytoken00000102", groups,
		[]*lotbiz.LotteryEntry{lotEntry(p2, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "李四")})
	base2.EndAt = &past
	s2, err := repo.CreateSession(ctx, base2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AutoDraw(ctx, s2.ID, now); err != nil {
		t.Fatalf("准备已抽完会话失败: %v", err)
	}
	// S3：未到截止时间 -> 不命中
	base3 := lotSessionBase("未到期", "lotterytoken00000103", groups,
		[]*lotbiz.LotteryEntry{lotEntry(p3, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "王五")})
	base3.EndAt = &future
	if _, err := repo.CreateSession(ctx, base3); err != nil {
		t.Fatal(err)
	}
	// S4：已截止未抽完但链接已停用 -> 命中且 LinkStatus=disabled（由业务层跳过）
	base4 := lotSessionBase("停用链接", "lotterytoken00000104", groups,
		[]*lotbiz.LotteryEntry{lotEntry(p4, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "赵六")})
	base4.EndAt = &past
	s4, err := repo.CreateSession(ctx, base4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.PublicLink.UpdateOneID(s4.LinkID).SetStatus(linkbiz.StatusDisabled).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// S5：无 end_at -> 不命中
	base5 := lotSessionBase("无截止时间", "lotterytoken00000105", groups,
		[]*lotbiz.LotteryEntry{lotEntry(newTestPlayer(t, d, "no90105"), eventbiz.DanceTypeClassical, eventbiz.LevelU11, "钱七")})
	if _, err := repo.CreateSession(ctx, base5); err != nil {
		t.Fatal(err)
	}

	list, err := repo.ListDueAutoDrawSessions(ctx, now, 10)
	if err != nil {
		t.Fatalf("查询到期抽签会话失败: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("应仅返回 1 个 active 链接的到期未抽完会话，实际=%d: %+v", len(list), list)
	}
	if got := list[0]; got.ID != s1.ID || got.LinkStatus != linkbiz.StatusActive || got.LinkToken != "lotterytoken00000101" {
		t.Fatalf("S1 结果异常: %+v", got)
	}
	// FindSessionByID 也回填 LinkStatus
	full, err := repo.FindSessionByID(ctx, s4.ID)
	if err != nil || full.LinkStatus != linkbiz.StatusDisabled {
		t.Fatalf("FindSessionByID LinkStatus 异常: %+v err=%v", full, err)
	}
	// limit 生效（停用会话不占用配额）
	limited, err := repo.ListDueAutoDrawSessions(ctx, now, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != s1.ID {
		t.Fatalf("limit 应生效: len=%d err=%v", len(limited), err)
	}
}

func TestLotteryRepo_FindSessionByToken(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	p1 := newTestPlayer(t, d, "no90201")
	session, err := repo.CreateSession(ctx, lotSessionBase("H5 抽签", "lotterytoken00000201",
		[]*lotbiz.LotteryGroup{lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 5)},
		[]*lotbiz.LotteryEntry{lotEntry(p1, eventbiz.DanceTypeClassical, eventbiz.LevelU11, "张三")}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.FindSessionByToken(ctx, "lotterytoken00000201")
	if err != nil {
		t.Fatalf("FindSessionByToken 失败: %v", err)
	}
	if got.ID != session.ID || got.LinkStatus != linkbiz.StatusActive || len(got.Entries) != 1 {
		t.Fatalf("FindSessionByToken 结果异常: %+v", got)
	}
	if _, err := repo.FindSessionByToken(ctx, "NO-SUCH-TOKEN"); err != lotbiz.ErrLotterySessionNotFound {
		t.Fatalf("不存在 token 应返回 ErrLotterySessionNotFound，实际=%v", err)
	}
	if _, err := d.db.PublicLink.UpdateOneID(session.LinkID).SetStatus(linkbiz.StatusDisabled).Save(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = repo.FindSessionByToken(ctx, "lotterytoken00000201")
	if err != nil || got.LinkStatus != linkbiz.StatusDisabled {
		t.Fatalf("停用后应返回 LinkStatus=disabled: %+v err=%v", got, err)
	}
}

// TestLotteryHelpersRandomized 验证洗牌与候选抽选确实具备随机性。
func TestLotteryHelpersRandomized(t *testing.T) {
	// 洗牌：多次打乱 8 个元素，不应每次都等于原顺序
	identity := 0
	for round := 0; round < 50; round++ {
		entries := make([]*ent.LotteryEntry, 8)
		for i := range entries {
			entries[i] = &ent.LotteryEntry{ID: uuid.New()}
		}
		ordered := make([]*ent.LotteryEntry, len(entries))
		copy(ordered, entries)
		if err := shuffleLotEntries(entries); err != nil {
			t.Fatalf("洗牌失败: %v", err)
		}
		same := true
		for i := range entries {
			if entries[i].ID != ordered[i].ID {
				same = false
				break
			}
		}
		if same {
			identity++
		}
	}
	if identity == 50 {
		t.Fatalf("洗牌 50 次结果均未变化，随机性缺失")
	}

	// 候选抽选：两个候选组均应被选中，且槽位均来自对应分组
	picked := map[string]int{}
	for round := 0; round < 500; round++ {
		candidates := []lotSlotCandidate{
			{group: &ent.LotteryGroup{Letter: "A"}, free: []int{1, 2}},
			{group: &ent.LotteryGroup{Letter: "B"}, free: []int{3, 4}},
		}
		g, slot, err := pickRandomCandidate(candidates)
		if err != nil {
			t.Fatalf("候选抽选失败: %v", err)
		}
		if g.Letter == "A" && (slot != 1 && slot != 2) {
			t.Fatalf("A 组槽位越界: %d", slot)
		}
		if g.Letter == "B" && (slot != 3 && slot != 4) {
			t.Fatalf("B 组槽位越界: %d", slot)
		}
		picked[g.Letter]++
	}
	if picked["A"] == 0 || picked["B"] == 0 {
		t.Fatalf("500 次抽选未覆盖全部候选分组: %v", picked)
	}
}

// TestLotteryRepo_AutoDrawIsRandomized 验证自动分配不再按导入顺序依次落入 A1、A2、B1……
func TestLotteryRepo_AutoDrawIsRandomized(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()

	names := []string{"P0", "P1", "P2", "P3", "P4", "P5"}
	entriesTemplate := make([]*lotbiz.LotteryEntry, 0, len(names))
	for i, no := range []string{"no90301", "no90302", "no90303", "no90304", "no90305", "no90306"} {
		pid := newTestPlayer(t, d, no)
		entriesTemplate = append(entriesTemplate, lotEntry(pid, eventbiz.DanceTypeClassical, eventbiz.LevelU11, names[i]))
	}
	// 旧逻辑下按导入顺序的确定性结果
	seqGroups := []string{"A", "A", "A", "B", "B", "B"}
	seqSlots := []int{1, 2, 3, 1, 2, 3}

	sequentialRuns := 0
	const rounds = 8
	for round := 0; round < rounds; round++ {
		entries := make([]*lotbiz.LotteryEntry, len(entriesTemplate))
		for i, e := range entriesTemplate {
			copied := *e
			entries[i] = &copied
		}
		s, err := repo.CreateSession(ctx, lotSessionBase("随机自动分配",
			fmt.Sprintf("autodrawtoken%06d", round),
			[]*lotbiz.LotteryGroup{
				lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 3),
				lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "B", 3),
			},
			entries))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.AutoDraw(ctx, s.ID, now); err != nil {
			t.Fatalf("自动分配失败: %v", err)
		}
		got, err := repo.FindSessionByID(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]*lotbiz.LotteryEntry{}
		type slotKey struct {
			letter string
			slot   int
		}
		slotKeys := map[slotKey]bool{}
		for _, e := range got.Entries {
			if e.SlotNo == nil || e.GroupLetter == nil || !e.AutoDrawn {
				t.Fatalf("自动分配结果异常: %+v", e)
			}
			byName[e.NameSnapshot] = e
			key := slotKey{letter: *e.GroupLetter, slot: *e.SlotNo}
			if (key.letter != "A" && key.letter != "B") || key.slot < 1 || key.slot > 3 {
				t.Fatalf("槽位越界: %+v", key)
			}
			slotKeys[key] = true
		}
		if len(slotKeys) != len(names) {
			t.Fatalf("槽位出现重复或缺失: %v", slotKeys)
		}
		sequential := true
		for i, name := range names {
			e := byName[name]
			if *e.GroupLetter != seqGroups[i] || *e.SlotNo != seqSlots[i] {
				sequential = false
				break
			}
		}
		if sequential {
			sequentialRuns++
		}
	}
	if sequentialRuns == rounds {
		t.Fatalf("自动分配 %d 次均与导入顺序完全一致，随机性缺失", rounds)
	}
}

// TestLotteryRepo_DrawEntryRandomGroup 验证未指定组别时组别随机而非固定从 A 组填起。
func TestLotteryRepo_DrawEntryRandomGroup(t *testing.T) {
	d := newTestData(t)
	repo := NewLotterySessionRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()

	const entryCount = 16
	entries := make([]*lotbiz.LotteryEntry, 0, entryCount)
	for i := 0; i < entryCount; i++ {
		pid := newTestPlayer(t, d, fmt.Sprintf("no904%02d", i))
		entries = append(entries, lotEntry(pid, eventbiz.DanceTypeClassical, eventbiz.LevelU11, fmt.Sprintf("Q%02d", i)))
	}
	s, err := repo.CreateSession(ctx, lotSessionBase("随机分组抽签", "randgrouptoken0001",
		[]*lotbiz.LotteryGroup{
			lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "A", 8),
			lotGroup(eventbiz.DanceTypeClassical, eventbiz.LevelU11, "B", 8),
		},
		entries))
	if err != nil {
		t.Fatal(err)
	}
	// 按导入顺序逐个不指定组别抽签：旧逻辑会前 8 人全 A、后 8 人全 B
	groupCount := map[string]int{}
	slotKeys := map[[2]any]bool{}
	ordered := true
	for i, e := range s.Entries {
		got, err := repo.DrawEntry(ctx, s.ID, e.ID, nil, nil, nil, now)
		if err != nil {
			t.Fatalf("抽签失败: %v", err)
		}
		if got.GroupLetter == nil || got.SlotNo == nil {
			t.Fatalf("抽签结果缺分组或槽位: %+v", got)
		}
		letter := *got.GroupLetter
		if *got.SlotNo < 1 || *got.SlotNo > 8 {
			t.Fatalf("槽位越界: %s-%d", letter, *got.SlotNo)
		}
		want := "A"
		if i >= 8 {
			want = "B"
		}
		if letter != want {
			ordered = false
		}
		groupCount[letter]++
		slotKeys[[2]any{letter, *got.SlotNo}] = true
	}
	if len(slotKeys) != entryCount {
		t.Fatalf("槽位应互不重复，实际 %d 个", len(slotKeys))
	}
	if groupCount["A"] > 8 || groupCount["B"] > 8 {
		t.Fatalf("分组人数超出容量: %v", groupCount)
	}
	if ordered {
		t.Fatalf("未指定组别抽签结果仍按 A 满再 B 的顺序填充，随机性缺失")
	}
}
