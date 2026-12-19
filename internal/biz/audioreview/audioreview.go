package audioreview

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/token"
)

// 音频核对来源枚举。
const (
	SourceRegistration = "registration"
	SourceUpload       = "upload"
)

// 批量删除单次上限。
const maxBatchDeleteItems = 500

// token 冲突重试次数。
const maxTokenAttempts = 5

// AudioReviewSession 是音频核对会话领域模型。
type AudioReviewSession struct {
	ID               uuid.UUID
	LinkID           uuid.UUID
	LinkToken        string
	LinkStatus       string
	EventID          *uuid.UUID
	Title            string
	Source           string
	CoverImagePath   *string
	CreatedByAdminID *uuid.UUID
	ItemCount        int
}

// AudioReviewItem 是上传来源的音频条目领域模型。
type AudioReviewItem struct {
	ID               uuid.UUID
	SessionID        uuid.UUID
	GroupName        *string
	EntryNo          *string
	PlayerName       *string
	ProgramName      *string
	OriginalFilename string
	AudioPath        string
	SortOrder        int
	CreatedAt        time.Time
}

// RegistrationEntry 是赛事报名来源的实时音频条目。
type RegistrationEntry struct {
	PlayerName  string
	ProgramName *string
	AudioPath   string
	UpdatedAt   time.Time
}

// UploadItemInput 是上传条目的用例输入。
type UploadItemInput struct {
	SessionID    uuid.UUID
	OriginalName string
	Data         []byte
}

// ItemUpdate 描述条目可选字段更新：nil=不修改，空串=清空。
type ItemUpdate struct {
	GroupName   *string
	EntryNo     *string
	PlayerName  *string
	ProgramName *string
}

// H5AudioReviewEntry 是 H5 免登录列表条目。
type H5AudioReviewEntry struct {
	PlayerName       string
	ProgramName      string
	AudioURL         string
	UpdatedAt        time.Time
	OriginalFilename string
}

// H5AudioReviewResult 是 H5 免登录列表结果。
type H5AudioReviewResult struct {
	EventName string
	Entries   []*H5AudioReviewEntry
}

// AudioReviewRepo 是音频核对的持久化接口，由 data 层实现。
type AudioReviewRepo interface {
	FindSessionByID(context.Context, uuid.UUID) (*AudioReviewSession, error)
	FindSessionByToken(context.Context, string) (*AudioReviewSession, error)
	ListSessions(context.Context, ...biz.ListOption) ([]*AudioReviewSession, error)
	// CreateSession 在同一事务内创建关联 public_links（kind=audio_review）与会话。
	CreateSession(context.Context, *AudioReviewSession) (*AudioReviewSession, error)
	// UpdateSessionToken 更新关联公共链接 token。
	UpdateSessionToken(context.Context, uuid.UUID, string) (*AudioReviewSession, error)
	// DeleteSession 级联删除条目、会话、关联链接与音频目录。
	DeleteSession(context.Context, uuid.UUID) error

	ListItems(context.Context, uuid.UUID) ([]*AudioReviewItem, error)
	FindItem(context.Context, uuid.UUID, uuid.UUID) (*AudioReviewItem, error)
	// UploadItem 落盘音频并写入条目。
	UploadItem(context.Context, *AudioReviewItem, []byte) (*AudioReviewItem, error)
	UpdateItem(context.Context, *AudioReviewItem) (*AudioReviewItem, error)
	// DeleteItems 删除指定条目并清理对应文件，返回实际删除的条目。
	DeleteItems(context.Context, uuid.UUID, []uuid.UUID) ([]*AudioReviewItem, error)
	// ListRegistrationEntries 查询赛事下 active 报名且已上传有效音频的条目。
	ListRegistrationEntries(context.Context, uuid.UUID) ([]*RegistrationEntry, error)
}

// AudioReviewUsecase 负责音频核对会话与条目的业务规则。
type AudioReviewUsecase struct {
	repo     AudioReviewRepo
	events   eventbiz.EventRepo
	recorder audit.Recorder
}

// NewAudioReviewUsecase 创建音频核对用例。
func NewAudioReviewUsecase(repo AudioReviewRepo, events eventbiz.EventRepo, recorder audit.Recorder) *AudioReviewUsecase {
	return &AudioReviewUsecase{repo: repo, events: events, recorder: recorder}
}

