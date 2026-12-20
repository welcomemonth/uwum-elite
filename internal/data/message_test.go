package data

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
)

func requireMessageDataReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestMessageRepo_CreateListAndStatus(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewMessageLogRepo(d)
	target1 := uuid.New()
	target2 := uuid.New()
	userID := uuid.New()

	// 首次创建（带幂等键）
	created, isNew, err := repo.CreateMessageLog(ctx, &messagebiz.MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: target1,
		UserID: &userID, Phone: "13800138000", Template: strPtr("SMS_1"),
		DedupeKey: strPtr("lottery_remind:entry-1"), Status: messagebiz.StatusPending,
	})
	if err != nil || !isNew || created.ID == uuid.Nil {
		t.Fatalf("创建通知日志失败: %+v isNew=%v err=%v", created, isNew, err)
	}
	if created.Status != messagebiz.StatusPending || created.Attempts != 0 ||
		created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("创建字段异常: %+v", created)
	}
	// 幂等键重复：返回已有记录
	dup, isNew2, err := repo.CreateMessageLog(ctx, &messagebiz.MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: target2,
		Phone: "13900139000", DedupeKey: strPtr("lottery_remind:entry-1"), Status: messagebiz.StatusPending,
	})
	if err != nil || isNew2 || dup.ID != created.ID || dup.Phone != "13800138000" {
		t.Fatalf("幂等创建异常: dup=%+v isNew=%v err=%v", dup, isNew2, err)
	}
	// 无幂等键创建第二条
	sched := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Microsecond)
	second, isNew3, err := repo.CreateMessageLog(ctx, &messagebiz.MessageLog{
		Scene: "refund_result", TargetType: "refund_ticket", TargetID: target2,
		Phone: "13700137000", Template: strPtr("SMS_2"), Status: messagebiz.StatusPending,
		ScheduledAt: &sched,
	})
	if err != nil || !isNew3 {
		t.Fatalf("创建第二条失败: %+v err=%v", second, err)
	}

	// 查询与筛选
	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.Phone != "13800138000" || got.UserID == nil || *got.UserID != userID {
		t.Fatalf("详情查询异常: %+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); errors.Reason(err) != errors.Reason(messagebiz.ErrMessageNotFound) {
		t.Fatalf("不存在日志应返回 ErrMessageNotFound: %v", err)
	}
	if _, err := repo.FindByDedupeKey(ctx, "lottery_remind:entry-1"); err != nil {
		t.Fatalf("按幂等键查询失败: %v", err)
	}
	list, err := repo.ListMessages(ctx, &messagebiz.ListMessagesQuery{Scene: "lottery_remind", Limit: 10})
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("按场景筛选异常: %+v err=%v", list, err)
	}
	list, err = repo.ListMessages(ctx, &messagebiz.ListMessagesQuery{TargetID: &target2, Limit: 10})
	if err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("按目标筛选异常: %+v err=%v", list, err)
	}
	list, err = repo.ListMessages(ctx, &messagebiz.ListMessagesQuery{Limit: 1, Offset: 1})
	if err != nil || len(list) != 1 {
		t.Fatalf("分页异常: %+v err=%v", list, err)
	}

	// 待发送列表：只包含 pending/failed 且未到重试上限，定时未到的也可查询（由调用方按时间筛选）
	time.Sleep(time.Millisecond)
	now := time.Now().UTC()
	due, err := repo.ListDueMessages(ctx, now, 3, 10)
	if err != nil || len(due) != 1 || due[0].ID != created.ID {
		t.Fatalf("定时未到记录不应进入待发送: %+v err=%v", due, err)
	}
	// 到达计划时间后包含两条
	dueLater, err := repo.ListDueMessages(ctx, now.Add(3*time.Hour), 3, 10)
	if err != nil || len(dueLater) != 2 {
		t.Fatalf("到期后待发送列表应包含 2 条: %+v err=%v", dueLater, err)
	}

	// 标记发送成功
	sentAt := now.Add(time.Minute)
	sent, err := repo.MarkSent(ctx, created.ID, sentAt)
	if err != nil {
		t.Fatalf("标记发送成功失败: %v", err)
	}
	if sent.Status != messagebiz.StatusSent || sent.Attempts != 1 || sent.SentAt == nil || !sent.SentAt.Equal(sentAt) {
		t.Fatalf("发送成功状态异常: %+v", sent)
	}
	if sent.LastError != nil {
		t.Fatalf("成功时 last_error 应为空: %v", sent.LastError)
	}

	// 标记失败两次后达到重试上限
	failed1, err := repo.MarkFailed(ctx, second.ID, "first error", now.Add(2*time.Minute))
	if err != nil || failed1.Status != messagebiz.StatusFailed || failed1.Attempts != 1 || failed1.LastError == nil {
		t.Fatalf("首次失败标记异常: %+v err=%v", failed1, err)
	}
	failed2, err := repo.MarkFailed(ctx, second.ID, "second error", now.Add(3*time.Minute))
	if err != nil || failed2.Attempts != 2 || *failed2.LastError != "second error" {
		t.Fatalf("二次失败标记异常: %+v err=%v", failed2, err)
	}
	failed3, err := repo.MarkFailed(ctx, second.ID, "third error", now.Add(4*time.Minute))
	if err != nil || failed3.Attempts != 3 {
		t.Fatalf("三次失败标记异常: %+v err=%v", failed3, err)
	}
	due, err = repo.ListDueMessages(ctx, now.Add(5*time.Minute), 3, 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("达到重试上限后不应再进入待发送: %+v err=%v", due, err)
	}
	// 再次发送成功会清空 last_error
	recovered, err := repo.MarkSent(ctx, second.ID, now.Add(6*time.Minute))
	if err != nil || recovered.LastError != nil || recovered.Attempts != 4 {
		t.Fatalf("重试成功状态异常: %+v err=%v", recovered, err)
	}
	// 不存在 ID
	if _, err := repo.MarkSent(ctx, uuid.New(), now); errors.Reason(err) != errors.Reason(messagebiz.ErrMessageNotFound) {
		t.Fatalf("标记不存在日志应返回 ErrMessageNotFound: %v", err)
	}
	if _, err := repo.MarkFailed(ctx, uuid.New(), "x", now); errors.Reason(err) != errors.Reason(messagebiz.ErrMessageNotFound) {
		t.Fatalf("标记不存在日志失败应返回 ErrMessageNotFound: %v", err)
	}
}

