package institution

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// 归属来源枚举，与数据库 event_student_institutions.source 保持一致。
const (
	SourceSelfSelected        = "self_selected"
	SourceInstitutionReferral = "institution_referral"
	SourceClaimApproved       = "claim_approved"
	SourceAdmin               = "admin"
)

// 归属状态枚举。
const (
	StatusAttributionActive  = "active"
	StatusAttributionRevoked = "revoked"
)

const (
	maxRevokeReasonRunes = 500
	attributionTargetTyp = "event_student_institution"
)

// EventStudentInstitution 是赛事×选手机构归属领域模型（DO）。
// 同一选手在同一赛事仅允许一条 active 归属；换机构保留旧记录并记录撤销留痕。
// 归属变更不自动改写已生成的佣金，历史佣金仍指向原归属机构。
type EventStudentInstitution struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	PlayerID         uuid.UUID
	InstitutionID    uuid.UUID
	Source           string
	ClaimID          *uuid.UUID
	Status           string
	CreatedByUserID  *uuid.UUID
	CreatedByAdminID *uuid.UUID
	RevokedAt        *time.Time
	RevokeReason     *string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// IsActive 判断归属是否为 active。
func (a *EventStudentInstitution) IsActive() bool {
	return a != nil && a.Status == StatusAttributionActive
}

// AttributionRepo 是赛事×选手机构归属的持久化接口，由 data 层实现。
type AttributionRepo interface {
	FindByID(context.Context, uuid.UUID) (*EventStudentInstitution, error)
	// FindActive 按 event+player 查询当前 active 归属，不存在返回 ErrAttributionNotFound。
	FindActive(context.Context, uuid.UUID, uuid.UUID) (*EventStudentInstitution, error)
	// ListAttributions 按 ListOption 查询归属列表（含撤销历史）。
	ListAttributions(context.Context, ...biz.ListOption) ([]*EventStudentInstitution, error)
	ListByEvent(context.Context, uuid.UUID) ([]*EventStudentInstitution, error)
	ListByInstitution(context.Context, uuid.UUID, *uuid.UUID) ([]*EventStudentInstitution, error)
	// ListHistory 查询某赛事×选手的全部归属记录（active + revoked）。
	ListHistory(context.Context, uuid.UUID, uuid.UUID) ([]*EventStudentInstitution, error)
	CreateAttribution(context.Context, *EventStudentInstitution) (*EventStudentInstitution, error)
	// RevokeAttribution 仅允许撤销 active 归属，写入 revoked_at / revoke_reason。
	RevokeAttribution(context.Context, uuid.UUID, time.Time, string) (*EventStudentInstitution, error)
	// ChangeAttribution 在同一事务内撤销当前 active 归属并新建 next 归属。
	ChangeAttribution(context.Context, uuid.UUID, time.Time, string, *EventStudentInstitution) (*EventStudentInstitution, error)
}

// AttributionUsecase 负责赛事×选手机构归属的创建、撤销、换机构与查询。
type AttributionUsecase struct {
	repo         AttributionRepo
	institutions *InstitutionUsecase
	events       eventbiz.EventRepo
	players      playerbiz.PlayerRepo
	recorder     audit.Recorder
}

// NewAttributionUsecase 创建机构归属用例。
func NewAttributionUsecase(
	repo AttributionRepo,
	institutions *InstitutionUsecase,
	events eventbiz.EventRepo,
	players playerbiz.PlayerRepo,
	recorder audit.Recorder,
) *AttributionUsecase {
	return &AttributionUsecase{
		repo:         repo,
		institutions: institutions,
		events:       events,
		players:      players,
		recorder:     recorder,
	}
}

// attributionAuditView 提取写入 admin_logs.detail 的归属快照。
func attributionAuditView(a *EventStudentInstitution) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"id":                   a.ID.String(),
		"event_id":             a.EventID.String(),
		"player_id":            a.PlayerID.String(),
		"institution_id":       a.InstitutionID.String(),
		"source":               a.Source,
		"claim_id":             uuidPtrString(a.ClaimID),
		"status":               a.Status,
		"created_by_user_id":   uuidPtrString(a.CreatedByUserID),
		"created_by_admin_id":  uuidPtrString(a.CreatedByAdminID),
		"revoked_at":           a.RevokedAt,
		"revoke_reason":        a.RevokeReason,
	}
}

