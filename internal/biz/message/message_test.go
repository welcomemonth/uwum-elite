package message

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	messagev1 "github.com/welcomemonth/uwum-elite/api/message/v1"
)

// ---- 测试替身 ----

type fakeMessageRepo struct {
	items         map[uuid.UUID]*MessageLog
	dedupe        map[string]uuid.UUID
	due           []*MessageLog
	listQueries   []*ListMessagesQuery
	createCalls   int
	markSentErr   error
	markFailedErr error
	lastErrorMsg  string
	nowUsed       time.Time
}

func newFakeMessageRepo() *fakeMessageRepo {
	return &fakeMessageRepo{
		items:  make(map[uuid.UUID]*MessageLog),
		dedupe: make(map[string]uuid.UUID),
	}
}

func (r *fakeMessageRepo) FindByID(_ context.Context, id uuid.UUID) (*MessageLog, error) {
	m, ok := r.items[id]
	if !ok {
		return nil, ErrMessageNotFound
	}
	cp := *m
	return &cp, nil
}

func (r *fakeMessageRepo) FindByDedupeKey(_ context.Context, key string) (*MessageLog, error) {
	id, ok := r.dedupe[key]
	if !ok {
		return nil, ErrMessageNotFound
	}
	cp := *r.items[id]
	return &cp, nil
}

func (r *fakeMessageRepo) CreateMessageLog(_ context.Context, m *MessageLog) (*MessageLog, bool, error) {
	r.createCalls++
	if m.DedupeKey != nil {
		if id, ok := r.dedupe[*m.DedupeKey]; ok {
			cp := *r.items[id]
			return &cp, false, nil
		}
	}
	created := *m
	created.ID = uuid.New()
	created.CreatedAt = time.Now()
	created.UpdatedAt = created.CreatedAt
	r.items[created.ID] = &created
	if created.DedupeKey != nil {
		r.dedupe[*created.DedupeKey] = created.ID
	}
	out := created
	return &out, true, nil
}

func (r *fakeMessageRepo) ListMessages(_ context.Context, q *ListMessagesQuery) ([]*MessageLog, error) {
	cp := *q
	r.listQueries = append(r.listQueries, &cp)
	out := make([]*MessageLog, 0)
	for _, m := range r.items {
		if q.Scene != "" && m.Scene != q.Scene {
			continue
		}
		if q.Status != "" && m.Status != q.Status {
			continue
		}
		if q.TargetType != "" && m.TargetType != q.TargetType {
			continue
		}
		if q.TargetID != nil && m.TargetID != *q.TargetID {
			continue
		}
		item := *m
		out = append(out, &item)
	}
	return out, nil
}

