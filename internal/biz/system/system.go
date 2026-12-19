package system

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 内容配置已注册 key（公开读取仅暴露这些 key）。
var contentKeys = map[string]struct{}{
	"points_rules_desc": {},
	"event_faq":         {},
	"official_account":  {},
	"announcement":      {},
}

// 客服工单类型与状态枚举。
const (
	TicketTypeRefund   = "refund"
	TicketTypeNoIDCard = "no_id_card"
	TicketTypeWaitlist = "waitlist"
	TicketTypeOther    = "other"

	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusDone       = "done"
)

// 操作日志动作常量，与 pkg/audit 约定保持一致。
const (
	ActionContentUpdate      = audit.ActionContentUpdate
	ActionCSTicketCreate     = audit.ActionCSTicketCreate
	ActionCSTicketUpdate     = audit.ActionCSTicketUpdate
	ActionRegistrationExport = "admin.registration.export"
	ActionOrderExport        = "admin.order.export"
	ActionWaitlistExport     = "admin.waitlist.export"
	ActionMaterialExport     = "admin.material.export"
	ActionLotteryImport      = audit.ActionLotteryImport
	ActionLotteryExport      = audit.ActionLotteryExport
	ActionMaterialsArchive   = audit.ActionEventMaterialsArchive
)

const (
	maxTicketContentRunes = 1000
	defaultListLimit      = 20
	phonePatternRaw       = `^1[3-9]\d{9}$`
)

var phonePattern = regexp.MustCompile(phonePatternRaw)

// ---- 操作日志 ----

// AdminLog 是操作日志（只追加）。
type AdminLog struct {
	ID         uuid.UUID
	AdminID    *uuid.UUID
	AdminName  string
	Action     string
	TargetType *string
	TargetID   *string
	Detail     *string
	CreatedAt  time.Time
}

// ListLogsQuery 是操作日志查询条件。
type ListLogsQuery struct {
	AdminID    *uuid.UUID
	Action     string
	TargetType string
	TargetID   string
	Offset     int
	Limit      int
}

// AuditRepo 是操作日志的持久化接口。
type AuditRepo interface {
	CreateAdminLog(context.Context, *AdminLog) (*AdminLog, error)
	ListAdminLogs(context.Context, *ListLogsQuery) ([]*AdminLog, error)
}

// AuditUsecase 负责操作日志记录与查询。
type AuditUsecase struct {
	repo AuditRepo
}

// NewAuditUsecase 创建操作日志用例。
func NewAuditUsecase(repo AuditRepo) *AuditUsecase {
	return &AuditUsecase{repo: repo}
}

// Record 写入一条操作日志，校验 action 与 JSON detail。
func (uc *AuditUsecase) Record(ctx context.Context, l *AdminLog) (*AdminLog, error) {
	if l == nil {
		return nil, invalidAdminLogParam("操作日志不能为空")
	}
	l.Action = strings.TrimSpace(l.Action)
	if l.Action == "" {
		return nil, invalidAdminLogParam("action 不能为空")
	}
	l.TargetType = conv.TrimStringPtr(l.TargetType)
	l.TargetID = conv.TrimStringPtr(l.TargetID)
	l.Detail = conv.TrimStringPtr(l.Detail)
	if l.Detail != nil && !json.Valid([]byte(*l.Detail)) {
		return nil, invalidAdminLogParam("detail 必须是合法 JSON")
	}
	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now().UTC()
	}
	return uc.repo.CreateAdminLog(ctx, l)
}

