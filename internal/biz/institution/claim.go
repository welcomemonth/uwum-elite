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
	"go.einride.tech/aip/filtering"
)

// 认领申请状态枚举，与数据库 institution_student_claims.status 保持一致。
const (
	ClaimStatusPending  = "pending"
	ClaimStatusApproved = "approved"
	ClaimStatusRejected = "rejected"
	ClaimStatusCanceled = "canceled"
)

const (
	maxClaimPlayerNameRunes   = 100
	maxClaimRejectReasonRunes = 500
	claimTargetType           = "institution_student_claim"
)

// InstitutionStudentClaim 是机构申请学生（后台审核）领域模型（DO）。
type InstitutionStudentClaim struct {
	ID                 uuid.UUID
	InstitutionID      uuid.UUID
	EventID            uuid.UUID
	PlayerID           uuid.UUID
	NameSnapshot       string
	Status             string
	AppliedByAccountID uuid.UUID
	ReviewedByAdminID  *uuid.UUID
	ReviewedAt         *time.Time
	RejectReason       *string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// IsPending 判断申请是否处于待审核状态。
func (c *InstitutionStudentClaim) IsPending() bool {
	return c != nil && c.Status == ClaimStatusPending
}

// ApplyInstitutionStudentClaimInput 是机构端提交认领申请的输入。
type ApplyInstitutionStudentClaimInput struct {
	InstitutionID uuid.UUID
	AccountID     uuid.UUID
	EventID       uuid.UUID
	PlayerName    string
	IDCard        string
	IDType        string
}

// InstitutionStudentClaimRepo 是认领申请的持久化接口，由 data 层实现。
type InstitutionStudentClaimRepo interface {
	FindByID(context.Context, uuid.UUID) (*InstitutionStudentClaim, error)
	// ListClaims 按 ListOption 查询全部申请（后台列表）。
	ListClaims(context.Context, ...biz.ListOption) ([]*InstitutionStudentClaim, error)
	// ListByInstitution 按机构查询申请，可按状态、赛事过滤并分页。
	ListByInstitution(ctx context.Context, institutionID uuid.UUID, status string, eventID *uuid.UUID, limit, offset int) ([]*InstitutionStudentClaim, error)
	// CreateClaim 新增 pending 申请；触发 uq_claims_pending 时映射为 ErrInstitutionClaimAlreadyPending。
	CreateClaim(context.Context, *InstitutionStudentClaim) (*InstitutionStudentClaim, error)
	// CancelClaim 仅将属于该机构的 pending 申请置为 canceled。
	CancelClaim(ctx context.Context, id, institutionID uuid.UUID, now time.Time) (*InstitutionStudentClaim, error)
	// ApproveClaim 仅将 pending 申请置为 approved，写入审核管理员与时间。
	ApproveClaim(ctx context.Context, id uuid.UUID, adminID *uuid.UUID, reviewedAt time.Time) (*InstitutionStudentClaim, error)
	// RejectClaim 仅将 pending 申请置为 rejected，写入审核管理员、时间与驳回原因。
	RejectClaim(ctx context.Context, id uuid.UUID, adminID *uuid.UUID, reviewedAt time.Time, reason string) (*InstitutionStudentClaim, error)
	// RunInTx 在数据库事务中执行 fn；回调返回错误时整体回滚。
	// 事务通过 ctx 传递，同一回调内的仓储操作自动加入该事务。
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// InstitutionStudentClaimUsecase 负责机构申请学生、取消、列表与后台审核。
type InstitutionStudentClaimUsecase struct {
	repo         InstitutionStudentClaimRepo
	accounts     *InstitutionAccountUsecase
	events       eventbiz.EventRepo
	players      *playerbiz.PlayerUsecase
	attributions *AttributionUsecase
	backfiller   CommissionBackfiller
	recorder     audit.Recorder
}

// NewInstitutionStudentClaimUsecase 创建认领申请用例。
func NewInstitutionStudentClaimUsecase(
	repo InstitutionStudentClaimRepo,
	accounts *InstitutionAccountUsecase,
	events eventbiz.EventRepo,
	players *playerbiz.PlayerUsecase,
	attributions *AttributionUsecase,
	backfiller CommissionBackfiller,
	recorder audit.Recorder,
) *InstitutionStudentClaimUsecase {
	if backfiller == nil {
		backfiller = NoopCommissionBackfiller{}
	}
	return &InstitutionStudentClaimUsecase{
		repo:         repo,
		accounts:     accounts,
		events:       events,
		players:      players,
		attributions: attributions,
		backfiller:   backfiller,
		recorder:     recorder,
	}
}

// ValidClaimStatus 判断状态值是否属于合法枚举。
func ValidClaimStatus(status string) bool {
	switch status {
	case ClaimStatusPending, ClaimStatusApproved, ClaimStatusRejected, ClaimStatusCanceled:
		return true
	default:
		return false
	}
}

func claimAuditView(c *InstitutionStudentClaim) map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{
		"id":                    c.ID.String(),
		"institution_id":        c.InstitutionID.String(),
		"event_id":              c.EventID.String(),
		"player_id":             c.PlayerID.String(),
		"name_snapshot":         c.NameSnapshot,
		"status":                c.Status,
		"applied_by_account_id": c.AppliedByAccountID.String(),
		"reviewed_by_admin_id":  uuidPtrString(c.ReviewedByAdminID),
		"reviewed_at":           c.ReviewedAt,
		"reject_reason":         c.RejectReason,
	}
}

// emitClaimAudit 写入审计日志（失败不阻断主流程）。
func (uc *InstitutionStudentClaimUsecase) emitClaimAudit(ctx context.Context, action string, entry audit.Entry) {
	if entry.AdminID == nil {
		if id := resolveAdminID(ctx, nil); id != nil {
			entry.AdminID = id
		}
	}
	audit.Emit(ctx, uc.recorder, entry)
}

// Apply 机构提交认领申请：
//  1. 校验操作账号归属本机构且账号、机构均处于 active；
//  2. 校验赛事存在且未下架；
//  3. 复用 PlayerUsecase 证件号标准化 + HMAC 检索匹配已有选手档案，
//     未建档返回 ErrInstitutionClaimPlayerNotRegistered；
//     姓名规则：提交姓名与档案姓名去除首尾空白后必须完全一致（区分大小写）；
//  4. 写入 pending 申请，待审核唯一约束冲突返回 ErrInstitutionClaimAlreadyPending。
func (uc *InstitutionStudentClaimUsecase) Apply(ctx context.Context, in *ApplyInstitutionStudentClaimInput) (*InstitutionStudentClaim, error) {
	if in == nil {
		return nil, invalidClaimParam("认领申请信息不能为空")
	}
	if in.InstitutionID == uuid.Nil || in.AccountID == uuid.Nil || in.EventID == uuid.Nil {
		return nil, invalidClaimParam("机构 ID、操作账号 ID 与赛事 ID 不能为空")
	}
	name := strings.TrimSpace(in.PlayerName)
	if name == "" {
		return nil, invalidClaimParam("选手姓名不能为空")
	}
	if utf8.RuneCountInString(name) > maxClaimPlayerNameRunes {
		return nil, invalidClaimParam("选手姓名不能超过 %d 字", maxClaimPlayerNameRunes)
	}
	idCard := strings.TrimSpace(in.IDCard)
	if idCard == "" {
		return nil, invalidClaimParam("证件号不能为空")
	}
	idType := strings.TrimSpace(in.IDType)
	if idType == "" {
		idType = playerbiz.IDTypeIDCard
	}
	switch idType {
	case playerbiz.IDTypeIDCard, playerbiz.IDTypePassport, playerbiz.IDTypeHKMacau, playerbiz.IDTypeOther:
	default:
		return nil, invalidClaimParam("证件类型不合法")
	}

	// 操作账号必须属于本机构，且账号与机构均处于 active 状态
	acct, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, in.AccountID, in.InstitutionID)
	if err != nil {
		return nil, err
	}

	// 仅已结束（finished）的赛事可申请认领
	ev, err := uc.events.FindByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	if ev.Status != eventbiz.EventStatusFinished {
		return nil, ErrInstitutionClaimEventNotAvailable
	}

	// 按证件号标准化 + HMAC 哈希检索已有选手档案，再校验姓名
	player, err := uc.players.FindPlayerByIdCard(ctx, idCard, idType)
	if err != nil {
		if errors.Is(err, playerbiz.ErrPlayerNotFound) {
			return nil, ErrInstitutionClaimPlayerNotRegistered
		}
		return nil, err
	}
	if strings.TrimSpace(player.Name) != name {
		return nil, ErrInstitutionClaimPlayerNameMismatch
	}
	if player.MergedInto != nil {
		return nil, ErrInstitutionClaimPlayerMerged
	}

	created, err := uc.repo.CreateClaim(ctx, &InstitutionStudentClaim{
		InstitutionID:      in.InstitutionID,
		EventID:            in.EventID,
		PlayerID:           player.ID,
		NameSnapshot:       name,
		Status:             ClaimStatusPending,
		AppliedByAccountID: acct.ID,
	})
	if err != nil {
		return nil, err
	}
	uc.emitClaimAudit(ctx, audit.ActionInstitutionClaimApply, audit.NewEntry(
		ctx, audit.ActionInstitutionClaimApply, claimTargetType, created.ID.String(),
		audit.Change(nil, claimAuditView(created)),
	))
	return created, nil
}

