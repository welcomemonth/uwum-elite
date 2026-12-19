package lottery

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

type captureLotteryRecorder struct {
	entries []audit.Entry
}

func (r *captureLotteryRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

type syncLogBuffer struct {
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) { return b.buf.Write(p) }
func (b *syncLogBuffer) String() string              { return b.buf.String() }

func captureDefaultSlog(t *testing.T) *syncLogBuffer {
	t.Helper()
	old := slog.Default()
	buf := &syncLogBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func addDueSession(f *fixture, name string, endAt time.Time, linkStatus string, groups []*LotteryGroup, entries []*LotteryEntry) *LotterySession {
	s := &LotterySession{
		LinkID: uuid.New(), LinkToken: "token-" + name, LinkStatus: linkStatus,
		EventName: name, Source: SourceExcel, EndAt: &endAt,
		RemindBeforeMinutes: 120, Groups: groups, Entries: entries,
	}
	s.ID = uuid.New()
	now := time.Now().UTC()
	s.CreatedAt, s.UpdatedAt = now, now
	for _, g := range groups {
		g.ID = uuid.New()
		g.SessionID = s.ID
	}
	for _, e := range entries {
		e.ID = uuid.New()
		e.SessionID = s.ID
	}
	f.repo.items[s.ID] = s
	return s
}

func TestAutoDrawDueSessions_SuccessShortDisabledAndFailure(t *testing.T) {
	logs := captureDefaultSlog(t)
	f := newFixture()
	recorder := &captureLotteryRecorder{}
	f.uc.recorder = recorder
	now := time.Now().UTC()
	due := now.Add(-time.Minute)
	group := func() []*LotteryGroup {
		return []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}}
	}

	// 1. active 链接到期未抽完：自动分配 2 条
	sOK := addDueSession(f, "正常抽签", due, linkbiz.StatusActive, group(), []*LotteryEntry{
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三"},
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "李四"},
	})
	// 2. disabled 链接：跳过且不调用 AutoDraw
	sDisabled := addDueSession(f, "停用抽签", due, linkbiz.StatusDisabled, group(), []*LotteryEntry{
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "王五"},
	})
	// 3. 未到期（fake ListDue 不会返回，但加入验证不被处理）
	sFuture := addDueSession(f, "未到期抽签", now.Add(time.Hour), linkbiz.StatusActive, group(), []*LotteryEntry{
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "赵六"},
	})

	res, err := f.uc.AutoDrawDueSessions(context.Background(), now, 100)
	if err != nil {
		t.Fatalf("AutoDrawDueSessions 失败: %v", err)
	}
	// fake ListDue 按 map 顺序返回，包含 sOK 与 sDisabled；Checked=2
	if res.Checked != 2 || res.Drawn != 2 || res.SkippedSessions != 1 || res.Short != 0 || res.Failed != 0 {
		t.Fatalf("统计结果异常: %+v", res)
	}
	for _, e := range f.repo.items[sOK.ID].Entries {
		if e.SlotNo == nil || e.GroupLetter == nil || !e.AutoDrawn || e.DrawnAt == nil {
			t.Fatalf("正常抽签应自动分配槽位: %+v", e)
		}
	}
	if e := f.repo.items[sDisabled.ID].Entries[0]; e.SlotNo != nil || e.AutoDrawn {
		t.Fatalf("停用链接会话不应自动分配: %+v", e)
	}
	if e := f.repo.items[sFuture.ID].Entries[0]; e.SlotNo != nil {
		t.Fatalf("未到期会话不应自动分配: %+v", e)
	}
	if f.repo.autoDrawCalls != 1 {
		t.Fatalf("应只对 1 个 active 会话调用 AutoDraw，实际=%d", f.repo.autoDrawCalls)
	}
	// 审计：仅成功场次写入 ActionLotteryAutoDraw，drawn_count=2
	if len(recorder.entries) != 1 || recorder.entries[0].Action != audit.ActionLotteryAutoDraw {
		t.Fatalf("审计记录异常: %+v", recorder.entries)
	}
	change := recorder.entries[0].Detail.(map[string]any)
	detail := change["after"].(map[string]any)
	if detail["drawn_count"] != 2 || detail["session_id"] != sOK.ID.String() {
		t.Fatalf("审计 detail 异常: %+v", detail)
	}

	out := logs.String()
	if !strings.Contains(out, `event=lottery.auto_drawn`) || !strings.Contains(out, `event_name=正常抽签`) ||
		!strings.Contains(out, `drawn=2`) || !strings.Contains(out, `skipped=0`) {
		t.Fatalf("成功事件日志异常: %s", out)
	}
	if strings.Contains(out, `event_name=停用抽签`) || strings.Contains(out, "lottery.auto_drawn_short") {
		t.Fatalf("停用链接不应输出自动分配日志: %s", out)
	}

	// 4. 容量不足：AutoDraw 返回 ErrLotteryNoSlot -> lottery.auto_drawn_short 告警
	f2 := newFixture()
	f2.repo.autoDrawErr = ErrLotteryNoSlot
	addDueSession(f2, "容量不足抽签", due, linkbiz.StatusActive, group(), []*LotteryEntry{
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "甲"},
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "乙"},
	})
	res2, err := f2.uc.AutoDrawDueSessions(context.Background(), now, 100)
	if err != nil || res2.Checked != 1 || res2.Short != 1 || res2.Drawn != 0 || res2.Failed != 0 {
		t.Fatalf("容量不足结果异常: res=%+v err=%v", res2, err)
	}
	out = logs.String()
	if !strings.Contains(out, `event=lottery.auto_drawn_short`) || !strings.Contains(out, `event_name=容量不足抽签`) ||
		!strings.Contains(out, `skipped=2`) {
		t.Fatalf("容量不足告警日志异常: %s", out)
	}

	// 5. 单场处理失败：lottery.sweep_failed 告警且不影响其他场次
	f3 := newFixture()
	f3.repo.autoDrawErr = errors.New("db busy")
	addDueSession(f3, "失败抽签", due, linkbiz.StatusActive, group(), []*LotteryEntry{
		{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "丙"},
	})
	res3, err := f3.uc.AutoDrawDueSessions(context.Background(), now, 100)
	if err != nil || res3.Checked != 1 || res3.Failed != 1 || res3.Drawn != 0 {
		t.Fatalf("单场失败结果异常: res=%+v err=%v", res3, err)
	}
	out = logs.String()
	if !strings.Contains(out, `event=lottery.sweep_failed`) || !strings.Contains(out, `event_name=失败抽签`) ||
		!strings.Contains(out, `db busy`) {
		t.Fatalf("单场失败日志异常: %s", out)
	}
}

func TestAutoDrawDueSessions_NoDueSessions(t *testing.T) {
	f := newFixture()
	res, err := f.uc.AutoDrawDueSessions(context.Background(), time.Now().UTC(), 100)
	if err != nil || res.Checked != 0 || res.Drawn != 0 || f.repo.autoDrawCalls != 0 {
		t.Fatalf("无到期场次结果异常: res=%+v err=%v calls=%d", res, err, f.repo.autoDrawCalls)
	}
}