func uuidPtrString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func resolveAdminID(ctx context.Context, adminID *uuid.UUID) *uuid.UUID {
	if adminID != nil {
		v := *adminID
		return &v
	}
	return auth.AdminID(ctx)
}

// ListAttributions 按 ListOption 查询归属列表（含历史）。
func (uc *AttributionUsecase) ListAttributions(ctx context.Context, opts ...biz.ListOption) ([]*EventStudentInstitution, error) {
	return uc.repo.ListAttributions(ctx, opts...)
}

// ListByEvent 查询某赛事下的全部归属记录。
func (uc *AttributionUsecase) ListByEvent(ctx context.Context, eventID uuid.UUID) ([]*EventStudentInstitution, error) {
	if eventID == uuid.Nil {
		return nil, invalidAttributionParam("赛事 ID 不能为空")
	}
	return uc.repo.ListByEvent(ctx, eventID)
}

// ListByInstitution 查询某机构下的归属记录，可按赛事过滤。
func (uc *AttributionUsecase) ListByInstitution(ctx context.Context, institutionID uuid.UUID, eventID *uuid.UUID) ([]*EventStudentInstitution, error) {
	if institutionID == uuid.Nil {
		return nil, invalidAttributionParam("机构 ID 不能为空")
	}
	return uc.repo.ListByInstitution(ctx, institutionID, eventID)
}

// ListHistory 查询某赛事×选手的全部归属历史（含 revoked）。
func (uc *AttributionUsecase) ListHistory(ctx context.Context, eventID, playerID uuid.UUID) ([]*EventStudentInstitution, error) {
	if eventID == uuid.Nil || playerID == uuid.Nil {
		return nil, invalidAttributionParam("赛事 ID 与选手 ID 不能为空")
	}
	return uc.repo.ListHistory(ctx, eventID, playerID)
}

// GetAttribution 按归属 ID 查询记录。
func (uc *AttributionUsecase) GetAttribution(ctx context.Context, id uuid.UUID) (*EventStudentInstitution, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidAttributionID
	}
	return uc.repo.FindByID(ctx, id)
}

// GetActiveAttribution 按赛事×选手查询当前 active 归属。
func (uc *AttributionUsecase) GetActiveAttribution(ctx context.Context, eventID, playerID uuid.UUID) (*EventStudentInstitution, error) {
	if eventID == uuid.Nil || playerID == uuid.Nil {
		return nil, invalidAttributionParam("赛事 ID 与选手 ID 不能为空")
	}
	return uc.repo.FindActive(ctx, eventID, playerID)
}

// validateEvent 校验赛事存在且状态允许归属（已下架赛事不可归属）。
func (uc *AttributionUsecase) validateEvent(ctx context.Context, eventID uuid.UUID) (*eventbiz.Event, error) {
	if eventID == uuid.Nil {
		return nil, invalidAttributionParam("赛事 ID 不能为空")
	}
	ev, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if ev.Status == eventbiz.EventStatusOffline {
		return nil, ErrAttributionEventNotAvailable
	}
	return ev, nil
}

// validatePlayer 校验选手存在且未合并。
func (uc *AttributionUsecase) validatePlayer(ctx context.Context, playerID uuid.UUID) (*playerbiz.Player, error) {
	if playerID == uuid.Nil {
		return nil, invalidAttributionParam("选手 ID 不能为空")
	}
	p, err := uc.players.FindByID(ctx, playerID)
	if err != nil {
		return nil, err
	}
	if p.MergedInto != nil {
		return nil, ErrAttributionPlayerMerged
	}
	return p, nil
}

// validateInstitution 校验机构存在且处于 active 状态。
func (uc *AttributionUsecase) validateInstitution(ctx context.Context, institutionID uuid.UUID) (*Institution, error) {
	if institutionID == uuid.Nil {
		return nil, invalidAttributionParam("机构 ID 不能为空")
	}
	in, err := uc.institutions.GetInstitution(ctx, institutionID)
	if err != nil {
		return nil, err
	}
	if !in.CanParticipateAttribution() {
		return nil, ErrInstitutionNotActive
	}
	return in, nil
}