// Cancel 机构取消本机构的 pending 申请；仅 pending 可取消。
func (uc *InstitutionStudentClaimUsecase) Cancel(ctx context.Context, institutionID, accountID, claimID uuid.UUID) (*InstitutionStudentClaim, error) {
	if claimID == uuid.Nil {
		return nil, ErrInvalidInstitutionClaimID
	}
	if institutionID == uuid.Nil || accountID == uuid.Nil {
		return nil, invalidClaimParam("机构 ID 与操作账号不能为空")
	}
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	claim, err := uc.repo.FindByID(ctx, claimID)
	if err != nil {
		return nil, err
	}
	if claim.InstitutionID != institutionID {
		return nil, ErrInstitutionClaimNotFound
	}
	if !claim.IsPending() {
		return nil, ErrInstitutionClaimNotPending
	}
	updated, err := uc.repo.CancelClaim(ctx, claimID, institutionID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	uc.emitClaimAudit(ctx, audit.ActionInstitutionClaimCancel, audit.NewEntry(
		ctx, audit.ActionInstitutionClaimCancel, claimTargetType, updated.ID.String(),
		audit.Change(claimAuditView(claim), claimAuditView(updated)),
	))
	return updated, nil
}

// GetForInstitution 机构查询本机构认领申请详情。
func (uc *InstitutionStudentClaimUsecase) GetForInstitution(ctx context.Context, institutionID, accountID, claimID uuid.UUID) (*InstitutionStudentClaim, error) {
	if claimID == uuid.Nil {
		return nil, ErrInvalidInstitutionClaimID
	}
	if institutionID == uuid.Nil || accountID == uuid.Nil {
		return nil, invalidClaimParam("机构 ID 与操作账号不能为空")
	}
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	claim, err := uc.repo.FindByID(ctx, claimID)
	if err != nil {
		return nil, err
	}
	if claim.InstitutionID != institutionID {
		return nil, ErrInstitutionClaimNotFound
	}
	return claim, nil
}

// ListForInstitution 机构分页查询本机构认领申请，可按状态与赛事过滤。
func (uc *InstitutionStudentClaimUsecase) ListForInstitution(
	ctx context.Context,
	institutionID, accountID uuid.UUID,
	status string,
	eventID *uuid.UUID,
	limit, offset int,
) ([]*InstitutionStudentClaim, error) {
	if institutionID == uuid.Nil || accountID == uuid.Nil {
		return nil, invalidClaimParam("机构 ID 与操作账号不能为空")
	}
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	status = strings.TrimSpace(status)
	if status != "" && !ValidClaimStatus(status) {
		return nil, invalidClaimParam("认领申请状态不合法")
	}
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	return uc.repo.ListByInstitution(ctx, institutionID, status, eventID, limit, offset)
}

// ListClaimableEvents 查询机构可发起认领的赛事（仅已结束赛事）。
func (uc *InstitutionStudentClaimUsecase) ListClaimableEvents(ctx context.Context, limit int) ([]*eventbiz.Event, error) {
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("status", filtering.TypeString),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilterString(`status="finished"`, declarations)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	return uc.events.ListEvents(ctx, biz.ListFilter(filter), biz.ListLimit(limit))
}

// ListAll 后台按 ListOption 查询全部认领申请。
func (uc *InstitutionStudentClaimUsecase) ListAll(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionStudentClaim, error) {
	return uc.repo.ListClaims(ctx, opts...)
}

// Get 后台按 ID 查询认领申请详情。
func (uc *InstitutionStudentClaimUsecase) Get(ctx context.Context, id uuid.UUID) (*InstitutionStudentClaim, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionClaimID
	}
	return uc.repo.FindByID(ctx, id)
}