// audioReviewSessionAuditView 提取音频核对会话审计摘要（不含链接 token）。
func audioReviewSessionAuditView(s *AudioReviewSession) map[string]any {
	return map[string]any{
		"title": s.Title, "source": s.Source, "event_id": s.EventID,
		"cover_image_path": s.CoverImagePath, "item_count": s.ItemCount,
	}
}

// audioReviewItemAuditView 提取音频条目审计摘要（不记录原始文件名）。
func audioReviewItemAuditView(it *AudioReviewItem) map[string]any {
	if it == nil {
		return nil
	}
	return map[string]any{
		"id": it.ID.String(), "session_id": it.SessionID.String(),
		"group_name": it.GroupName, "entry_no": it.EntryNo,
		"player_name": it.PlayerName, "program_name": it.ProgramName,
		"sort_order": it.SortOrder,
	}
}

// ListSessions 按给定的过滤、排序、分页条件查询音频核对会话列表。
func (uc *AudioReviewUsecase) ListSessions(ctx context.Context, opts ...biz.ListOption) ([]*AudioReviewSession, error) {
	return uc.repo.ListSessions(ctx, opts...)
}

// GetSession 按 ID 查询音频核对会话。
func (uc *AudioReviewUsecase) GetSession(ctx context.Context, id uuid.UUID) (*AudioReviewSession, error) {
	return uc.repo.FindSessionByID(ctx, id)
}

// ListItems 查询会话的音轨条目（按排序序号升序）。
func (uc *AudioReviewUsecase) ListItems(ctx context.Context, sessionID uuid.UUID) ([]*AudioReviewItem, error) {
	if _, err := uc.repo.FindSessionByID(ctx, sessionID); err != nil {
		return nil, err
	}
	return uc.repo.ListItems(ctx, sessionID)
}

// CreateSession 创建音频核对会话：校验标题/来源/赛事，并生成关联公共链接 token（冲突重试）。
func (uc *AudioReviewUsecase) CreateSession(ctx context.Context, s *AudioReviewSession) (*AudioReviewSession, error) {
	if s == nil {
		return nil, invalidAudioReviewParam("音频核对会话信息不能为空")
	}
	title := strings.TrimSpace(s.Title)
	if title == "" {
		return nil, invalidAudioReviewParam("标题不能为空")
	}
	s.Title = title

	switch s.Source {
	case "":
		s.Source = SourceUpload
	case SourceRegistration, SourceUpload:
	default:
		return nil, invalidAudioReviewParam("来源必须是 registration、upload 之一")
	}
	if s.Source == SourceRegistration && s.EventID == nil {
		return nil, invalidAudioReviewParam("赛事来源必须提供 event_id")
	}
	if s.EventID != nil {
		if _, err := uc.events.FindByID(ctx, *s.EventID); err != nil {
			return nil, err
		}
	}
	if s.CoverImagePath != nil {
		v := strings.TrimSpace(*s.CoverImagePath)
		if v == "" {
			s.CoverImagePath = nil
		} else {
			s.CoverImagePath = &v
		}
	}

	s.LinkID = uuid.New()
	for i := 0; i < maxTokenAttempts; i++ {
		token, err := token.Generate()
		if err != nil {
			return nil, err
		}
		s.LinkToken = token
		created, err := uc.repo.CreateSession(ctx, s)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewCreate, "audio_review_session", created.ID.String(),
				audit.Change(nil, audioReviewSessionAuditView(created))))
			return created, nil
		}
		if errors.Is(err, linkbiz.ErrPublicLinkTokenConflict) {
			continue
		}
		return nil, err
	}
	return nil, linkbiz.ErrPublicLinkTokenConflict
}

