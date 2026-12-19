package data

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	audiobiz "github.com/welcomemonth/uwum-elite/internal/biz/audioreview"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/audioreviewitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/audioreviewsession"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/materialcontact"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationform"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/filestore"
)

// toBizAudioReviewSession 将 Ent 的音频核对会话 PO 转换为领域模型 DO。
func toBizAudioReviewSession(po *ent.AudioReviewSession) *audiobiz.AudioReviewSession {
	if po == nil {
		return nil
	}
	return &audiobiz.AudioReviewSession{
		ID:               po.ID,
		LinkID:           po.LinkID,
		EventID:          po.EventID,
		Title:            po.Title,
		Source:           po.Source,
		CoverImagePath:   po.CoverImagePath,
		CreatedByAdminID: po.CreatedByAdminID,
	}
}

// toBizAudioReviewItem 将 Ent 的音频条目 PO 转换为领域模型 DO。
func toBizAudioReviewItem(po *ent.AudioReviewItem) *audiobiz.AudioReviewItem {
	if po == nil {
		return nil
	}
	return &audiobiz.AudioReviewItem{
		ID:               po.ID,
		SessionID:        po.SessionID,
		GroupName:        po.GroupName,
		EntryNo:          po.EntryNo,
		PlayerName:       po.PlayerName,
		ProgramName:      po.ProgramName,
		OriginalFilename: po.OriginalFilename,
		AudioPath:        po.AudioPath,
		SortOrder:        po.SortOrder,
		CreatedAt:        po.CreatedAt,
	}
}

// mapAudioReviewLinkError 将公共链接唯一约束冲突映射为 token 冲突领域错误。
func mapAudioReviewLinkError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	if strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "public_links") {
		return linkbiz.ErrPublicLinkTokenConflict
	}
	return err
}

// audioReviewRepo 实现 audiobiz.AudioReviewRepo。
type audioReviewRepo struct {
	data      *Data
	uploadDir string
}

// NewAudioReviewRepo 创建音频核对仓储，返回接口类型以保持依赖倒置。
func NewAudioReviewRepo(data *Data) audiobiz.AudioReviewRepo {
	return &audioReviewRepo{data: data, uploadDir: materialbiz.UploadDir()}
}

// fillSession 回填关联公共链接 token/状态与条目数。
func (r *audioReviewRepo) fillSession(ctx context.Context, po *ent.AudioReviewSession) (*audiobiz.AudioReviewSession, error) {
	s := toBizAudioReviewSession(po)
	linkPO, err := r.data.db.PublicLink.Query().Where(publiclink.IDEQ(po.LinkID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		s.LinkToken = linkPO.Token
		s.LinkStatus = linkPO.Status
	}
	count, err := r.data.db.AudioReviewItem.Query().
		Where(audioreviewitem.SessionIDEQ(po.ID)).
		Count(ctx)
	if err != nil {
		return nil, err
	}
	s.ItemCount = count
	return s, nil
}

// FindSessionByID 按 ID 查询音频核对会话。
func (r *audioReviewRepo) FindSessionByID(ctx context.Context, id uuid.UUID) (*audiobiz.AudioReviewSession, error) {
	po, err := r.data.db.AudioReviewSession.Query().
		Where(audioreviewsession.IDEQ(id)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewSessionNotFound
		}
		return nil, err
	}
	return r.fillSession(ctx, po)
}

// FindSessionByToken 按公共链接 token 查询音频核对会话（包含已停用链接，由业务层判断状态）。
func (r *audioReviewRepo) FindSessionByToken(ctx context.Context, token string) (*audiobiz.AudioReviewSession, error) {
	linkPO, err := r.data.db.PublicLink.Query().
		Where(
			publiclink.TokenEQ(token),
			publiclink.KindEQ(linkbiz.KindAudioReview),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewSessionNotFound
		}
		return nil, err
	}
	po, err := r.data.db.AudioReviewSession.Query().
		Where(audioreviewsession.LinkIDEQ(linkPO.ID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewSessionNotFound
		}
		return nil, err
	}
	s := toBizAudioReviewSession(po)
	s.LinkToken = linkPO.Token
	s.LinkStatus = linkPO.Status
	count, err := r.data.db.AudioReviewItem.Query().
		Where(audioreviewitem.SessionIDEQ(po.ID)).
		Count(ctx)
	if err != nil {
		return nil, err
	}
	s.ItemCount = count
	return s, nil
}

