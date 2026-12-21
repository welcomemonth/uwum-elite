package data

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	lotentry "github.com/welcomemonth/uwum-elite/internal/data/ent/lotteryentry"
	lotgroup "github.com/welcomemonth/uwum-elite/internal/data/ent/lotterygroup"
	lotsession "github.com/welcomemonth/uwum-elite/internal/data/ent/lotterysession"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
)

func toBizLotteryGroup(po *ent.LotteryGroup) *lotbiz.LotteryGroup {
	return &lotbiz.LotteryGroup{
		ID:        po.ID,
		SessionID: po.SessionID,
		Genre:     po.Genre,
		AgeGroup:  po.AgeGroup,
		Letter:    po.Letter,
		Size:      po.Size,
		CreatedAt: po.CreatedAt,
		UpdatedAt: po.UpdatedAt,
	}
}

func toBizLotteryEntry(po *ent.LotteryEntry) *lotbiz.LotteryEntry {
	return &lotbiz.LotteryEntry{
		ID:                  po.ID,
		SessionID:           po.SessionID,
		PlayerID:            po.PlayerID,
		RegistrationID:      po.RegistrationID,
		Genre:               po.Genre,
		AgeGroup:            po.AgeGroup,
		NameSnapshot:        po.NameSnapshot,
		InstitutionSnapshot: po.InstitutionSnapshot,
		ProgramSnapshot:     po.ProgramSnapshot,
		ContactPhone:        po.ContactPhone,
		GroupLetter:         po.GroupLetter,
		SlotNo:              po.SlotNo,
		DrawnAt:             po.DrawnAt,
		AutoDrawn:           po.AutoDrawn,
		DrawnByUserID:       po.DrawnByUserID,
		DrawnByIdentityID:   po.DrawnByIdentityID,
		CreatedAt:           po.CreatedAt,
		UpdatedAt:           po.UpdatedAt,
	}
}

func toBizLotterySession(po *ent.LotterySession, groupPOs []*ent.LotteryGroup, entryPOs []*ent.LotteryEntry, linkToken, linkStatus string) *lotbiz.LotterySession {
	groups := make([]*lotbiz.LotteryGroup, 0, len(groupPOs))
	for _, g := range groupPOs {
		groups = append(groups, toBizLotteryGroup(g))
	}
	entries := make([]*lotbiz.LotteryEntry, 0, len(entryPOs))
	for _, e := range entryPOs {
		entries = append(entries, toBizLotteryEntry(e))
	}
	return &lotbiz.LotterySession{
		ID:                  po.ID,
		LinkID:              po.LinkID,
		LinkToken:           linkToken,
		LinkStatus:          linkStatus,
		EventID:             po.EventID,
		EventName:           po.EventName,
		Source:              po.Source,
		StartAt:             po.StartAt,
		EndAt:               po.EndAt,
		RemindBeforeMinutes: po.RemindBeforeMinutes,
		SMSRemindTemplate:   po.SmsRemindTemplate,
		SMSResultTemplate:   po.SmsResultTemplate,
		CompetitionTime:     po.CompetitionTime,
		CompetitionVenue:    po.CompetitionVenue,
		CreatedByAdminID:    po.CreatedByAdminID,
		Groups:              groups,
		Entries:             entries,
		CreatedAt:           po.CreatedAt,
		UpdatedAt:           po.UpdatedAt,
	}
}

func mapLotteryLinkError(err error) error {
	if ent.IsConstraintError(err) && strings.Contains(err.Error(), "token") {
		return linkbiz.ErrPublicLinkTokenConflict
	}
	return err
}

func mapLotteryEntryError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "lottery_entries") || strings.Contains(msg, "player_id") ||
		strings.Contains(msg, "registration_id") || strings.Contains(msg, "genre") {
		return lotbiz.ErrLotteryEntryDuplicate
	}
	return err
}

// lotteryRepo 实现 lotbiz.LotterySessionRepo。
type lotteryRepo struct {
	data *Data
}