func (r *fakeMessageRepo) ListDueMessages(_ context.Context, now time.Time, maxAttempts, limit int) ([]*MessageLog, error) {
	r.nowUsed = now
	out := make([]*MessageLog, 0)
	for _, m := range r.due {
		if (m.Status == StatusPending || m.Status == StatusFailed) && m.Attempts < maxAttempts {
			cp := *m
			out = append(out, &cp)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *fakeMessageRepo) MarkSent(_ context.Context, id uuid.UUID, now time.Time) (*MessageLog, error) {
	if r.markSentErr != nil {
		return nil, r.markSentErr
	}
	m, ok := r.items[id]
	if !ok {
		return nil, ErrMessageNotFound
	}
	m.Status = StatusSent
	m.Attempts++
	m.SentAt = &now
	m.LastError = nil
	m.UpdatedAt = now
	cp := *m
	return &cp, nil
}

func (r *fakeMessageRepo) MarkFailed(_ context.Context, id uuid.UUID, lastError string, now time.Time) (*MessageLog, error) {
	if r.markFailedErr != nil {
		return nil, r.markFailedErr
	}
	m, ok := r.items[id]
	if !ok {
		return nil, ErrMessageNotFound
	}
	m.Status = StatusFailed
	m.Attempts++
	m.LastError = &lastError
	m.UpdatedAt = now
	r.lastErrorMsg = lastError
	cp := *m
	return &cp, nil
}

type fakeSender struct {
	err   error
	calls int
	last  *MessageLog
}

func (s *fakeSender) Send(_ context.Context, m *MessageLog) error {
	s.calls++
	cp := *m
	s.last = &cp
	return s.err
}

func requireMessageReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

func TestEnqueue_ValidationAndIdempotency(t *testing.T) {
	repo := newFakeMessageRepo()
	sender := &fakeSender{}
	uc := NewMessageUsecase(repo, sender, nil)
	ctx := context.Background()
	targetID := uuid.New()
	userID := uuid.New()

	invalid := []*MessageLog{
		nil,
		{Scene: " ", TargetType: "registration", TargetID: targetID, Phone: "13800138000"},
		{Scene: "refund_result", TargetType: "", TargetID: targetID, Phone: "13800138000"},
		{Scene: "refund_result", TargetType: "refund_ticket", Phone: "13800138000"},
		{Scene: "refund_result", TargetType: "refund_ticket", TargetID: targetID, Phone: "12345"},
	}
	for _, in := range invalid {
		_, _, err := uc.Enqueue(ctx, in)
		requireMessageReason(t, err, messagev1.ErrorReason_INVALID_MESSAGE_PARAMETER.String())
	}
	if repo.createCalls != 0 {
		t.Fatalf("参数校验失败不应写库: calls=%d", repo.createCalls)
	}

	sched := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	created, isNew, err := uc.Enqueue(ctx, &MessageLog{
		Scene: " lottery_remind ", TargetType: " lottery_entry ", TargetID: targetID,
		UserID: &userID, Phone: " 13800138000 ", Template: strPtr(" SMS_1 "),
		DedupeKey: strPtr(" lottery_remind:entry-1 "), ScheduledAt: &sched,
	})
	if err != nil {
		t.Fatalf("创建通知失败: %v", err)
	}
	if !isNew || created.ID == uuid.Nil {
		t.Fatalf("首次应新建: %+v isNew=%v", created, isNew)
	}
	if created.Scene != "lottery_remind" || created.TargetType != "lottery_entry" ||
		created.Phone != "13800138000" || created.DedupeKey == nil || *created.DedupeKey != "lottery_remind:entry-1" {
		t.Fatalf("字段未归一化: %+v", created)
	}
	if created.Template == nil || *created.Template != "SMS_1" {
		t.Fatalf("模板未归一化: %+v", created.Template)
	}
	if created.Status != StatusPending || created.Attempts != 0 || created.SentAt != nil || created.LastError != nil {
		t.Fatalf("初始状态异常: %+v", created)
	}
	if created.ScheduledAt == nil || !created.ScheduledAt.Equal(sched) {
		t.Fatalf("定时时间异常: %v", created.ScheduledAt)
	}
	if created.UserID == nil || *created.UserID != userID {
		t.Fatalf("user_id 未保存: %+v", created.UserID)
	}

	// 相同幂等键重复提交返回已有记录
	dup, isNew2, err := uc.Enqueue(ctx, &MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: uuid.New(),
		Phone: "13900139000", DedupeKey: strPtr("lottery_remind:entry-1"),
	})
	if err != nil || isNew2 || dup.ID != created.ID || dup.Phone != "13800138000" {
		t.Fatalf("幂等返回异常: dup=%+v isNew=%v err=%v", dup, isNew2, err)
	}
	// 无幂等键可新建多条
	if _, isNew3, err := uc.Enqueue(ctx, &MessageLog{
		Scene: "refund_result", TargetType: "refund_ticket", TargetID: targetID, Phone: "13900139000",
	}); err != nil || !isNew3 {
		t.Fatalf("无幂等键创建失败: isNew=%v err=%v", isNew3, err)
	}
}

func TestSendMessage_RetryAndAttemptLimit(t *testing.T) {
	repo := newFakeMessageRepo()
	sender := &fakeSender{}
	uc := NewMessageUsecase(repo, sender, nil)
	ctx := context.Background()

	created, _, err := uc.Enqueue(ctx, &MessageLog{
		Scene: "refund_result", TargetType: "refund_ticket", TargetID: uuid.New(),
		Phone: "13800138000", Template: strPtr("SMS_1"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 首次发送成功
	sent, err := uc.SendMessage(ctx, created.ID)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if sent.Status != StatusSent || sent.Attempts != 1 || sent.SentAt == nil || sent.LastError != nil {
		t.Fatalf("发送成功状态异常: %+v", sent)
	}
	if sender.calls != 1 || sender.last == nil || sender.last.ID != created.ID {
		t.Fatalf("发送器调用异常: calls=%d", sender.calls)
	}
	// 已发送再次调用幂等，不再调用发送器
	sent2, err := uc.SendMessage(ctx, created.ID)
	if err != nil || sent2.Attempts != 1 || sender.calls != 1 {
		t.Fatalf("重复发送应幂等: %+v calls=%d err=%v", sent2, sender.calls, err)
	}

	// 发送失败：累加 attempts 并记录 last_error，返回日志不返回错误
	failedLog, _, err := uc.Enqueue(ctx, &MessageLog{
		Scene: "lottery_result", TargetType: "lottery_entry", TargetID: uuid.New(),
		Phone: "13700137000", Template: strPtr("mock_fail"),
	})
	if err != nil {
		t.Fatal(err)
	}
	sender.err = stderrors.New("sms down")
	for i := 1; i <= maxAttempts; i++ {
		got, err := uc.SendMessage(ctx, failedLog.ID)
		if err != nil {
			t.Fatalf("第 %d 次失败发送不应返回错误: %v", i, err)
		}
		if got.Status != StatusFailed || got.Attempts != i || got.LastError == nil || *got.LastError != "sms down" {
			t.Fatalf("第 %d 次失败状态异常: %+v", i, got)
		}
	}
	// 超过最大重试次数拒绝
	_, err = uc.SendMessage(ctx, failedLog.ID)
	requireMessageReason(t, err, messagev1.ErrorReason_MESSAGE_ATTEMPTS_EXCEEDED.String())

	// 不存在的日志
	_, err = uc.SendMessage(ctx, uuid.New())
	requireMessageReason(t, err, messagev1.ErrorReason_MESSAGE_NOT_FOUND.String())
}

func TestDispatchDue(t *testing.T) {
	repo := newFakeMessageRepo()
	sender := &fakeSender{}
	uc := NewMessageUsecase(repo, sender, nil)
	ctx := context.Background()
	now := time.Now().UTC()

	okLog, _, _ := uc.Enqueue(ctx, &MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: uuid.New(),
		Phone: "13800138000", Template: strPtr("SMS_1"),
	})
	// 让假仓储的待发送队列包含 okLog 与一个失败日志
	failLog, _, _ := uc.Enqueue(ctx, &MessageLog{
		Scene: "lottery_result", TargetType: "lottery_entry", TargetID: uuid.New(),
		Phone: "13700137000", Template: strPtr("mock_fail"),
	})
	repo.due = []*MessageLog{repo.items[okLog.ID], repo.items[failLog.ID]}

	// 第一条成功，第二条失败
	senderCalls := 0
	uc.sender = senderFunc(func(ctx context.Context, m *MessageLog) error {
		senderCalls++
		if m.Template != nil && *m.Template == "mock_fail" {
			return stderrors.New("provider error")
		}
		return nil
	})
	sent, failed, err := uc.DispatchDue(ctx, now, 10)
	if err != nil {
		t.Fatalf("批量发送失败: %v", err)
	}
	if sent != 1 || failed != 1 || senderCalls != 2 {
		t.Fatalf("批量发送统计异常: sent=%d failed=%d calls=%d", sent, failed, senderCalls)
	}
	if repo.items[okLog.ID].Status != StatusSent || repo.items[okLog.ID].Attempts != 1 {
		t.Fatalf("成功日志状态异常: %+v", repo.items[okLog.ID])
	}
	if repo.items[failLog.ID].Status != StatusFailed || repo.items[failLog.ID].Attempts != 1 {
		t.Fatalf("失败日志状态异常: %+v", repo.items[failLog.ID])
	}

	// limit 缺省与现在时间透传
	if _, _, err := uc.DispatchDue(ctx, now, 0); err != nil {
		t.Fatal(err)
	}
	if !repo.nowUsed.Equal(now) {
		t.Fatalf("应透传当前时间: %v", repo.nowUsed)
	}
}

type senderFunc func(context.Context, *MessageLog) error

func (f senderFunc) Send(ctx context.Context, m *MessageLog) error { return f(ctx, m) }

func TestListAndGetMessages(t *testing.T) {
	repo := newFakeMessageRepo()
	uc := NewMessageUsecase(repo, &fakeSender{}, nil)
	ctx := context.Background()
	targetID := uuid.New()
	created, _, _ := uc.Enqueue(ctx, &MessageLog{
		Scene: "lottery_remind", TargetType: "lottery_entry", TargetID: targetID, Phone: "13800138000",
	})

	if _, err := uc.ListMessages(ctx, &ListMessagesQuery{Status: "unknown"}); err == nil {
		t.Fatal("非法状态筛选应报错")
	} else {
		requireMessageReason(t, err, messagev1.ErrorReason_INVALID_MESSAGE_PARAMETER.String())
	}

	got, err := uc.GetMessage(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("详情查询异常: %+v err=%v", got, err)
	}
	_, err = uc.GetMessage(ctx, uuid.New())
	requireMessageReason(t, err, messagev1.ErrorReason_MESSAGE_NOT_FOUND.String())

	if _, err := uc.ListMessages(ctx, &ListMessagesQuery{
		Scene: " lottery_remind ", Status: " pending ", TargetID: &targetID,
	}); err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	q := repo.listQueries[len(repo.listQueries)-1]
	if q.Scene != "lottery_remind" || q.Status != StatusPending || q.Limit != 20 || q.Offset != 0 {
		t.Fatalf("查询参数归一化异常: %+v", q)
	}
	// 编译期确保 errors 包被使用
	if !errors.Is(ErrMessageNotFound, ErrMessageNotFound) {
		t.Fatal("unreachable")
	}
}