// ListSessions 按 biz 层传入的 ListOption 查询会话列表。
func (r *audioReviewRepo) ListSessions(ctx context.Context, opts ...biz.ListOption) ([]*audiobiz.AudioReviewSession, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.AudioReviewSession.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy), audioreviewsession.ByID(sql.OrderDesc())).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*audiobiz.AudioReviewSession, 0, len(pos))
	for _, po := range pos {
		s, err := r.fillSession(ctx, po)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// CreateSession 在同一事务内创建关联 public_links（kind=audio_review）与会话。
func (r *audioReviewRepo) CreateSession(ctx context.Context, s *audiobiz.AudioReviewSession) (*audiobiz.AudioReviewSession, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	title := s.Title
	linkPO, err := tx.PublicLink.Create().
		SetToken(s.LinkToken).
		SetKind(linkbiz.KindAudioReview).
		SetTitle(title).
		SetAuthPolicy(linkbiz.AuthPolicyNone).
		SetStatus(linkbiz.StatusActive).
		SetNillableCreatedByAdminID(s.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapAudioReviewLinkError(err)
	}
	sessPO, err := tx.AudioReviewSession.Create().
		SetLinkID(linkPO.ID).
		SetNillableEventID(s.EventID).
		SetTitle(s.Title).
		SetSource(s.Source).
		SetNillableCoverImagePath(s.CoverImagePath).
		SetNillableCreatedByAdminID(s.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	created := toBizAudioReviewSession(sessPO)
	created.LinkToken = linkPO.Token
	created.LinkStatus = linkPO.Status
	return created, nil
}

// UpdateSessionToken 更新关联公共链接的 token。
func (r *audioReviewRepo) UpdateSessionToken(ctx context.Context, sessionID uuid.UUID, token string) (*audiobiz.AudioReviewSession, error) {
	po, err := r.data.db.AudioReviewSession.Query().
		Where(audioreviewsession.IDEQ(sessionID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewSessionNotFound
		}
		return nil, err
	}
	linkPO, err := r.data.db.PublicLink.UpdateOneID(po.LinkID).
		SetToken(token).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewSessionNotFound
		}
		return nil, mapAudioReviewLinkError(err)
	}
	s := toBizAudioReviewSession(po)
	s.LinkToken = linkPO.Token
	s.LinkStatus = linkPO.Status
	count, err := r.data.db.AudioReviewItem.Query().
		Where(audioreviewitem.SessionIDEQ(po.ID)).
		Count(ctx)
	if err != nil {
		return nil, err
	}
	s.ItemCount = count
	return s, nil
}

// DeleteSession 级联删除条目、会话、关联公共链接与音频目录。
func (r *audioReviewRepo) DeleteSession(ctx context.Context, sessionID uuid.UUID) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.AudioReviewSession.Query().
		Where(audioreviewsession.IDEQ(sessionID)).
		Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return audiobiz.ErrAudioReviewSessionNotFound
		}
		return err
	}
	if _, err := tx.AudioReviewItem.Delete().
		Where(audioreviewitem.SessionIDEQ(sessionID)).
		Exec(ctx); err != nil {
		rollback()
		return err
	}
	if err := tx.AudioReviewSession.DeleteOneID(sessionID).Exec(ctx); err != nil {
		rollback()
		return err
	}
	if err := tx.PublicLink.DeleteOneID(po.LinkID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
		rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// 删除音频目录 uploads/audio-review/{session_id}/
	dir, err := filestore.SafeJoin(r.uploadDir, filepath.ToSlash(filepath.Join("audio-review", sessionID.String())))
	if err == nil {
		_ = os.RemoveAll(dir)
	}
	return nil
}

// ListItems 查询会话音频条目（按排序序号、创建时间升序）。
func (r *audioReviewRepo) ListItems(ctx context.Context, sessionID uuid.UUID) ([]*audiobiz.AudioReviewItem, error) {
	pos, err := r.data.db.AudioReviewItem.Query().
		Where(audioreviewitem.SessionIDEQ(sessionID)).
		Order(
			audioreviewitem.BySortOrder(sql.OrderAsc()),
			audioreviewitem.ByCreatedAt(sql.OrderAsc()),
			audioreviewitem.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*audiobiz.AudioReviewItem, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizAudioReviewItem(po))
	}
	return out, nil
}

// FindItem 查询会话内指定条目。
func (r *audioReviewRepo) FindItem(ctx context.Context, sessionID, itemID uuid.UUID) (*audiobiz.AudioReviewItem, error) {
	po, err := r.data.db.AudioReviewItem.Query().
		Where(
			audioreviewitem.SessionIDEQ(sessionID),
			audioreviewitem.IDEQ(itemID),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewItemNotFound
		}
		return nil, err
	}
	return toBizAudioReviewItem(po), nil
}

// UploadItem 先落盘音频文件，再写入条目；写入失败时清理新文件。
func (r *audioReviewRepo) UploadItem(ctx context.Context, item *audiobiz.AudioReviewItem, content []byte) (*audiobiz.AudioReviewItem, error) {
	fullPath, err := filestore.SafeJoin(r.uploadDir, item.AudioPath)
	if err != nil {
		return nil, err
	}
	if err := filestore.WriteFile(fullPath, content); err != nil {
		return nil, err
	}
	create := r.data.db.AudioReviewItem.Create().
		SetSessionID(item.SessionID).
		SetNillableGroupName(item.GroupName).
		SetNillableEntryNo(item.EntryNo).
		SetNillablePlayerName(item.PlayerName).
		SetNillableProgramName(item.ProgramName).
		SetOriginalFilename(item.OriginalFilename).
		SetAudioPath(item.AudioPath).
		SetSortOrder(item.SortOrder)
	if !item.CreatedAt.IsZero() {
		create.SetCreatedAt(item.CreatedAt)
	}
	po, err := create.Save(ctx)
	if err != nil {
		_ = os.Remove(fullPath)
		return nil, err
	}
	return toBizAudioReviewItem(po), nil
}