// Approve 后台审核通过认领申请。
// 同一事务内：条件更新 claim pending -> approved；调用 T04 AttributionUsecase.CreateClaimApproved
// 写入/复用 active 归属（source=claim_approved, claim_id）；调用佣金补建钩子。
// 已有其他机构 active 归属返回 ErrInstitutionClaimAttributionConflict 并回滚；
// 同机构已有 active 归属则幂等成功且 claim 置 approved。
func (uc *InstitutionStudentClaimUsecase) Approve(ctx context.Context, id uuid.UUID, adminID *uuid.UUID) (*InstitutionStudentClaim, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionClaimID
	}
	claim, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !claim.IsPending() {
		return nil, ErrInstitutionClaimNotPending
	}
	admin := resolveAdminID(ctx, adminID)
	now := time.Now().UTC()
	var updated *InstitutionStudentClaim
	var attribution *EventStudentInstitution

	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		approved, err := uc.repo.ApproveClaim(txCtx, claim.ID, admin, now)
		if err != nil {
			return err
		}
		attr, err := uc.attributions.CreateClaimApproved(
			txCtx, claim.EventID, claim.PlayerID, claim.InstitutionID, claim.ID, admin,
		)
		if err != nil {
			switch {
			case errors.Is(err, ErrAttributionAlreadyActive):
				return ErrInstitutionClaimAttributionConflict
			case errors.Is(err, ErrAttributionEventNotAvailable):
				return ErrInstitutionClaimEventNotAvailable
			case errors.Is(err, ErrAttributionPlayerMerged):
				return ErrInstitutionClaimPlayerMerged
			default:
				return err
			}
		}
		if err := uc.backfiller.BackfillPaidOrderCommissions(
			txCtx, claim.EventID, claim.PlayerID, claim.InstitutionID, attr.ID,
		); err != nil {
			return err
		}
		updated = approved
		attribution = attr
		return nil
	})
	if err != nil {
		return nil, err
	}
	entry := audit.NewEntry(ctx, audit.ActionInstitutionClaimApprove, claimTargetType, updated.ID.String(),
		map[string]any{
			"before":             claimAuditView(claim),
			"after":              claimAuditView(updated),
			"attribution_id":     attribution.ID.String(),
			"attribution_source": attribution.Source,
			"attribution_reused": attribution.Source != SourceClaimApproved ||
				attribution.ClaimID == nil || *attribution.ClaimID != claim.ID,
		})
	if entry.AdminID == nil && admin != nil {
		entry.AdminID = admin
	}
	audit.Emit(ctx, uc.recorder, entry)
	return updated, nil
}

