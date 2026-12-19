package material

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 资料类型枚举。
const (
	KindPhoto = "photo"
	KindAudio = "audio"
)

// 文件资料状态枚举。
const (
	StatusActive  = "active"
	StatusDeleted = "deleted"
	StatusCleaned = "cleaned"
)

// 上传根目录环境变量与默认值。
const (
	UploadDirEnv     = "UWUM_UPLOAD_DIR"
	defaultUploadDir = "uploads"
)

// 资料项顺序（与接口完成度 missing 输出顺序保持一致）。
var allMaterialItems = []string{
	"photo",
	"audio",
	"program_name",
	"teacher_name",
	"contact_phone",
	"express_address",
	"work_intro",
	"special_req",
}

// 文本资料长度限制（按 Unicode 字符数）。
const (
	maxProgramNameLen    = 50
	maxTeacherNameLen    = 30
	maxExpressAddressLen = 120
	maxWorkIntroLen      = 500
	maxSpecialReqLen     = 200
	maxContactNoteLen    = 200
)

// 截止状态枚举。
const (
	DeadlineStateOpen   = "open"
	DeadlineStateClosed = "closed"
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// UploadDir 返回上传根目录，优先读取环境变量 UWUM_UPLOAD_DIR。
func UploadDir() string {
	if v := strings.TrimSpace(os.Getenv(UploadDirEnv)); v != "" {
		return v
	}
	return defaultUploadDir
}

// RegistrationForm 是报名文本资料（1:1 关联报名单）。
type RegistrationForm struct {
	RegistrationID uuid.UUID
	ProgramName    *string
	TeacherName    *string
	ExpressAddress *string
	WorkIntro      *string
	SpecialReq     *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// RegistrationMaterial 是报名资料文件记录（证件照 / 舞蹈音频）。
type RegistrationMaterial struct {
	ID                uuid.UUID
	RegistrationID    uuid.UUID
	Kind              string
	Path              string
	OriginalName      string
	SizeBytes         int64
	MimeType          string
	UploadedByUserID  *uuid.UUID
	UploadedByAdminID *uuid.UUID
	Status            string
	UploadedAt        time.Time
	DeletedAt         *time.Time
	CleanedAt         *time.Time
}

// MaterialContact 是资料催收联系记录（只追加）。
type MaterialContact struct {
	ID               uuid.UUID
	RegistrationID   uuid.UUID
	Note             *string
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
}

// MaterialStatus 是 8 项资料的实时完成度。
type MaterialStatus struct {
	Total     int
	Completed int
	Missing   []string
}

// MaterialSnapshot 是报名资料快照。
type MaterialSnapshot struct {
	RegistrationID   uuid.UUID
	ContactPhone     *string
	ProgramName      *string
	TeacherName      *string
	ExpressAddress   *string
	WorkIntro        *string
	SpecialReq       *string
	Photo            *RegistrationMaterial
	Audio            *RegistrationMaterial
	UpdatedAt        *time.Time
	Readonly         bool
	MaterialDeadline *time.Time
	Status           MaterialStatus
}

// MaterialBundle 是仓储侧一次查询返回的资料聚合。
type MaterialBundle struct {
	Form     *RegistrationForm
	Photo    *RegistrationMaterial
	Audio    *RegistrationMaterial
	Contacts []*MaterialContact
}

// TextUpdate 描述本次显式提交的文本资料字段：nil=不修改，空串=清空。
type TextUpdate struct {
	ProgramName    *string
	TeacherName    *string
	ContactPhone   *string
	ExpressAddress *string
	WorkIntro      *string
	SpecialReq     *string
}

// UploadInput 是上传/替换资料的用例输入。
type UploadInput struct {
	RegistrationID    uuid.UUID
	Kind              string
	OriginalName      string
	Data              []byte
	UploadedByUserID  *uuid.UUID
	UploadedByAdminID *uuid.UUID
}

// MaterialUpload 是仓储落盘与落库的输入。
type MaterialUpload struct {
	Material      *RegistrationMaterial
	Content       []byte
	AvatarContent []byte
	AvatarPath    string
	PlayerID      uuid.UUID
}

// CandidateFilter 是催收名单候选集的赛事/组别筛选。
type CandidateFilter struct {
	EventID   *uuid.UUID
	Level     string
	DanceType string
}

// MissingCandidate 是仓储聚合的报名资料候选记录。
type MissingCandidate struct {
	RegistrationID   uuid.UUID
	EventID          uuid.UUID
	EventName        string
	GroupID          uuid.UUID
	Level            string
	DanceType        string
	PlayerNo         string
	PlayerName       string
	ContactPhone     *string
	OrderNo          *string
	Form             *RegistrationForm
	Photo            *RegistrationMaterial
	Audio            *RegistrationMaterial
	MaterialDeadline *time.Time
	LatestContactAt  *time.Time
}

// MissingQuery 是未传齐资料名单查询条件。
type MissingQuery struct {
	Filter        *CandidateFilter
	MissingItem   string
	DeadlineState string
	Offset        int
	Limit         int
	Now           time.Time
}

// MissingItem 是未传齐资料名单条目。
type MissingItem struct {
	RegistrationID    uuid.UUID
	OrderNo           *string
	EventID           uuid.UUID
	EventName         string
	GroupID           uuid.UUID
	Level             string
	DanceType         string
	PlayerNo          string
	PlayerName        string
	ContactPhone      *string
	Completed         int
	Total             int
	MissingItems      []string
	MaterialDeadline  *time.Time
	MaterialUpdatedAt *time.Time
	Contacted         bool
	ContactedAt       *time.Time
}

// MaterialRepo 是报名资料的持久化接口，由 data 层实现。
type MaterialRepo interface {
	// GetMaterialBundle 返回文本资料、当前有效文件与催收历史（倒序）。
	GetMaterialBundle(context.Context, uuid.UUID) (*MaterialBundle, error)
	// SaveMaterialText upsert 文本资料；setContactPhone 为 true 时同步更新报名单联系电话。
	SaveMaterialText(context.Context, uuid.UUID, *RegistrationForm, bool, *string, time.Time) (*RegistrationForm, error)
	// ReplaceMaterial 落盘文件并原子替换当前有效记录；照片会同步更新选手头像副本。
	ReplaceMaterial(context.Context, *MaterialUpload) (*RegistrationMaterial, error)
	ListContacts(context.Context, uuid.UUID) ([]*MaterialContact, error)
	CreateContact(context.Context, *MaterialContact) (*MaterialContact, error)
	// ListCandidates 查询 active 报名并聚合赛事/选手/订单/资料/最近催收信息。
	ListCandidates(context.Context, *CandidateFilter) ([]*MissingCandidate, error)
}

// MaterialUsecase 负责报名资料与资料催收的业务规则。
type MaterialUsecase struct {
	repo          MaterialRepo
	registrations regbiz.RegistrationRepo
	events        eventbiz.EventRepo
	players       playerbiz.PlayerRepo
	settings      systembiz.SettingRepo
	recorder      audit.Recorder
}

// NewMaterialUsecase 创建报名资料用例。
func NewMaterialUsecase(
	repo MaterialRepo,
	registrations regbiz.RegistrationRepo,
	events eventbiz.EventRepo,
	players playerbiz.PlayerRepo,
	settings systembiz.SettingRepo,
	recorder audit.Recorder,
) *MaterialUsecase {
	return &MaterialUsecase{
		repo:          repo,
		registrations: registrations,
		events:        events,
		players:       players,
		settings:      settings,
		recorder:      recorder,
	}
}

// maskPhonePtr 手机号脱敏，空指针返回空串。
func maskPhonePtr(p *string) string {
	if p == nil {
		return ""
	}
	return mask.Phone(*p)
}

// materialFormAuditView 提取文本资料审计摘要。
func materialFormAuditView(form *RegistrationForm, contactPhone *string) map[string]any {
	view := map[string]any{"contact_phone_masked": maskPhonePtr(contactPhone)}
	if form != nil {
		view["program_name"] = form.ProgramName
		view["teacher_name"] = form.TeacherName
		view["express_address"] = form.ExpressAddress
		view["work_intro"] = form.WorkIntro
		view["special_req"] = form.SpecialReq
	}
	return view
}

// materialFileAuditView 提取资料文件审计摘要（不记录原始文件名）。
func materialFileAuditView(m *RegistrationMaterial) map[string]any {
	if m == nil {
		return nil
	}
	return map[string]any{
		"id": m.ID.String(), "kind": m.Kind, "size_bytes": m.SizeBytes,
		"mime_type": m.MimeType, "status": m.Status,
	}
}

// GetMaterialSnapshot 返回报名资料快照与完成度。
func (uc *MaterialUsecase) GetMaterialSnapshot(ctx context.Context, registrationID uuid.UUID) (*MaterialSnapshot, error) {
	reg, event, err := uc.loadRegistrationAndEvent(ctx, registrationID)
	if err != nil {
		return nil, err
	}
	return uc.getMaterialSnapshot(ctx, reg, event)
}

// GetMyMaterialSnapshot 返回小程序本人报名资料快照；非本人按报名不存在处理。
func (uc *MaterialUsecase) GetMyMaterialSnapshot(ctx context.Context, registrationID, userID uuid.UUID) (*MaterialSnapshot, error) {
	reg, event, err := uc.loadOwnedRegistrationAndEvent(ctx, registrationID, userID)
	if err != nil {
		return nil, err
	}
	return uc.getMaterialSnapshot(ctx, reg, event)
}

// getMaterialSnapshot 基于已加载的报名单与赛事组装资料快照。
func (uc *MaterialUsecase) getMaterialSnapshot(ctx context.Context, reg *regbiz.Registration, event *eventbiz.Event) (*MaterialSnapshot, error) {
	bundle, err := uc.repo.GetMaterialBundle(ctx, reg.ID)
	if err != nil {
		return nil, err
	}
	return buildMaterialSnapshot(reg, event, bundle, time.Now().UTC()), nil
}

// UpdateMaterialText 局部更新文本资料；未提交字段保持不变，空串清空。
func (uc *MaterialUsecase) UpdateMaterialText(ctx context.Context, registrationID uuid.UUID, update *TextUpdate) (*MaterialSnapshot, error) {
	reg, event, err := uc.loadRegistrationAndEvent(ctx, registrationID)
	if err != nil {
		return nil, err
	}
	return uc.updateMaterialText(ctx, reg, event, update)
}

// UpdateMyMaterialText 供小程序本人更新文本资料；校验归属、有效状态与截止时间。
func (uc *MaterialUsecase) UpdateMyMaterialText(ctx context.Context, registrationID, userID uuid.UUID, update *TextUpdate) (*MaterialSnapshot, error) {
	reg, event, err := uc.loadOwnedRegistrationAndEvent(ctx, registrationID, userID)
	if err != nil {
		return nil, err
	}
	return uc.updateMaterialText(ctx, reg, event, update)
}

// updateMaterialText 在已校验归属的资料上下文内执行局部文本更新。
func (uc *MaterialUsecase) updateMaterialText(ctx context.Context, reg *regbiz.Registration, event *eventbiz.Event, update *TextUpdate) (*MaterialSnapshot, error) {
	registrationID := reg.ID
	now := time.Now().UTC()
	if err := ensureMaterialEditable(reg, event, now); err != nil {
		return nil, err
	}
	if update == nil {
		update = &TextUpdate{}
	}

	// 全部字段均未提交：直接返回当前快照，不写库、不刷新 updated_at
	if update.ProgramName == nil && update.TeacherName == nil && update.ContactPhone == nil &&
		update.ExpressAddress == nil && update.WorkIntro == nil && update.SpecialReq == nil {
		bundle, err := uc.repo.GetMaterialBundle(ctx, registrationID)
		if err != nil {
			return nil, err
		}
		return buildMaterialSnapshot(reg, event, bundle, now), nil
	}

	programName, err := normalizeMaterialText(update.ProgramName, maxProgramNameLen, "节目名称")
	if err != nil {
		return nil, err
	}
	teacherName, err := normalizeMaterialText(update.TeacherName, maxTeacherNameLen, "指导教师")
	if err != nil {
		return nil, err
	}
	expressAddress, err := normalizeMaterialText(update.ExpressAddress, maxExpressAddressLen, "快递地址")
	if err != nil {
		return nil, err
	}
	workIntro, err := normalizeMaterialText(update.WorkIntro, maxWorkIntroLen, "作品说明")
	if err != nil {
		return nil, err
	}
	specialReq, err := normalizeMaterialText(update.SpecialReq, maxSpecialReqLen, "特殊要求")
	if err != nil {
		return nil, err
	}

	setPhone := update.ContactPhone != nil
	var contactPhone *string
	if setPhone {
		v := strings.TrimSpace(*update.ContactPhone)
		if v != "" {
			if !phonePattern.MatchString(v) {
				return nil, invalidMaterialParam("联系电话必须是 11 位手机号")
			}
			contactPhone = &v
		}
	}

	// 文本资料过滤 settings.sensitive_words（命中直接拦截，不落库）
	if err := uc.checkSensitiveWords(ctx,
		materialTextField{label: "节目名称", value: derefString(programName)},
		materialTextField{label: "指导教师", value: derefString(teacherName)},
		materialTextField{label: "快递地址", value: derefString(expressAddress)},
		materialTextField{label: "作品说明", value: derefString(workIntro)},
		materialTextField{label: "特殊要求", value: derefString(specialReq)},
	); err != nil {
		return nil, err
	}

	bundle, err := uc.repo.GetMaterialBundle(ctx, registrationID)
	if err != nil {
		return nil, err
	}
	form := &RegistrationForm{RegistrationID: registrationID}
	if bundle.Form != nil {
		*form = *bundle.Form
		form.RegistrationID = registrationID
	}
	// 未提交的字段保留原值；提交的字段覆盖为归一化结果（nil 表示清空）
	if update.ProgramName != nil {
		form.ProgramName = programName
	}
	if update.TeacherName != nil {
		form.TeacherName = teacherName
	}
	if update.ExpressAddress != nil {
		form.ExpressAddress = expressAddress
	}
	if update.WorkIntro != nil {
		form.WorkIntro = workIntro
	}
	if update.SpecialReq != nil {
		form.SpecialReq = specialReq
	}
	before := materialFormAuditView(bundle.Form, reg.ContactPhone)
	if _, err := uc.repo.SaveMaterialText(ctx, registrationID, form, setPhone, contactPhone, now); err != nil {
		return nil, err
	}
	afterPhone := reg.ContactPhone
	if setPhone {
		afterPhone = contactPhone
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionMaterialUpdate, "registration", registrationID.String(),
		audit.Change(before, materialFormAuditView(form, afterPhone))))
	return uc.GetMaterialSnapshot(ctx, registrationID)
}

// UploadMaterial 上传/替换证件照或舞蹈音频。
func (uc *MaterialUsecase) UploadMaterial(ctx context.Context, input *UploadInput) (*MaterialSnapshot, error) {
	if input == nil {
		return nil, invalidMaterialParam("上传信息不能为空")
	}
	switch input.Kind {
	case KindPhoto, KindAudio:
	default:
		return nil, ErrInvalidMaterialKind
	}
	reg, event, err := uc.loadRegistrationAndEvent(ctx, input.RegistrationID)
	if err != nil {
		return nil, err
	}
	return uc.uploadMaterial(ctx, reg, event, input)
}

// UploadMyMaterial 供小程序本人上传/替换证件照或舞蹈音频；
// 校验归属、有效状态与截止时间，并记录 uploaded_by_user_id。
func (uc *MaterialUsecase) UploadMyMaterial(ctx context.Context, registrationID, userID uuid.UUID, kind, originalName string, data []byte) (*MaterialSnapshot, error) {
	switch kind {
	case KindPhoto, KindAudio:
	default:
		return nil, ErrInvalidMaterialKind
	}
	reg, event, err := uc.loadOwnedRegistrationAndEvent(ctx, registrationID, userID)
	if err != nil {
		return nil, err
	}
	owner := userID
	return uc.uploadMaterial(ctx, reg, event, &UploadInput{
		RegistrationID:   registrationID,
		Kind:             kind,
		OriginalName:     originalName,
		Data:             data,
		UploadedByUserID: &owner,
	})
}

// uploadMaterial 在已加载的报名上下文内执行文件校验与替换落库。
func (uc *MaterialUsecase) uploadMaterial(ctx context.Context, reg *regbiz.Registration, event *eventbiz.Event, input *UploadInput) (*MaterialSnapshot, error) {
	now := time.Now().UTC()
	if err := ensureMaterialEditable(reg, event, now); err != nil {
		return nil, err
	}
	player, err := uc.players.FindByID(ctx, reg.PlayerID)
	if err != nil {
		return nil, err
	}

	var (
		ext, mimeType string
		avatar        []byte
		avatarPath    string
	)
	fallbackName := "photo"
	switch input.Kind {
	case KindPhoto:
		ext, mimeType, avatar, err = validatePhoto(input.OriginalName, input.Data)
		fallbackName = "photo"
	case KindAudio:
		ext, mimeType, err = validateAudio(input.OriginalName, input.Data)
		fallbackName = "audio.mp3"
	}
	if err != nil {
		return nil, err
	}

	// 服务端随机文件名，避免用户原始文件名落盘与枚举
	fileName := uuid.NewString() + "." + ext
	relPath := "materials/" + reg.EventID.String() + "/" + player.PlayerNo + "/" + fileName
	if input.Kind == KindPhoto {
		avatarPath = "avatars/" + player.PlayerNo + "/" + uuid.NewString() + ".jpg"
	}
	originalName := sanitizeOriginalName(input.OriginalName, fallbackName+"."+ext)
	if input.Kind == KindPhoto && filepath.Ext(originalName) == "" {
		originalName += "." + ext
	}

	var byUser, byAdmin *uuid.UUID
	if input.UploadedByUserID != nil {
		v := *input.UploadedByUserID
		byUser = &v
	}
	if input.UploadedByAdminID != nil {
		v := *input.UploadedByAdminID
		byAdmin = &v
	}
	material := &RegistrationMaterial{
		RegistrationID:    input.RegistrationID,
		Kind:              input.Kind,
		Path:              relPath,
		OriginalName:      originalName,
		SizeBytes:         int64(len(input.Data)),
		MimeType:          mimeType,
		UploadedByUserID:  byUser,
		UploadedByAdminID: byAdmin,
		Status:            StatusActive,
		UploadedAt:        now,
	}
	beforeBundle, _ := uc.repo.GetMaterialBundle(ctx, input.RegistrationID)
	var beforeMaterial *RegistrationMaterial
	if beforeBundle != nil {
		if input.Kind == KindPhoto {
			beforeMaterial = beforeBundle.Photo
		} else {
			beforeMaterial = beforeBundle.Audio
		}
	}
	uploaded, err := uc.repo.ReplaceMaterial(ctx, &MaterialUpload{
		Material:      material,
		Content:       input.Data,
		AvatarContent: avatar,
		AvatarPath:    avatarPath,
		PlayerID:      reg.PlayerID,
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionMaterialUpload, "registration", input.RegistrationID.String(),
		audit.Change(materialFileAuditView(beforeMaterial), materialFileAuditView(uploaded))))
	return uc.GetMaterialSnapshot(ctx, input.RegistrationID)
}

// AddContact 追加一条资料催收记录。
func (uc *MaterialUsecase) AddContact(ctx context.Context, registrationID uuid.UUID, note *string, adminID *uuid.UUID) (*MaterialContact, error) {
	reg, event, err := uc.loadRegistrationAndEvent(ctx, registrationID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := ensureMaterialEditable(reg, event, now); err != nil {
		return nil, err
	}
	var cleaned *string
	if note != nil {
		v := strings.TrimSpace(*note)
		if v != "" {
			if utf8.RuneCountInString(v) > maxContactNoteLen {
				return nil, invalidMaterialParam("催收备注不能超过 200 字")
			}
			cleaned = &v
		}
	}
	contact, err := uc.repo.CreateContact(ctx, &MaterialContact{
		RegistrationID:   registrationID,
		Note:             cleaned,
		CreatedByAdminID: adminID,
		CreatedAt:        now,
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: audit.ActionMaterialContact,
		TargetType: "registration", TargetID: registrationID.String(),
		Detail: audit.Change(nil, map[string]any{
			"contact_id": contact.ID.String(), "note": contact.Note,
		}),
	})
	return contact, nil
}

// ListContacts 查询报名催收历史（按时间倒序）。
func (uc *MaterialUsecase) ListContacts(ctx context.Context, registrationID uuid.UUID) ([]*MaterialContact, error) {
	if _, err := uc.registrations.FindByID(ctx, registrationID); err != nil {
		return nil, err
	}
	return uc.repo.ListContacts(ctx, registrationID)
}

// ListMissingMaterials 查询未传齐资料名单，支持缺失项/截止状态筛选与分页。
func (uc *MaterialUsecase) ListMissingMaterials(ctx context.Context, q *MissingQuery) ([]*MissingItem, int64, error) {
	if q == nil {
		q = &MissingQuery{}
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if q.MissingItem != "" && !isValidMaterialItem(q.MissingItem) {
		return nil, 0, invalidMaterialParam("missing_item 不是合法的资料项：%s", q.MissingItem)
	}
	if q.DeadlineState != "" && q.DeadlineState != DeadlineStateOpen && q.DeadlineState != DeadlineStateClosed {
		return nil, 0, invalidMaterialParam("deadline_state 必须是 open、closed 之一")
	}

	candidates, err := uc.repo.ListCandidates(ctx, q.Filter)
	if err != nil {
		return nil, 0, err
	}
	filtered := make([]*MissingItem, 0, len(candidates))
	for _, c := range candidates {
		status := computeMaterialStatus(c.ContactPhone, c.Form, c.Photo, c.Audio)
		// 催收名单固定包含 photo / audio / program_name 任一缺失的报名
		if !containsItem(status.Missing, "photo") &&
			!containsItem(status.Missing, "audio") &&
			!containsItem(status.Missing, "program_name") {
			continue
		}
		if q.MissingItem != "" && !containsItem(status.Missing, q.MissingItem) {
			continue
		}
		deadlinePassed := c.MaterialDeadline != nil && now.After(*c.MaterialDeadline)
		if q.DeadlineState == DeadlineStateOpen && deadlinePassed {
			continue
		}
		if q.DeadlineState == DeadlineStateClosed && !deadlinePassed {
			continue
		}
		updatedAt := latestCandidateTime(c)
		item := &MissingItem{
			RegistrationID:    c.RegistrationID,
			OrderNo:           c.OrderNo,
			EventID:           c.EventID,
			EventName:         c.EventName,
			GroupID:           c.GroupID,
			Level:             c.Level,
			DanceType:         c.DanceType,
			PlayerNo:          c.PlayerNo,
			PlayerName:        c.PlayerName,
			ContactPhone:      c.ContactPhone,
			Completed:         status.Completed,
			Total:             status.Total,
			MissingItems:      status.Missing,
			MaterialDeadline:  c.MaterialDeadline,
			MaterialUpdatedAt: updatedAt,
			Contacted:         c.LatestContactAt != nil,
			ContactedAt:       c.LatestContactAt,
		}
		filtered = append(filtered, item)
	}

	total := int64(len(filtered))
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	limit := q.Limit
	if limit == 0 {
		limit = 20
	}
	if offset >= len(filtered) {
		return []*MissingItem{}, total, nil
	}
	// Limit < 0 表示导出等非分页场景，返回全部满足条件的记录
	if limit < 0 || offset+limit > len(filtered) {
		return filtered[offset:], total, nil
	}
	return filtered[offset : offset+limit], total, nil
}

// loadRegistrationAndEvent 加载报名单及其所属赛事。
func (uc *MaterialUsecase) loadRegistrationAndEvent(ctx context.Context, registrationID uuid.UUID) (*regbiz.Registration, *eventbiz.Event, error) {
	reg, err := uc.registrations.FindByID(ctx, registrationID)
	if err != nil {
		return nil, nil, err
	}
	event, err := uc.events.FindByID(ctx, reg.EventID)
	if err != nil {
		return nil, nil, err
	}
	return reg, event, nil
}

// loadOwnedRegistrationAndEvent 加载报名单及其所属赛事，并校验归属当前用户。
// 非本人或人工报名（user_id 为空）统一按报名不存在处理，不泄露他人报名存在性。
func (uc *MaterialUsecase) loadOwnedRegistrationAndEvent(ctx context.Context, registrationID, userID uuid.UUID) (*regbiz.Registration, *eventbiz.Event, error) {
	reg, err := uc.registrations.FindByID(ctx, registrationID)
	if err != nil {
		return nil, nil, err
	}
	if userID == uuid.Nil || reg.UserID == nil || *reg.UserID != userID {
		return nil, nil, regbiz.ErrRegistrationNotFound
	}
	event, err := uc.events.FindByID(ctx, reg.EventID)
	if err != nil {
		return nil, nil, err
	}
	return reg, event, nil
}

// ensureMaterialEditable 校验报名为有效状态且未过资料截止时间。
func ensureMaterialEditable(reg *regbiz.Registration, event *eventbiz.Event, now time.Time) error {
	if reg.Status != regbiz.StatusActive {
		return ErrInvalidMaterialStatus
	}
	if event.Timeline.MaterialCheckAt != nil && now.After(*event.Timeline.MaterialCheckAt) {
		return ErrMaterialDeadlinePassed
	}
	return nil
}

// buildMaterialSnapshot 组装资料快照与实时完成度。
func buildMaterialSnapshot(reg *regbiz.Registration, event *eventbiz.Event, bundle *MaterialBundle, now time.Time) *MaterialSnapshot {
	snap := &MaterialSnapshot{
		RegistrationID:   reg.ID,
		ContactPhone:     reg.ContactPhone,
		Photo:            activeMaterial(bundle.Photo, KindPhoto),
		Audio:            activeMaterial(bundle.Audio, KindAudio),
		MaterialDeadline: event.Timeline.MaterialCheckAt,
	}
	if bundle.Form != nil {
		snap.ProgramName = bundle.Form.ProgramName
		snap.TeacherName = bundle.Form.TeacherName
		snap.ExpressAddress = bundle.Form.ExpressAddress
		snap.WorkIntro = bundle.Form.WorkIntro
		snap.SpecialReq = bundle.Form.SpecialReq
	}
	snap.Status = computeMaterialStatus(snap.ContactPhone, bundle.Form, snap.Photo, snap.Audio)
	snap.UpdatedAt = latestBundleTime(bundle)
	if event.Timeline.MaterialCheckAt != nil && now.After(*event.Timeline.MaterialCheckAt) {
		snap.Readonly = true
	}
	return snap
}

// activeMaterial 只返回 active 状态的资料记录。
func activeMaterial(m *RegistrationMaterial, kind string) *RegistrationMaterial {
	if m == nil || m.Kind != kind || m.Status != StatusActive {
		return nil
	}
	return m
}

// EvaluateMaterialStatus 计算 8 项资料完成度，供报名名单导出等跨域查询复用。
func EvaluateMaterialStatus(contactPhone *string, form *RegistrationForm, photo, audio *RegistrationMaterial) MaterialStatus {
	return computeMaterialStatus(contactPhone, form, photo, audio)
}

// computeMaterialStatus 实时计算 8 项资料完成度。
func computeMaterialStatus(contactPhone *string, form *RegistrationForm, photo, audio *RegistrationMaterial) MaterialStatus {
	present := make(map[string]bool, len(allMaterialItems))
	if photo != nil && photo.Status == StatusActive {
		present["photo"] = true
	}
	if audio != nil && audio.Status == StatusActive {
		present["audio"] = true
	}
	if form != nil {
		if conv.NonEmptyString(form.ProgramName) {
			present["program_name"] = true
		}
		if conv.NonEmptyString(form.TeacherName) {
			present["teacher_name"] = true
		}
		if conv.NonEmptyString(form.ExpressAddress) {
			present["express_address"] = true
		}
		if conv.NonEmptyString(form.WorkIntro) {
			present["work_intro"] = true
		}
		if conv.NonEmptyString(form.SpecialReq) {
			present["special_req"] = true
		}
	}
	if conv.NonEmptyString(contactPhone) {
		present["contact_phone"] = true
	}
	status := MaterialStatus{Total: len(allMaterialItems), Missing: make([]string, 0)}
	for _, key := range allMaterialItems {
		if present[key] {
			status.Completed++
		} else {
			status.Missing = append(status.Missing, key)
		}
	}
	return status
}

// latestBundleTime 取文本资料、有效文件与催收记录中较晚的时间。
func latestBundleTime(bundle *MaterialBundle) *time.Time {
	var latest *time.Time
	consider := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if latest == nil || t.After(*latest) {
			v := t
			latest = &v
		}
	}
	if bundle.Form != nil {
		consider(bundle.Form.UpdatedAt)
	}
	if bundle.Photo != nil && bundle.Photo.Status == StatusActive {
		consider(bundle.Photo.UploadedAt)
	}
	if bundle.Audio != nil && bundle.Audio.Status == StatusActive {
		consider(bundle.Audio.UploadedAt)
	}
	if len(bundle.Contacts) > 0 && bundle.Contacts[0] != nil {
		consider(bundle.Contacts[0].CreatedAt)
	}
	return latest
}

// latestCandidateTime 取候选记录中较晚的资料更新时间。
func latestCandidateTime(c *MissingCandidate) *time.Time {
	var latest *time.Time
	consider := func(t *time.Time) {
		if t == nil || t.IsZero() {
			return
		}
		if latest == nil || t.After(*latest) {
			v := *t
			latest = &v
		}
	}
	if c.Form != nil {
		consider(&c.Form.UpdatedAt)
	}
	if c.Photo != nil && c.Photo.Status == StatusActive {
		consider(&c.Photo.UploadedAt)
	}
	if c.Audio != nil && c.Audio.Status == StatusActive {
		consider(&c.Audio.UploadedAt)
	}
	consider(c.LatestContactAt)
	return latest
}

// normalizeMaterialText 归一化文本字段：未提交返回 nil；空白表示清空；超长报错。
func normalizeMaterialText(v *string, maxLen int, field string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*v)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > maxLen {
		return nil, invalidMaterialParam("%s不能超过 %d 字", field, maxLen)
	}
	return &trimmed, nil
}

// sanitizeOriginalName 仅保留文件名部分，防止路径穿越；空名使用兜底名。
func sanitizeOriginalName(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return fallback
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == "/" || name == "" {
		return fallback
	}
	return name
}

func isValidMaterialItem(item string) bool {
	for _, key := range allMaterialItems {
		if key == item {
			return true
		}
	}
	return false
}

func containsItem(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// derefString 返回字符串指针的值，nil 返回空串。
func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