// validateAssignees 校验赛事、选手与机构的存在性与状态。
func (uc *AttributionUsecase) validateAssignees(ctx context.Context, eventID, playerID, institutionID uuid.UUID) error {
	if _, err := uc.validateEvent(ctx, eventID); err != nil {
		return err
	}
	if _, err := uc.validatePlayer(ctx, playerID); err != nil {
		return err
	}
	if _, err := uc.validateInstitution(ctx, institutionID); err != nil {
		return err
	}
	return nil
}

// normalizeReason 归一化撤销/变更原因，超长返回参数错误。
func normalizeReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if utf8.RuneCountInString(reason) > maxRevokeReasonRunes {
		return "", invalidAttributionParam("原因不能超过 %d 字", maxRevokeReasonRunes)
	}
	return reason, nil
}

// Assign 后台指定归属（source=admin，记录 created_by_admin_id）。
// 同一赛事×选手已有 active 归属时返回 ErrAttributionAlreadyActive。
// 不自动改写既有佣金。
func (uc *AttributionUsecase) Assign(
	ctx context.Context,
	eventID, playerID, institutionID uuid.UUID,
	adminID *uuid.UUID,
) (*EventStudentInstitution, error) {
	if err := uc.validateAssignees(ctx, eventID, playerID, institutionID); err != nil {
		return nil, err
	}
	created, err := uc.repo.CreateAttribution(ctx, &EventStudentInstitution{
		EventID:          eventID,
		PlayerID:         playerID,
		InstitutionID:    institutionID,
		Source:           SourceAdmin,
		Status:           StatusAttributionActive,
		CreatedByAdminID: resolveAdminID(ctx, adminID),
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(
		ctx, audit.ActionInstitutionAttributionAssign, attributionTargetTyp, created.ID.String(),
		audit.Change(nil, attributionAuditView(created)),
	))
	return created, nil
}

// CreateSelfSelected 预留家长报名自助选择机构入口（source=self_selected）。
// 同一赛事已有同机构 active 归属时幂等返回；已有其他机构归属时返回冲突。
func (uc *AttributionUsecase) CreateSelfSelected(
	ctx context.Context,
	eventID, playerID, institutionID uuid.UUID,
	userID *uuid.UUID,
) (*EventStudentInstitution, error) {
	if err := uc.validateAssignees(ctx, eventID, playerID, institutionID); err != nil {
		return nil, err
	}
	return uc.createOrReuse(ctx, &EventStudentInstitution{
		EventID:         eventID,
		PlayerID:        playerID,
		InstitutionID:   institutionID,
		Source:          SourceSelfSelected,
		Status:          StatusAttributionActive,
		CreatedByUserID: userID,
	})
}

// CreateByReferralCode 预留机构推荐码/推送入口（source=institution_referral）。
// 推荐码解析复用 InstitutionUsecase.ResolveReferralCode（仅 active 机构可用）。
func (uc *AttributionUsecase) CreateByReferralCode(
	ctx context.Context,
	eventID, playerID uuid.UUID,
	rawCode string,
	userID *uuid.UUID,
) (*EventStudentInstitution, error) {
	in, err := uc.institutions.ResolveReferralCode(ctx, rawCode)
	if err != nil {
		return nil, err
	}
	if _, err := uc.validateEvent(ctx, eventID); err != nil {
		return nil, err
	}
	if _, err := uc.validatePlayer(ctx, playerID); err != nil {
		return nil, err
	}
	return uc.createOrReuse(ctx, &EventStudentInstitution{
		EventID:         eventID,
		PlayerID:        playerID,
		InstitutionID:   in.ID,
		Source:          SourceInstitutionReferral,
		Status:          StatusAttributionActive,
		CreatedByUserID: userID,
	})
}

// CreateClaimApproved 供 T05 认领审批通过时创建归属（source=claim_approved, claim_id）。
// 同机构已有 active 归属时幂等返回已有记录；已有其他机构归属返回 ErrAttributionAlreadyActive。
func (uc *AttributionUsecase) CreateClaimApproved(
	ctx context.Context,
	eventID, playerID, institutionID, claimID uuid.UUID,
	adminID *uuid.UUID,
) (*EventStudentInstitution, error) {
	if claimID == uuid.Nil {
		return nil, invalidAttributionParam("申请单 ID 不能为空")
	}
	if err := uc.validateAssignees(ctx, eventID, playerID, institutionID); err != nil {
		return nil, err
	}
	return uc.createOrReuse(ctx, &EventStudentInstitution{
		EventID:          eventID,
		PlayerID:         playerID,
		InstitutionID:    institutionID,
		Source:           SourceClaimApproved,
		ClaimID:          &claimID,
		Status:           StatusAttributionActive,
		CreatedByAdminID: resolveAdminID(ctx, adminID),
	})
}

// createOrReuse 处理 active 唯一语义：同机构复用已有归属，其他机构返回冲突。
func (uc *AttributionUsecase) createOrReuse(ctx context.Context, next *EventStudentInstitution) (*EventStudentInstitution, error) {
	existing, err := uc.repo.FindActive(ctx, next.EventID, next.PlayerID)
	if err == nil {
		if existing.InstitutionID == next.InstitutionID {
			return existing, nil
		}
		return nil, ErrAttributionAlreadyActive
	}
	if !errors.Is(err, ErrAttributionNotFound) {
		return nil, err
	}
	return uc.repo.CreateAttribution(ctx, next)
}

// Revoke 撤销归属：仅 active 可撤销，写入 revoked_at / revoke_reason。
// 撤销保留历史记录，不改写既有佣金。
func (uc *AttributionUsecase) Revoke(ctx context.Context, id uuid.UUID, reason string) (*EventStudentInstitution, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidAttributionID
	}
	normalized, err := normalizeReason(reason)
	if err != nil {
		return nil, err
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !current.IsActive() {
		return nil, ErrAttributionAlreadyRevoked
	}
	now := time.Now().UTC()
	revoked, err := uc.repo.RevokeAttribution(ctx, id, now, normalized)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(
		ctx, audit.ActionInstitutionAttributionRevoke, attributionTargetTyp, revoked.ID.String(),
		map[string]any{
			"before": attributionAuditView(current),
			"after":  attributionAuditView(revoked),
			"reason": normalized,
		},
	))
	return revoked, nil
}

