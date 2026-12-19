package message

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 通知状态枚举。
const (
	StatusPending = "pending"
	StatusSent    = "sent"
	StatusFailed  = "failed"
)

// 发送重试与批量上限。
const (
	maxAttempts          = 3
	defaultDispatchLimit = 20
	maxDispatchLimit     = 100
	maxLastErrorRunes    = 500
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// MessageLog 是统一通知发送记录。
type MessageLog struct {
	ID          uuid.UUID
	Scene       string
	TargetType  string
	TargetID    uuid.UUID
	UserID      *uuid.UUID
	Phone       string
	Template    *string
	DedupeKey   *string
	Status      string
	Attempts    int
	LastError   *string
	ScheduledAt *time.Time
	SentAt      *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ListMessagesQuery 是通知列表查询条件。
type ListMessagesQuery struct {
	Scene      string
	Status     string
	TargetType string
	TargetID   *uuid.UUID
	Offset     int
	Limit      int
}

// Sender 是通知发送通道（短信服务商等）。
type Sender interface {
	Send(context.Context, *MessageLog) error
}

// MessageRepo 是通知记录的持久化接口，由 data 层实现。
type MessageRepo interface {
	FindByID(context.Context, uuid.UUID) (*MessageLog, error)
	FindByDedupeKey(context.Context, string) (*MessageLog, error)
	// CreateMessageLog 写入通知；dedupe_key 命中已有记录时返回已有记录且 created=false。
	CreateMessageLog(context.Context, *MessageLog) (*MessageLog, bool, error)
	ListMessages(context.Context, *ListMessagesQuery) ([]*MessageLog, error)
	// ListDueMessages 查询待发送/可重试的到期通知（attempts < maxAttempts，按时间升序）。
	ListDueMessages(context.Context, time.Time, int, int) ([]*MessageLog, error)
	MarkSent(context.Context, uuid.UUID, time.Time) (*MessageLog, error)
	MarkFailed(context.Context, uuid.UUID, string, time.Time) (*MessageLog, error)
}

// MessageUsecase 负责通知入队、发送、重试与批量派发。
type MessageUsecase struct {
	repo     MessageRepo
	sender   Sender
	recorder audit.Recorder
}

// NewMessageUsecase 创建通知用例。
func NewMessageUsecase(repo MessageRepo, sender Sender, recorder audit.Recorder) *MessageUsecase {
	return &MessageUsecase{repo: repo, sender: sender, recorder: recorder}
}

// messageAuditView 提取通知审计摘要，手机号脱敏。
func messageAuditView(m *MessageLog) map[string]any {
	return map[string]any{
		"scene": m.Scene, "target_type": m.TargetType, "target_id": m.TargetID.String(),
		"user_id": m.UserID, "phone_masked": mask.Phone(m.Phone),
		"status": m.Status, "attempts": m.Attempts,
	}
}

// Enqueue 写入一条待发送通知；dedupe_key 重复时幂等返回已有记录。
func (uc *MessageUsecase) Enqueue(ctx context.Context, m *MessageLog) (*MessageLog, bool, error) {
	if m == nil {
		return nil, false, invalidMessageParam("通知信息不能为空")
	}
	m.Scene = strings.TrimSpace(m.Scene)
	m.TargetType = strings.TrimSpace(m.TargetType)
	if m.Scene == "" {
		return nil, false, invalidMessageParam("scene 不能为空")
	}
	if m.TargetType == "" {
		return nil, false, invalidMessageParam("target_type 不能为空")
	}
	if m.TargetID == uuid.Nil {
		return nil, false, invalidMessageParam("target_id 不能为空")
	}
	phone := strings.TrimSpace(m.Phone)
	if !phonePattern.MatchString(phone) {
		return nil, false, invalidMessageParam("手机号格式不合法")
	}
	m.Phone = phone
	m.Template = conv.TrimStringPtr(m.Template)
	m.DedupeKey = conv.TrimStringPtr(m.DedupeKey)
	m.Status = StatusPending
	m.Attempts = 0
	m.LastError = nil
	m.SentAt = nil
	created, isNew, err := uc.repo.CreateMessageLog(ctx, m)
	if err != nil {
		return nil, false, err
	}
	if isNew {
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionMessageCreate, "message", created.ID.String(),
			audit.Change(nil, messageAuditView(created))))
	}
	return created, isNew, nil
}

// ListMessages 查询通知列表。
func (uc *MessageUsecase) ListMessages(ctx context.Context, q *ListMessagesQuery) ([]*MessageLog, error) {
	if q == nil {
		q = &ListMessagesQuery{}
	}
	q.Scene = strings.TrimSpace(q.Scene)
	q.Status = strings.TrimSpace(q.Status)
	q.TargetType = strings.TrimSpace(q.TargetType)
	switch q.Status {
	case "", StatusPending, StatusSent, StatusFailed:
	default:
		return nil, invalidMessageParam("status 必须是 pending、sent、failed 之一")
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return uc.repo.ListMessages(ctx, q)
}

// GetMessage 查询通知详情。
func (uc *MessageUsecase) GetMessage(ctx context.Context, id uuid.UUID) (*MessageLog, error) {
	return uc.repo.FindByID(ctx, id)
}

// SendMessage 尝试发送一条通知：已发送幂等返回；失败累加 attempts 并记录 last_error。
func (uc *MessageUsecase) SendMessage(ctx context.Context, id uuid.UUID) (*MessageLog, error) {
	log, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if log.Status == StatusSent {
		return log, nil
	}
	if log.Attempts >= maxAttempts {
		return nil, ErrMessageAttemptsExceeded
	}
	updated, err := uc.sendOne(ctx, log, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionMessageSend, "message", id.String(),
		audit.Change(
			map[string]any{"status": log.Status, "attempts": log.Attempts},
			map[string]any{"status": updated.Status, "attempts": updated.Attempts},
		)))
	return updated, nil
}

// DispatchDue 批量发送到期通知（pending/failed 且 attempts < 3），返回成功与失败条数。
func (uc *MessageUsecase) DispatchDue(ctx context.Context, now time.Time, limit int) (sent, failed int, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = defaultDispatchLimit
	}
	if limit > maxDispatchLimit {
		limit = maxDispatchLimit
	}
	logs, err := uc.repo.ListDueMessages(ctx, now, maxAttempts, limit)
	if err != nil {
		return 0, 0, err
	}
	for _, log := range logs {
		if log.Attempts >= maxAttempts {
			continue
		}
		updated, err := uc.sendOne(ctx, log, now)
		if err != nil {
			return sent, failed, err
		}
		if updated.Status == StatusSent {
			sent++
		} else {
			failed++
		}
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionMessageDispatch, "message", "",
		audit.Change(nil, map[string]any{
			"sent": sent, "failed": failed, "total": sent + failed, "limit": limit,
		})))
	return sent, failed, nil
}

// sendOne 调用发送通道并落库状态。
func (uc *MessageUsecase) sendOne(ctx context.Context, log *MessageLog, now time.Time) (*MessageLog, error) {
	if err := uc.sender.Send(ctx, log); err != nil {
		return uc.repo.MarkFailed(ctx, log.ID, truncateString(err.Error(), maxLastErrorRunes), now)
	}
	return uc.repo.MarkSent(ctx, log.ID, now)
}

func truncateString(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