// UpdateItem 更新条目可编辑字段，nil 表示清空。
func (r *audioReviewRepo) UpdateItem(ctx context.Context, item *audiobiz.AudioReviewItem) (*audiobiz.AudioReviewItem, error) {
	update := r.data.db.AudioReviewItem.UpdateOneID(item.ID)
	conv.ApplyStringPtr(item.GroupName,
		func(v string) { update.SetGroupName(v) },
		func() { update.ClearGroupName() })
	conv.ApplyStringPtr(item.EntryNo,
		func(v string) { update.SetEntryNo(v) },
		func() { update.ClearEntryNo() })
	conv.ApplyStringPtr(item.PlayerName,
		func(v string) { update.SetPlayerName(v) },
		func() { update.ClearPlayerName() })
	conv.ApplyStringPtr(item.ProgramName,
		func(v string) { update.SetProgramName(v) },
		func() { update.ClearProgramName() })
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, audiobiz.ErrAudioReviewItemNotFound
		}
		return nil, err
	}
	return toBizAudioReviewItem(po), nil
}

// DeleteItems 删除会话内指定条目并清理对应文件，返回实际删除的条目。
func (r *audioReviewRepo) DeleteItems(ctx context.Context, sessionID uuid.UUID, ids []uuid.UUID) ([]*audiobiz.AudioReviewItem, error) {
	if len(ids) == 0 {
		return []*audiobiz.AudioReviewItem{}, nil
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	pos, err := tx.AudioReviewItem.Query().
		Where(
			audioreviewitem.SessionIDEQ(sessionID),
			audioreviewitem.IDIn(ids...),
		).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	deleted := make([]*audiobiz.AudioReviewItem, 0, len(pos))
	deletedIDs := make([]uuid.UUID, 0, len(pos))
	for _, po := range pos {
		deleted = append(deleted, toBizAudioReviewItem(po))
		deletedIDs = append(deletedIDs, po.ID)
	}
	if len(deletedIDs) > 0 {
		if _, err := tx.AudioReviewItem.Delete().
			Where(audioreviewitem.IDIn(deletedIDs...)).
			Exec(ctx); err != nil {
			rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// 事务提交后清理文件
	for _, it := range deleted {
		filestore.Remove(r.uploadDir, it.AudioPath)
	}
	return deleted, nil
}

// ListRegistrationEntries 查询赛事下 active 报名且已上传有效音频的条目。
func (r *audioReviewRepo) ListRegistrationEntries(ctx context.Context, eventID uuid.UUID) ([]*audiobiz.RegistrationEntry, error) {
	regs, err := r.data.db.Registration.Query().
		Where(
			registration.EventIDEQ(eventID),
			registration.StatusEQ(string(regbiz.StatusActive)),
		).
		Order(
			registration.ByCreatedAt(sql.OrderAsc()),
			registration.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*audiobiz.RegistrationEntry, 0, len(regs))
	for _, reg := range regs {
		// 仅已上传有效音频的报名进入列表
		audioPO, err := r.data.db.RegistrationMaterial.Query().
			Where(
				registrationmaterial.RegistrationIDEQ(reg.ID),
				registrationmaterial.KindEQ(materialbiz.KindAudio),
				registrationmaterial.StatusEQ(materialbiz.StatusActive),
			).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		playerPO, err := r.data.db.Player.Get(ctx, reg.PlayerID)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}

		entry := &audiobiz.RegistrationEntry{
			PlayerName: playerPO.Name,
			AudioPath:  audioPO.Path,
			UpdatedAt:  audioPO.UploadedAt,
		}
		formPO, err := r.data.db.RegistrationForm.Query().
			Where(registrationform.IDEQ(reg.ID)).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			entry.ProgramName = formPO.ProgramName
			if formPO.UpdatedAt.After(entry.UpdatedAt) {
				entry.UpdatedAt = formPO.UpdatedAt
			}
		}
		latestContact, err := r.data.db.MaterialContact.Query().
			Where(materialcontact.RegistrationIDEQ(reg.ID)).
			Order(
				materialcontact.ByCreatedAt(sql.OrderDesc()),
				materialcontact.ByID(sql.OrderDesc()),
			).
			First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil && latestContact.CreatedAt.After(entry.UpdatedAt) {
			entry.UpdatedAt = latestContact.CreatedAt
		}
		if entry.UpdatedAt.IsZero() {
			entry.UpdatedAt = time.Now().UTC()
		}
		out = append(out, entry)
	}
	return out, nil
}