// UploadItem 上传单条音频：校验文件、解析文件名、分配排序序号并落盘。
func (uc *AudioReviewUsecase) UploadItem(ctx context.Context, input *UploadItemInput) (*AudioReviewItem, error) {
	if input == nil {
		return nil, invalidAudioReviewParam("上传信息不能为空")
	}
	sess, err := uc.repo.FindSessionByID(ctx, input.SessionID)
	if err != nil {
		return nil, err
	}
	if sess.Source != SourceUpload {
		return nil, ErrAudioReviewItemsNotSupported
	}
	originalName := sanitizeItemFilename(input.OriginalName)
	if originalName == "" {
		originalName = "audio.mp3"
	}
	if err := materialbiz.ValidateAudioFile(originalName, input.Data); err != nil {
		return nil, ErrInvalidAudioReviewFile
	}

	groupName, entryNo, playerName, programName := parseAudioFilename(originalName)
	items, err := uc.repo.ListItems(ctx, input.SessionID)
	if err != nil {
		return nil, err
	}
	maxSort := -1
	for _, it := range items {
		if it.SortOrder > maxSort {
			maxSort = it.SortOrder
		}
	}
	audioPath := "audio-review/" + input.SessionID.String() + "/audio_" + uuid.NewString() + ".mp3"
	item := &AudioReviewItem{
		SessionID:        input.SessionID,
		GroupName:        groupName,
		EntryNo:          entryNo,
		PlayerName:       playerName,
		ProgramName:      programName,
		OriginalFilename: originalName,
		AudioPath:        audioPath,
		SortOrder:        maxSort + 1,
		CreatedAt:        time.Now().UTC(),
	}
	uploaded, err := uc.repo.UploadItem(ctx, item, input.Data)
	if err != nil {
		return nil, err
	}
	after := audioReviewItemAuditView(uploaded)
	after["size_bytes"] = len(input.Data)
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewUploadItem, "audio_review_item", uploaded.ID.String(),
		audit.Change(nil, after)))
	return uploaded, nil
}

// UpdateItem 修改上传来源条目的可编辑字段。
func (uc *AudioReviewUsecase) UpdateItem(ctx context.Context, sessionID, itemID uuid.UUID, update *ItemUpdate) (*AudioReviewItem, error) {
	sess, err := uc.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Source != SourceUpload {
		return nil, ErrAudioReviewItemsNotSupported
	}
	item, err := uc.repo.FindItem(ctx, sessionID, itemID)
	if err != nil {
		return nil, err
	}
	before := *item
	if update != nil {
		if update.GroupName != nil {
			item.GroupName = conv.TrimStringPtr(update.GroupName)
		}
		if update.EntryNo != nil {
			item.EntryNo = conv.TrimStringPtr(update.EntryNo)
		}
		if update.PlayerName != nil {
			item.PlayerName = conv.TrimStringPtr(update.PlayerName)
		}
		if update.ProgramName != nil {
			item.ProgramName = conv.TrimStringPtr(update.ProgramName)
		}
	}
	updated, err := uc.repo.UpdateItem(ctx, item)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewUpdateItem, "audio_review_item", updated.ID.String(),
		audit.Change(audioReviewItemAuditView(&before), audioReviewItemAuditView(updated))))
	return updated, nil
}

// DeleteItem 删除单条音频条目并清理文件。
func (uc *AudioReviewUsecase) DeleteItem(ctx context.Context, sessionID, itemID uuid.UUID) error {
	sess, err := uc.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess.Source != SourceUpload {
		return ErrAudioReviewItemsNotSupported
	}
	item, err := uc.repo.FindItem(ctx, sessionID, itemID)
	if err != nil {
		return err
	}
	if _, err := uc.repo.DeleteItems(ctx, sessionID, []uuid.UUID{itemID}); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewDeleteItem, "audio_review_item", itemID.String(),
		audit.Change(audioReviewItemAuditView(item), nil)))
	return nil
}

// BatchDeleteItems 批量删除条目，单次 1~500 条。
func (uc *AudioReviewUsecase) BatchDeleteItems(ctx context.Context, sessionID uuid.UUID, ids []uuid.UUID) (int, error) {
	if len(ids) == 0 {
		return 0, invalidAudioReviewParam("ids 不能为空")
	}
	if len(ids) > maxBatchDeleteItems {
		return 0, invalidAudioReviewParam("单次最多删除 %d 条", maxBatchDeleteItems)
	}
	sess, err := uc.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	if sess.Source != SourceUpload {
		return 0, ErrAudioReviewItemsNotSupported
	}
	deleted, err := uc.repo.DeleteItems(ctx, sessionID, ids)
	if err != nil {
		return 0, err
	}
	itemIDs := make([]string, 0, len(deleted))
	for _, it := range deleted {
		itemIDs = append(itemIDs, it.ID.String())
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewBatchDelete, "audio_review_session", sessionID.String(),
		audit.Change(nil, map[string]any{
			"session_id": sessionID.String(), "deleted_count": len(deleted), "item_ids": itemIDs,
		})))
	return len(deleted), nil
}