// ChangeInstitution 原子换机构：事务内撤销旧 active 归属并新建归属（source=admin）。
// 历史归属记录与既有佣金不会被改写。
func (uc *AttributionUsecase) ChangeInstitution(
	ctx context.Context,
	eventID, playerID, institutionID uuid.UUID,
	reason string,
	adminID *uuid.UUID,
) (*EventStudentInstitution, error) {
	normalized, err := normalizeReason(reason)
	if err != nil {
		return nil, err
	}
	if err := uc.validateAssignees(ctx, eventID, playerID, institutionID); err != nil {
		return nil, err
	}
	current, err := uc.repo.FindActive(ctx, eventID, playerID)
	if err != nil {
		return nil, err
	}
	if current.InstitutionID == institutionID {
		return nil, ErrAttributionSameInstitution
	}
	now := time.Now().UTC()
	next := &EventStudentInstitution{
		EventID:          eventID,
		PlayerID:         playerID,
		InstitutionID:    institutionID,
		Source:           SourceAdmin,
		Status:           StatusAttributionActive,
		CreatedByAdminID: resolveAdminID(ctx, adminID),
	}
	created, err := uc.repo.ChangeAttribution(ctx, current.ID, now, normalized, next)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(
		ctx, audit.ActionInstitutionAttributionChange, attributionTargetTyp, created.ID.String(),
		map[string]any{
			"before":                 attributionAuditView(current),
			"after":                  attributionAuditView(created),
			"reason":                 normalized,
			"revoked_attribution_id": current.ID.String(),
		},
	))
	return created, nil
}
