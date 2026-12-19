package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	lotentry "github.com/welcomemonth/uwum-elite/internal/data/ent/lotteryentry"
	lotgroup "github.com/welcomemonth/uwum-elite/internal/data/ent/lotterygroup"
	lotsession "github.com/welcomemonth/uwum-elite/internal/data/ent/lotterysession"
	messagelog "github.com/welcomemonth/uwum-elite/internal/data/ent/messagelog"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
)

// FindSessionByEventID 查询赛事当前抽签会话（最新更新时间）。
func (r *lotteryRepo) FindSessionByEventID(ctx context.Context, eventID uuid.UUID) (*lotbiz.LotterySession, error) {
	po, err := r.data.db.LotterySession.Query().
		Where(lotsession.EventIDEQ(eventID)).
		Order(lotsession.ByUpdatedAt(sql.OrderDesc()), lotsession.ByID(sql.OrderDesc())).
		First(ctx)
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
	linkToken, linkStatus := r.linkMetaByLinkID(ctx, po.LinkID)
	return toBizLotterySession(po, groups, entries, linkToken, linkStatus), nil
}

// ReplaceSession 在同一事务内覆盖抽签会话：沿用原 public_links 与 token，
// 清空旧分组/条目及关联短信记录（message_logs）后写入新的分组与条目。
func (r *lotteryRepo) ReplaceSession(ctx context.Context, s *lotbiz.LotterySession) (*lotbiz.LotterySession, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	existing, err := tx.LotterySession.Query().Where(lotsession.IDEQ(s.ID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}

	update := tx.LotterySession.UpdateOneID(s.ID).
		SetEventName(s.EventName).
		SetSource(s.Source).
		SetRemindBeforeMinutes(s.RemindBeforeMinutes).
		SetNillableEventID(s.EventID)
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
	if s.CreatedByAdminID != nil {
		update.SetCreatedByAdminID(*s.CreatedByAdminID)
	} else {
		update.ClearCreatedByAdminID()
	}
	sessPo, err := update.Save(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, lotbiz.ErrLotterySessionNotFound
		}
		return nil, err
	}

	// 沿用原 public_link 与 token，仅同步展示标题
	linkPo, err := tx.PublicLink.Query().Where(publiclink.IDEQ(existing.LinkID)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		rollback()
		return nil, err
	}
	linkToken, linkStatus := "", ""
	if linkPo != nil {
		linkToken, linkStatus = linkPo.Token, linkPo.Status
		title := s.EventName
		if _, err := tx.PublicLink.UpdateOneID(linkPo.ID).SetTitle(title).Save(ctx); err != nil {
			rollback()
			return nil, err
		}
	}

	// 收集旧条目并清理关联短信记录
	oldEntries, err := tx.LotteryEntry.Query().
		Where(lotentry.SessionIDEQ(s.ID)).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	oldIDs := make([]uuid.UUID, 0, len(oldEntries))
	for _, e := range oldEntries {
		oldIDs = append(oldIDs, e.ID)
	}
	if len(oldIDs) > 0 {
		if _, err := tx.MessageLog.Delete().
			Where(
				messagelog.TargetTypeEQ("lottery_entry"),
				messagelog.TargetIDIn(oldIDs...),
			).Exec(ctx); err != nil {
			rollback()
			return nil, err
		}
	}
	if _, err := tx.MessageLog.Delete().
		Where(
			messagelog.TargetTypeEQ("lottery_session"),
			messagelog.TargetIDEQ(s.ID),
		).Exec(ctx); err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.LotteryEntry.Delete().Where(lotentry.SessionIDEQ(s.ID)).Exec(ctx); err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.LotteryGroup.Delete().Where(lotgroup.SessionIDEQ(s.ID)).Exec(ctx); err != nil {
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
			SetCreatedAt(time.Now().UTC()).
			SetUpdatedAt(time.Now().UTC()).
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
	return toBizLotterySession(sessPo, groupPOs, entryPOs, linkToken, linkStatus), nil
}