// RegenerateToken 重新生成关联链接 token，旧 token 立即失效。
func (uc *AudioReviewUsecase) RegenerateToken(ctx context.Context, sessionID uuid.UUID) (*AudioReviewSession, error) {
	if _, err := uc.repo.FindSessionByID(ctx, sessionID); err != nil {
		return nil, err
	}
	for i := 0; i < maxTokenAttempts; i++ {
		token, err := token.Generate()
		if err != nil {
			return nil, err
		}
		updated, err := uc.repo.UpdateSessionToken(ctx, sessionID, token)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewRegenerate, "audio_review_session", updated.ID.String(),
				audit.Change(nil, map[string]any{"session_id": updated.ID.String(), "token_regenerated": true})))
			return updated, nil
		}
		if errors.Is(err, linkbiz.ErrPublicLinkTokenConflict) {
			continue
		}
		return nil, err
	}
	return nil, linkbiz.ErrPublicLinkTokenConflict
}

// DeleteSession 删除会话及其条目、关联链接与文件。
func (uc *AudioReviewUsecase) DeleteSession(ctx context.Context, sessionID uuid.UUID) error {
	sess, err := uc.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := uc.repo.DeleteSession(ctx, sessionID); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAudioReviewDelete, "audio_review_session", sessionID.String(),
		audit.Change(audioReviewSessionAuditView(sess), nil)))
	return nil
}

// GetH5AudioReview 按免登录 token 查询音频核对列表。
func (uc *AudioReviewUsecase) GetH5AudioReview(ctx context.Context, token, keyword string) (*H5AudioReviewResult, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrAudioReviewSessionNotFound
	}
	sess, err := uc.repo.FindSessionByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	if sess.LinkStatus != "" && sess.LinkStatus != linkbiz.StatusActive {
		return nil, ErrAudioReviewLinkDisabled
	}
	keyword = strings.TrimSpace(keyword)

	switch sess.Source {
	case SourceRegistration:
		if sess.EventID == nil {
			return nil, ErrAudioReviewSessionNotFound
		}
		event, err := uc.events.FindByID(ctx, *sess.EventID)
		if err != nil {
			return nil, err
		}
		eventName := strings.TrimSpace(event.Name)
		if eventName == "" {
			eventName = sess.Title
		}
		regEntries, err := uc.repo.ListRegistrationEntries(ctx, *sess.EventID)
		if err != nil {
			return nil, err
		}
		entries := make([]*H5AudioReviewEntry, 0, len(regEntries))
		kwLower := strings.ToLower(keyword)
		for _, e := range regEntries {
			// 赛事报名来源 keyword 只按选手姓名匹配
			if kwLower != "" && !strings.Contains(strings.ToLower(e.PlayerName), kwLower) {
				continue
			}
			entries = append(entries, &H5AudioReviewEntry{
				PlayerName:  e.PlayerName,
				ProgramName: conv.DerefString(e.ProgramName),
				AudioURL:    staticAudioURL(e.AudioPath),
				UpdatedAt:   e.UpdatedAt,
			})
		}
		// 默认按最近上传/更新时间倒序
		sort.SliceStable(entries, func(i, j int) bool {
			if !entries[i].UpdatedAt.Equal(entries[j].UpdatedAt) {
				return entries[i].UpdatedAt.After(entries[j].UpdatedAt)
			}
			if entries[i].PlayerName != entries[j].PlayerName {
				return entries[i].PlayerName < entries[j].PlayerName
			}
			return entries[i].AudioURL < entries[j].AudioURL
		})
		return &H5AudioReviewResult{EventName: eventName, Entries: entries}, nil

	case SourceUpload:
		items, err := uc.repo.ListItems(ctx, sess.ID)
		if err != nil {
			return nil, err
		}
		entries := make([]*H5AudioReviewEntry, 0, len(items))
		kwLower := strings.ToLower(keyword)
		for _, it := range items {
			playerName := conv.DerefString(it.PlayerName)
			programName := conv.DerefString(it.ProgramName)
			if kwLower != "" {
				hit := strings.Contains(strings.ToLower(playerName), kwLower) ||
					strings.Contains(strings.ToLower(programName), kwLower) ||
					strings.Contains(strings.ToLower(it.OriginalFilename), kwLower)
				if !hit {
					continue
				}
			}
			entries = append(entries, &H5AudioReviewEntry{
				PlayerName:       playerName,
				ProgramName:      programName,
				AudioURL:         staticAudioURL(it.AudioPath),
				UpdatedAt:        it.CreatedAt,
				OriginalFilename: it.OriginalFilename,
			})
		}
		// 上传来源按原始文件名自然排序（数字段按数值比较，无文件名排最后）
		sort.SliceStable(entries, func(i, j int) bool {
			return naturalLess(entries[i].OriginalFilename, entries[j].OriginalFilename)
		})
		return &H5AudioReviewResult{EventName: sess.Title, Entries: entries}, nil
	default:
		return nil, ErrAudioReviewSessionNotFound
	}
}