// ListLogs 查询操作日志。
func (uc *AuditUsecase) ListLogs(ctx context.Context, q *ListLogsQuery) ([]*AdminLog, error) {
	if q == nil {
		q = &ListLogsQuery{}
	}
	q.Action = strings.TrimSpace(q.Action)
	q.TargetType = strings.TrimSpace(q.TargetType)
	q.TargetID = strings.TrimSpace(q.TargetID)
	if q.Limit <= 0 {
		q.Limit = defaultListLimit
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return uc.repo.ListAdminLogs(ctx, q)
}

// ---- 内容配置 ----

// Content 是 settings 表中的内容配置。
type Content struct {
	Key       string
	Value     string
	CreatedAt *time.Time
	UpdatedAt *time.Time
}

// SettingRepo 是键值配置持久化接口。
type SettingRepo interface {
	// FindSetting 不存在时返回 (nil, nil)。
	FindSetting(context.Context, string) (*Content, error)
	SaveSetting(context.Context, string, string, time.Time) (*Content, error)
}

// ContentUsecase 负责公开内容配置读写。
type ContentUsecase struct {
	repo     SettingRepo
	recorder audit.Recorder
}

// NewContentUsecase 创建内容配置用例。
func NewContentUsecase(repo SettingRepo, recorder audit.Recorder) *ContentUsecase {
	return &ContentUsecase{repo: repo, recorder: recorder}
}

// GetContent 读取已注册 key 的内容；种子行缺失时返回空对象 "{}"。
func (uc *ContentUsecase) GetContent(ctx context.Context, key string) (*Content, error) {
	key = strings.TrimSpace(key)
	if _, ok := contentKeys[key]; !ok {
		return nil, ErrContentNotFound
	}
	content, err := uc.repo.FindSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	if content == nil {
		return &Content{Key: key, Value: "{}"}, nil
	}
	return content, nil
}

// UpdateContent 更新内容配置（value 必须是 JSON 对象）并记录操作日志。
func (uc *ContentUsecase) UpdateContent(ctx context.Context, key, value string, adminID *uuid.UUID) (*Content, error) {
	key = strings.TrimSpace(key)
	if _, ok := contentKeys[key]; !ok {
		return nil, ErrContentNotFound
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, invalidContentParam("value 不能为空")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(value), &obj); err != nil || obj == nil {
		return nil, invalidContentParam("value 必须是 JSON 对象")
	}
	old, err := uc.repo.FindSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	saved, err := uc.repo.SaveSetting(ctx, key, value, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	var beforeValue any
	if old != nil {
		beforeValue = old.Value
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: ActionContentUpdate,
		TargetType: "settings", TargetID: key,
		Detail: map[string]any{
			"key":    key,
			"before": map[string]any{"value": beforeValue},
			"after":  map[string]any{"value": value},
		},
	})
	return saved, nil
}

// ---- 客服工单 ----

// CSTicket 是客服工单。
type CSTicket struct {
	ID                    uuid.UUID
	Type                  string
	UserName              *string
	Phone                 string
	Content               string
	RelatedOrderID        *uuid.UUID
	RelatedRegistrationID *uuid.UUID
	Status                string
	Remark                *string
	CreatedByAdminID      *uuid.UUID
	CreatedByName         string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// ListCSTicketsQuery 是工单列表查询条件。
type ListCSTicketsQuery struct {
	Status           string
	Type             string
	CreatedByAdminID *uuid.UUID
	Offset           int
	Limit            int
}

// CSTicketRepo 是客服工单持久化接口。
type CSTicketRepo interface {
	FindCSTicketByID(context.Context, uuid.UUID) (*CSTicket, error)
	ListCSTickets(context.Context, *ListCSTicketsQuery) ([]*CSTicket, error)
	CreateCSTicket(context.Context, *CSTicket) (*CSTicket, error)
	UpdateCSTicket(context.Context, *CSTicket) (*CSTicket, error)
}

// CSTicketUsecase 负责客服工单登记、流转与查询。
type CSTicketUsecase struct {
	repo     CSTicketRepo
	recorder audit.Recorder
}

// NewCSTicketUsecase 创建客服工单用例。
func NewCSTicketUsecase(repo CSTicketRepo, recorder audit.Recorder) *CSTicketUsecase {
	return &CSTicketUsecase{repo: repo, recorder: recorder}
}

// CreateCSTicket 登记客服工单并记录操作日志。
func (uc *CSTicketUsecase) CreateCSTicket(ctx context.Context, t *CSTicket, adminID *uuid.UUID) (*CSTicket, error) {
	if t == nil {
		return nil, invalidCSTicketParam("工单信息不能为空")
	}
	t.Type = strings.TrimSpace(t.Type)
	if !validTicketType(t.Type) {
		return nil, invalidCSTicketParam("type 必须是 refund、no_id_card、waitlist、other 之一")
	}
	t.Phone = strings.TrimSpace(t.Phone)
	if !phonePattern.MatchString(t.Phone) {
		return nil, invalidCSTicketParam("手机号格式不合法")
	}
	t.Content = strings.TrimSpace(t.Content)
	if t.Content == "" || utf8.RuneCountInString(t.Content) > maxTicketContentRunes {
		return nil, invalidCSTicketParam("诉求内容不能为空且不超过 1000 字")
	}
	t.UserName = conv.TrimStringPtr(t.UserName)
	t.Status = StatusPending
	t.Remark = nil
	t.CreatedByAdminID = adminID
	created, err := uc.repo.CreateCSTicket(ctx, t)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: ActionCSTicketCreate,
		TargetType: "cs_ticket", TargetID: created.ID.String(),
		Detail: audit.Change(nil, map[string]any{
			"type":         created.Type,
			"status":       created.Status,
			"phone_masked": mask.Phone(created.Phone),
		}),
	})
	return created, nil
}