// NewLotterySessionRepo 创建抽签仓储，返回接口类型以保持依赖倒置。
func NewLotterySessionRepo(data *Data) lotbiz.LotterySessionRepo {
	return &lotteryRepo{data: data}
}

func (r *lotteryRepo) groupsBySession(ctx context.Context, sessionID uuid.UUID) ([]*ent.LotteryGroup, error) {
	return r.data.db.LotteryGroup.Query().
		Where(lotgroup.SessionIDEQ(sessionID)).
		Order(lotgroup.ByLetter(sql.OrderAsc()), lotgroup.ByID(sql.OrderAsc())).
		All(ctx)
}

func (r *lotteryRepo) entriesBySession(ctx context.Context, sessionID uuid.UUID) ([]*ent.LotteryEntry, error) {
	return r.data.db.LotteryEntry.Query().
		Where(lotentry.SessionIDEQ(sessionID)).
		Order(lotentry.ByCreatedAt(sql.OrderAsc()), lotentry.ByID(sql.OrderAsc())).
		All(ctx)
}

func (r *lotteryRepo) linkMetaByLinkID(ctx context.Context, linkID uuid.UUID) (token, status string) {
	po, err := r.data.db.PublicLink.Query().Where(publiclink.IDEQ(linkID)).Only(ctx)
	if err != nil {
		return "", ""
	}
	return po.Token, po.Status
}