// parseAudioFilename 解析「组别-编号-姓名-节目名.mp3」文件名。
// 段数不足 4 时整段作为姓名，其余字段留空；节目名取第 4 段之后的全部内容并去掉首尾《》。
func parseAudioFilename(filename string) (groupName, entryNo, playerName, programName *string) {
	base := sanitizeItemFilename(filename)
	if base == "" {
		return nil, nil, nil, nil
	}
	if strings.HasSuffix(strings.ToLower(base), ".mp3") {
		base = base[:len(base)-4]
	}
	normalized := dashReplacer.Replace(base)
	parts := strings.Split(normalized, "-")
	if len(parts) < 4 {
		v := strings.TrimSpace(base)
		if v == "" {
			return nil, nil, nil, nil
		}
		return nil, nil, &v, nil
	}
	groupName = conv.TrimStringPtr(&parts[0])
	entryNo = conv.TrimStringPtr(&parts[1])
	playerName = conv.TrimStringPtr(&parts[2])
	program := strings.TrimSpace(strings.Join(parts[3:], "-"))
	program = strings.TrimSpace(strings.TrimPrefix(program, "《"))
	program = strings.TrimSpace(strings.TrimSuffix(program, "》"))
	if program != "" {
		programName = &program
	}
	return groupName, entryNo, playerName, programName
}

// dashReplacer 将全角连字符与各类破折号统一为 ASCII 连字符。
var dashReplacer = strings.NewReplacer(
	"－", "-", // 全角连字符
	"—", "-", // 长破折号
	"–", "-", // en dash
	"−", "-", // 数学减号
	"‐", "-",
	"‑", "-",
	"‒", "-",
	"―", "-",
)

// sanitizeItemFilename 仅保留 basename，防止路径穿越。
func sanitizeItemFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == "/" || name == "" {
		return ""
	}
	return name
}

func staticAudioURL(path string) string {
	if path == "" {
		return ""
	}
	return "/static/" + path
}

// naturalLess 自然排序比较：数字段按数值比较，空字符串排在最后。
func naturalLess(a, b string) bool {
	if a == "" && b == "" {
		return false
	}
	if a == "" {
		return false
	}
	if b == "" {
		return true
	}
	la, lb := strings.ToLower(a), strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		ca, cb := la[ia], lb[ib]
		da := ca >= '0' && ca <= '9'
		db := cb >= '0' && cb <= '9'
		if da && db {
			ja, jb := ia, ib
			for ja < len(la) && la[ja] >= '0' && la[ja] <= '9' {
				ja++
			}
			for jb < len(lb) && lb[jb] >= '0' && lb[jb] <= '9' {
				jb++
			}
			na := strings.TrimLeft(la[ia:ja], "0")
			nb := strings.TrimLeft(lb[ib:jb], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			ia, ib = ja, jb
			continue
		}
		if ca != cb {
			return ca < cb
		}
		ia++
		ib++
	}
	return len(la) < len(lb)
}