func TestNotificationSender_MockAndConfig(t *testing.T) {
	ctx := context.Background()

	// mock 模式：普通发送成功，模板 mock_fail 模拟失败
	t.Setenv("SMS_MOCK", "1")
	t.Setenv("SMS_ACCESS_KEY_ID", "")
	t.Setenv("SMS_ACCESS_KEY_SECRET", "")
	t.Setenv("SMS_SIGN_NAME", "")
	sender, err := NewNotificationSender(nil)
	if err != nil {
		t.Fatalf("mock 模式初始化失败: %v", err)
	}
	msg := &messagebiz.MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: uuid.New(),
		Phone: "13800138000", Template: strPtr("SMS_1"),
	}
	if err := sender.Send(ctx, msg); err != nil {
		t.Fatalf("mock 发送失败: %v", err)
	}
	failMsg := *msg
	failMsg.Template = strPtr("mock_fail")
	if err := sender.Send(ctx, &failMsg); err == nil {
		t.Fatal("mock_fail 模板应返回错误")
	}

	// 未配置任何密钥且未开 mock：默认可作为本地 mock
	t.Setenv("SMS_MOCK", "")
	if _, err := NewNotificationSender(nil); err != nil {
		t.Fatalf("无密钥应回退 mock: %v", err)
	}

	// 只配置部分密钥应启动失败
	t.Setenv("SMS_ACCESS_KEY_ID", "ak")
	if _, err := NewNotificationSender(nil); err == nil {
		t.Fatal("部分密钥配置应返回错误")
	}
}