// Reject 后台驳回认领申请，仅 pending 可驳回，必须填写驳回原因。
func (uc *InstitutionStudentClaimUsecase) Reject(ctx context.Context, id uuid.UUID, adminID *uuid.UUID, reason string) (*InstitutionStudentClaim, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionClaimID
	}
	normalized := strings.TrimSpace(reason)
	if normalized == "" {
		return nil, invalidClaimParam("驳回原因不能为空")
	}
	if utf8.RuneCountInString(normalized) > maxClaimRejectReasonRunes {
		return nil, invalidClaimParam("驳回原因不能超过 %d 字", maxClaimRejectReasonRunes)
	}
	claim, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !claim.IsPending() {
		return nil, ErrInstitutionClaimNotPending
	}
	admin := resolveAdminID(ctx, adminID)
	now := time.Now().UTC()
	rejected, err := uc.repo.RejectClaim(ctx, id, admin, now, normalized)
	if err != nil {
		return nil, err
	}
	entry := audit.NewEntry(ctx, audit.ActionInstitutionClaimReject, claimTargetType, rejected.ID.String(),
		map[string]any{
			"before": claimAuditView(claim),
			"after":  claimAuditView(rejected),
			"reason": normalized,
		})
	if entry.AdminID == nil && admin != nil {
		entry.AdminID = admin
	}
	audit.Emit(ctx, uc.recorder, entry)
	return rejected, nil
}