// UpdateCSTicket 流转工单状态并更新备注（remark 为 nil 表示不修改）。
func (uc *CSTicketUsecase) UpdateCSTicket(ctx context.Context, id uuid.UUID, status string, remark *string, adminID *uuid.UUID) (*CSTicket, error) {
	status = strings.TrimSpace(status)
	if !validTicketStatus(status) {
		return nil, ErrInvalidCSTicketStatus
	}
	current, err := uc.repo.FindCSTicketByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !canTransitionTicket(current.Status, status) {
		return nil, ErrInvalidCSTicketStatus
	}
	updated := *current
	updated.Status = status
	if remark != nil {
		updated.Remark = conv.TrimStringPtr(remark)
	}
	saved, err := uc.repo.UpdateCSTicket(ctx, &updated)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: ActionCSTicketUpdate,
		TargetType: "cs_ticket", TargetID: id.String(),
		Detail: audit.Change(
			map[string]any{"status": current.Status, "remark": current.Remark},
			map[string]any{"status": saved.Status, "remark": saved.Remark},
		),
	})
	return saved, nil
}

// ListCSTickets 查询客服工单列表。
func (uc *CSTicketUsecase) ListCSTickets(ctx context.Context, q *ListCSTicketsQuery) ([]*CSTicket, error) {
	if q == nil {
		q = &ListCSTicketsQuery{}
	}
	q.Status = strings.TrimSpace(q.Status)
	q.Type = strings.TrimSpace(q.Type)
	if q.Status != "" && !validTicketStatus(q.Status) {
		return nil, invalidCSTicketParam("status 必须是 pending、processing、done 之一")
	}
	if q.Type != "" && !validTicketType(q.Type) {
		return nil, invalidCSTicketParam("type 必须是 refund、no_id_card、waitlist、other 之一")
	}
	if q.Limit <= 0 {
		q.Limit = defaultListLimit
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return uc.repo.ListCSTickets(ctx, q)
}

// GetCSTicket 查询工单详情。
func (uc *CSTicketUsecase) GetCSTicket(ctx context.Context, id uuid.UUID) (*CSTicket, error) {
	return uc.repo.FindCSTicketByID(ctx, id)
}

func validTicketType(v string) bool {
	switch v {
	case TicketTypeRefund, TicketTypeNoIDCard, TicketTypeWaitlist, TicketTypeOther:
		return true
	default:
		return false
	}
}

func validTicketStatus(v string) bool {
	switch v {
	case StatusPending, StatusProcessing, StatusDone:
		return true
	default:
		return false
	}
}

func canTransitionTicket(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case StatusPending:
		return to == StatusProcessing || to == StatusDone
	case StatusProcessing:
		return to == StatusDone
	default:
		return false
	}
}