// FindSessionByID 查询会话及其分组、条目与关联链接 token。
func (r *lotteryRepo) FindSessionByID(ctx context.Context, id uuid.UUID) (*lotbiz.LotterySession, error) {
	po, err := r.data.db.LotterySession.Query().Where(lotsession.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	groups, err := r.groupsBySession(ctx, id)
	if err != nil {
		return nil, err
	}
	entries, err := r.entriesBySession(ctx, id)
	if err != nil {
		return nil, err
	}
	linkToken, linkStatus := r.linkMetaByLinkID(ctx, po.LinkID)
	return toBizLotterySession(po, groups, entries, linkToken, linkStatus), nil
}

// FindSessionByToken 按关联 public_links.token 查询抽签会话（含链接状态）。
func (r *lotteryRepo) FindSessionByToken(ctx context.Context, token string) (*lotbiz.LotterySession, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, lotbiz.ErrLotterySessionNotFound
	}
	linkPO, err := r.data.db.PublicLink.Query().
		Where(publiclink.TokenEQ(token), publiclink.KindEQ(linkbiz.KindLottery)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	po, err := r.data.db.LotterySession.Query().Where(lotsession.LinkIDEQ(linkPO.ID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	groups, err := r.groupsBySession(ctx, po.ID)
	if err != nil {
		return nil, err
	}
	entries, err := r.entriesBySession(ctx, po.ID)
	if err != nil {
		return nil, err
	}
	return toBizLotterySession(po, groups, entries, linkPO.Token, linkPO.Status), nil
}

// ListSessions 按 ListOption 查询抽签会话列表。
func (r *lotteryRepo) ListSessions(ctx context.Context, opts ...biz.ListOption) ([]*lotbiz.LotterySession, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.LotterySession.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy))
	// Limit < 0 表示不分页（导出/按 token 查找等场景），不追加 LIMIT/OFFSET
	if o.Limit >= 0 {
		query = query.Offset(o.Offset).Limit(o.Limit)
	} else if o.Offset > 0 {
		query = query.Offset(o.Offset)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*lotbiz.LotterySession, 0, len(pos))
	for _, po := range pos {
		groups, err := r.groupsBySession(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		entries, err := r.entriesBySession(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		linkToken, linkStatus := r.linkMetaByLinkID(ctx, po.LinkID)
		list = append(list, toBizLotterySession(po, groups, entries, linkToken, linkStatus))
	}
	return list, nil
}

// CreateSession 在同一事务内创建关联 public_link、会话、分组与条目。
func (r *lotteryRepo) CreateSession(ctx context.Context, s *lotbiz.LotterySession) (*lotbiz.LotterySession, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	title := s.EventName
	linkPo, err := tx.PublicLink.Create().
		SetToken(s.LinkToken).
		SetKind(linkbiz.KindLottery).
		SetNillableTitle(&title).
		SetAuthPolicy(linkbiz.AuthPolicyWechatOAuth).
		SetStatus(linkbiz.StatusActive).
		SetNillableCreatedByAdminID(s.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapLotteryLinkError(err)
	}

	sessPo, err := tx.LotterySession.Create().
		SetLinkID(linkPo.ID).
		SetNillableEventID(s.EventID).
		SetEventName(s.EventName).
		SetSource(s.Source).
		SetNillableStartAt(s.StartAt).
		SetNillableEndAt(s.EndAt).
		SetRemindBeforeMinutes(s.RemindBeforeMinutes).
		SetNillableSmsRemindTemplate(s.SMSRemindTemplate).
		SetNillableSmsResultTemplate(s.SMSResultTemplate).
		SetNillableCompetitionTime(s.CompetitionTime).
		SetNillableCompetitionVenue(s.CompetitionVenue).
		SetNillableCreatedByAdminID(s.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}

	groupPOs := make([]*ent.LotteryGroup, 0, len(s.Groups))
	for _, g := range s.Groups {
		gpo, err := tx.LotteryGroup.Create().
			SetSessionID(sessPo.ID).
			SetGenre(g.Genre).
			SetAgeGroup(g.AgeGroup).
			SetLetter(g.Letter).
			SetSize(g.Size).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, err
		}
		groupPOs = append(groupPOs, gpo)
	}
	entryPOs := make([]*ent.LotteryEntry, 0, len(s.Entries))
	for _, e := range s.Entries {
		epo, err := tx.LotteryEntry.Create().
			SetSessionID(sessPo.ID).
			SetPlayerID(e.PlayerID).
			SetNillableRegistrationID(e.RegistrationID).
			SetGenre(e.Genre).
			SetAgeGroup(e.AgeGroup).
			SetNameSnapshot(e.NameSnapshot).
			SetNillableInstitutionSnapshot(e.InstitutionSnapshot).
			SetNillableProgramSnapshot(e.ProgramSnapshot).
			SetNillableContactPhone(e.ContactPhone).
			SetNillableGroupLetter(e.GroupLetter).
			SetNillableSlotNo(e.SlotNo).
			SetNillableDrawnAt(e.DrawnAt).
			SetAutoDrawn(e.AutoDrawn).
			SetNillableDrawnByUserID(e.DrawnByUserID).
			SetNillableDrawnByIdentityID(e.DrawnByIdentityID).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, mapLotteryEntryError(err)
		}
		entryPOs = append(entryPOs, epo)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizLotterySession(sessPo, groupPOs, entryPOs, linkPo.Token, linkPo.Status), nil
}

// UpdateSession 仅更新会话设置字段，返回带分组/条目的完整会话。
func (r *lotteryRepo) UpdateSession(ctx context.Context, s *lotbiz.LotterySession) (*lotbiz.LotterySession, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	if _, err := tx.LotterySession.Query().Where(lotsession.IDEQ(s.ID)).Only(ctx); err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	update := tx.LotterySession.UpdateOneID(s.ID).
		SetRemindBeforeMinutes(s.RemindBeforeMinutes)
	if s.StartAt != nil {
		update.SetStartAt(*s.StartAt)
	} else {
		update.ClearStartAt()
	}
	if s.EndAt != nil {
		update.SetEndAt(*s.EndAt)
	} else {
		update.ClearEndAt()
	}
	if s.SMSRemindTemplate != nil {
		update.SetSmsRemindTemplate(*s.SMSRemindTemplate)
	} else {
		update.ClearSmsRemindTemplate()
	}
	if s.SMSResultTemplate != nil {
		update.SetSmsResultTemplate(*s.SMSResultTemplate)
	} else {
		update.ClearSmsResultTemplate()
	}
	if s.CompetitionTime != nil {
		update.SetCompetitionTime(*s.CompetitionTime)
	} else {
		update.ClearCompetitionTime()
	}
	if s.CompetitionVenue != nil {
		update.SetCompetitionVenue(*s.CompetitionVenue)
	} else {
		update.ClearCompetitionVenue()
	}
	po, err := update.Save(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	groups, err := tx.LotteryGroup.Query().
		Where(lotgroup.SessionIDEQ(s.ID)).
		Order(lotgroup.ByLetter(sql.OrderAsc()), lotgroup.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	entries, err := tx.LotteryEntry.Query().
		Where(lotentry.SessionIDEQ(s.ID)).
		Order(lotentry.ByCreatedAt(sql.OrderAsc()), lotentry.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	linkPo, err := tx.PublicLink.Query().Where(publiclink.IDEQ(po.LinkID)).Only(ctx)
	linkToken, linkStatus := "", ""
	if err == nil {
		linkToken, linkStatus = linkPo.Token, linkPo.Status
	} else if !ent.IsNotFound(err) {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizLotterySession(po, groups, entries, linkToken, linkStatus), nil
}

// DeleteSession 级联删除条目、分组、会话及关联 public_link。
func (r *lotteryRepo) DeleteSession(ctx context.Context, id uuid.UUID) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.LotterySession.Query().Where(lotsession.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return lotbiz.ErrLotterySessionNotFound
		}
		return err
	}
	if _, err := tx.LotteryEntry.Delete().Where(lotentry.SessionIDEQ(id)).Exec(ctx); err != nil {
		rollback()
		return err
	}
	if _, err := tx.LotteryGroup.Delete().Where(lotgroup.SessionIDEQ(id)).Exec(ctx); err != nil {
		rollback()
		return err
	}
	if err := tx.LotterySession.DeleteOneID(id).Exec(ctx); err != nil {
		rollback()
		return err
	}
	if err := tx.PublicLink.DeleteOneID(po.LinkID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
		rollback()
		return err
	}
	return tx.Commit()
}

// occupiedSlotNos 查询指定分组已占用的槽位。
func occupiedSlotNos(ctx context.Context, tx *ent.Tx, sessionID uuid.UUID, genre, ageGroup, letter string) (map[int]struct{}, error) {
	pos, err := tx.LotteryEntry.Query().
		Where(
			lotentry.SessionIDEQ(sessionID),
			lotentry.GenreEQ(genre),
			lotentry.AgeGroupEQ(ageGroup),
			lotentry.GroupLetterEQ(letter),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	used := make(map[int]struct{})
	for _, po := range pos {
		if po.SlotNo != nil {
			used[*po.SlotNo] = struct{}{}
		}
	}
	return used, nil
}

// freeSlots 返回 1..size 中未使用的槽位（升序）。
func freeSlots(size int, used map[int]struct{}) []int {
	free := make([]int, 0, size)
	for i := 1; i <= size; i++ {
		if _, ok := used[i]; !ok {
			free = append(free, i)
		}
	}
	return free
}

// cryptoRandIntn 返回 [0,n) 区间的密码学安全随机整数；n<=0 时返回 0。
func cryptoRandIntn(n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

// shuffleLotEntries 使用 Fisher-Yates 原地打乱条目顺序，避免分配结果与导入顺序相关。
func shuffleLotEntries(entries []*ent.LotteryEntry) error {
	for i := len(entries) - 1; i > 0; i-- {
		j, err := cryptoRandIntn(i + 1)
		if err != nil {
			return err
		}
		entries[i], entries[j] = entries[j], entries[i]
	}
	return nil
}

// lotSlotCandidate 表示一个仍有空位的候选分组及其空闲槽位。
type lotSlotCandidate struct {
	group *ent.LotteryGroup
	free  []int
}

// pickRandomCandidate 在候选分组中随机选一个，并在其空闲槽位中随机选一个槽位。
func pickRandomCandidate(candidates []lotSlotCandidate) (*ent.LotteryGroup, int, error) {
	gi, err := cryptoRandIntn(len(candidates))
	if err != nil {
		return nil, 0, err
	}
	c := candidates[gi]
	si, err := cryptoRandIntn(len(c.free))
	if err != nil {
		return nil, 0, err
	}
	return c.group, c.free[si], nil
}

// DrawEntry 在事务内为条目分配分组与槽位。
func (r *lotteryRepo) DrawEntry(ctx context.Context, sessionID, entryID uuid.UUID, letter *string, drawnByUserID, drawnByIdentityID *uuid.UUID, now time.Time) (*lotbiz.LotteryEntry, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	if _, err := tx.LotterySession.Query().Where(lotsession.IDEQ(sessionID)).Only(ctx); err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	entry, err := tx.LotteryEntry.Query().
		Where(lotentry.IDEQ(entryID), lotentry.SessionIDEQ(sessionID)).
		Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotteryEntryNotFound
		}
		return nil, err
	}
	if entry.SlotNo != nil {
		rollback()
		return nil, lotbiz.ErrLotteryEntryAlreadyDrawn
	}

	groups, err := tx.LotteryGroup.Query().
		Where(
			lotgroup.SessionIDEQ(sessionID),
			lotgroup.GenreEQ(entry.Genre),
			lotgroup.AgeGroupEQ(entry.AgeGroup),
		).
		Order(lotgroup.ByLetter(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	candidates := make([]*ent.LotteryGroup, 0, len(groups))
	if letter != nil {
		for _, g := range groups {
			if g.Letter == *letter {
				candidates = append(candidates, g)
			}
		}
		if len(candidates) == 0 {
			rollback()
			return nil, lotbiz.ErrLotteryGroupNotFound
		}
	} else {
		candidates = groups
	}
	if len(candidates) == 0 {
		rollback()
		return nil, lotbiz.ErrLotteryNoSlot
	}

	// 收集所有仍有空位的候选分组，再在分组与槽位两个维度上随机抽取，
	// 避免未指定组别时永远从 A 组开始顺序填充。
	available := make([]lotSlotCandidate, 0, len(candidates))
	for _, g := range candidates {
		used, err := occupiedSlotNos(ctx, tx, sessionID, entry.Genre, entry.AgeGroup, g.Letter)
		if err != nil {
			rollback()
			return nil, err
		}
		free := freeSlots(g.Size, used)
		if len(free) == 0 {
			continue
		}
		available = append(available, lotSlotCandidate{group: g, free: free})
	}
	if len(available) == 0 {
		rollback()
		return nil, lotbiz.ErrLotteryNoSlot
	}
	group, slot, err := pickRandomCandidate(available)
	if err != nil {
		rollback()
		return nil, err
	}
	update := tx.LotteryEntry.UpdateOneID(entry.ID).
		SetGroupLetter(group.Letter).
		SetSlotNo(slot).
		SetDrawnAt(now).
		SetAutoDrawn(false)
	if drawnByUserID != nil {
		update.SetDrawnByUserID(*drawnByUserID)
	} else {
		update.ClearDrawnByUserID()
	}
	if drawnByIdentityID != nil {
		update.SetDrawnByIdentityID(*drawnByIdentityID)
	} else {
		update.ClearDrawnByIdentityID()
	}
	updated, err := update.Save(ctx)
	if err != nil {
		rollback()
		if ent.IsConstraintError(err) {
			return nil, lotbiz.ErrLotteryNoSlot
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizLotteryEntry(updated), nil
}

// ListDueAutoDrawSessions 查询已到截止时间且仍有未抽条目的抽签会话（含关联链接状态）。
// 停用链接的会话也会返回（由业务层跳过），便于统一统计与日志。
func (r *lotteryRepo) ListDueAutoDrawSessions(ctx context.Context, now time.Time, limit int) ([]*lotbiz.LotterySession, error) {
	if limit <= 0 {
		limit = 100
	}
	pos, err := r.data.db.LotterySession.Query().
		Where(
			lotsession.EndAtNotNil(),
			lotsession.EndAtLTE(now),
		).
		Order(lotsession.ByEndAt(sql.OrderAsc()), lotsession.ByCreatedAt(sql.OrderAsc()), lotsession.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*lotbiz.LotterySession, 0)
	for _, po := range pos {
		entries, err := r.entriesBySession(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		hasUndrawn := false
		for _, e := range entries {
			if e.SlotNo == nil {
				hasUndrawn = true
				break
			}
		}
		if !hasUndrawn {
			continue
		}
		groups, err := r.groupsBySession(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		linkToken, linkStatus := r.linkMetaByLinkID(ctx, po.LinkID)
		// 停用/缺失链接的会话跳过，不占用本轮 limit 配额
		if linkStatus != linkbiz.StatusActive {
			continue
		}
		out = append(out, toBizLotterySession(po, groups, entries, linkToken, linkStatus))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// AutoDraw 为所有未抽条目自动按最小可用槽位分配；容量不足整体回滚。
func (r *lotteryRepo) AutoDraw(ctx context.Context, sessionID uuid.UUID, now time.Time) ([]*lotbiz.LotteryEntry, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	if _, err := tx.LotterySession.Query().Where(lotsession.IDEQ(sessionID)).Only(ctx); err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}
	entries, err := tx.LotteryEntry.Query().
		Where(lotentry.SessionIDEQ(sessionID)).
		Order(lotentry.ByCreatedAt(sql.OrderAsc()), lotentry.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	groups, err := tx.LotteryGroup.Query().
		Where(lotgroup.SessionIDEQ(sessionID)).
		Order(lotgroup.ByLetter(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}

	// 打乱条目顺序，避免按 Excel 导入顺序依次落入 A1、A2、B1……
	if err := shuffleLotEntries(entries); err != nil {
		rollback()
		return nil, err
	}
	result := make([]*ent.LotteryEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.SlotNo != nil {
			result = append(result, entry)
			continue
		}
		// 收集该条目所有可用的同舞种、同年龄组分组，在其间随机选组、随机选槽位。
		available := make([]lotSlotCandidate, 0, len(groups))
		for _, g := range groups {
			if g.Genre != entry.Genre || g.AgeGroup != entry.AgeGroup {
				continue
			}
			used, err := occupiedSlotNos(ctx, tx, sessionID, entry.Genre, entry.AgeGroup, g.Letter)
			if err != nil {
				rollback()
				return nil, err
			}
			free := freeSlots(g.Size, used)
			if len(free) == 0 {
				continue
			}
			available = append(available, lotSlotCandidate{group: g, free: free})
		}
		if len(available) == 0 {
			rollback()
			return nil, lotbiz.ErrLotteryNoSlot
		}
		group, slot, err := pickRandomCandidate(available)
		if err != nil {
			rollback()
			return nil, err
		}
		updated, err := tx.LotteryEntry.UpdateOneID(entry.ID).
			SetGroupLetter(group.Letter).
			SetSlotNo(slot).
			SetDrawnAt(now).
			SetAutoDrawn(true).
			ClearDrawnByUserID().
			ClearDrawnByIdentityID().
			Save(ctx)
		if err != nil {
			rollback()
			if ent.IsConstraintError(err) {
				return nil, lotbiz.ErrLotteryNoSlot
			}
			return nil, err
		}
		result = append(result, updated)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]*lotbiz.LotteryEntry, 0, len(result))
	for _, e := range result {
		out = append(out, toBizLotteryEntry(e))
	}
	return out, nil
}
