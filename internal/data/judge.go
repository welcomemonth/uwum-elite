package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	judgebiz "github.com/welcomemonth/uwum-elite/internal/biz/judge"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entevent "github.com/welcomemonth/uwum-elite/internal/data/ent/event"
	entjudgedevice "github.com/welcomemonth/uwum-elite/internal/data/ent/judgedevice"
	entjudgescore "github.com/welcomemonth/uwum-elite/internal/data/ent/judgescore"
	entjudgelink "github.com/welcomemonth/uwum-elite/internal/data/ent/judgescoringlink"
	lotentry "github.com/welcomemonth/uwum-elite/internal/data/ent/lotteryentry"
	lotsession "github.com/welcomemonth/uwum-elite/internal/data/ent/lotterysession"
	entplayer "github.com/welcomemonth/uwum-elite/internal/data/ent/player"
	entlink "github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
)

// toBizJudgeLink 组装评分链接视图（包含关联赛事与公共链接信息）。
func toBizJudgeLink(po *ent.JudgeScoringLink, event *ent.Event, link *ent.PublicLink) *judgebiz.ScoringLink {
	if po == nil {
		return nil
	}
	out := &judgebiz.ScoringLink{
		ID:               po.ID,
		EventID:          po.EventID,
		LinkID:           po.LinkID,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
	if link != nil {
		out.LinkToken = link.Token
		out.LinkStatus = link.Status
	}
	if event != nil {
		out.EventName = event.Name
		out.EventStatus = event.Status
		out.EventDate = event.EventDate
		out.EventStartAt = event.StartAt
	}
	return out
}

// toBizJudgeDevice 将 ent PO 转换为设备 DO。
func toBizJudgeDevice(po *ent.JudgeDevice) *judgebiz.Device {
	if po == nil {
		return nil
	}
	return &judgebiz.Device{
		ID:               po.ID,
		EventID:          po.EventID,
		DeviceID:         po.DeviceID,
		SlotNo:           po.SlotNo,
		LastSeenAt:       po.LastSeenAt,
		CurrentLevel:     po.CurrentLevel,
		CurrentDanceType: po.CurrentDanceType,
		CurrentRound:     po.CurrentRound,
		CurrentIndex:     po.CurrentIndex,
		Pending:          po.Pending,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// toBizJudgeScore 将 ent PO 转换为评分 DO。
func toBizJudgeScore(po *ent.JudgeScore) *judgebiz.JudgeScore {
	if po == nil {
		return nil
	}
	return &judgebiz.JudgeScore{
		ID:        po.ID,
		EventID:   po.EventID,
		Level:     po.Level,
		DanceType: po.DanceType,
		Round:     po.Round,
		PlayerID:  po.PlayerID,
		JudgeNo:   po.JudgeNo,
		Score:     po.Score,
		DeviceID:  po.DeviceID,
		CreatedAt: po.CreatedAt,
	}
}

// judgeRepo 实现 judgebiz.JudgeRepo。
type judgeRepo struct {
	data *Data
}

// NewJudgeRepo 创建评委评分仓储，返回接口类型以保持依赖倒置。
func NewJudgeRepo(data *Data) judgebiz.JudgeRepo {
	return &judgeRepo{data: data}
}

// findLinkByPO 按评分链接 PO 补齐公共链接与赛事信息。
func (r *judgeRepo) findLinkByPO(ctx context.Context, po *ent.JudgeScoringLink) (*judgebiz.ScoringLink, error) {
	linkPO, err := r.data.db.PublicLink.Query().Where(entlink.IDEQ(po.LinkID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, judgebiz.ErrScoringLinkNotFound
		}
		return nil, err
	}
	eventPO, err := r.data.db.Event.Query().Where(entevent.IDEQ(po.EventID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventNotFound
		}
		return nil, err
	}
	return toBizJudgeLink(po, eventPO, linkPO), nil
}

// FindLinkByID 按主键查询评分链接。
func (r *judgeRepo) FindLinkByID(ctx context.Context, id uuid.UUID) (*judgebiz.ScoringLink, error) {
	po, err := r.data.db.JudgeScoringLink.Query().Where(entjudgelink.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, judgebiz.ErrScoringLinkNotFound
		}
		return nil, err
	}
	return r.findLinkByPO(ctx, po)
}

// FindLinkByToken 按 public_links.token 查询评分链接（仅 kind=judge_score）。
func (r *judgeRepo) FindLinkByToken(ctx context.Context, token string) (*judgebiz.ScoringLink, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, judgebiz.ErrScoringLinkNotFound
	}
	linkPO, err := r.data.db.PublicLink.Query().
		Where(entlink.TokenEQ(token), entlink.KindEQ(linkbiz.KindJudgeScore)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, judgebiz.ErrScoringLinkNotFound
		}
		return nil, err
	}
	po, err := r.data.db.JudgeScoringLink.Query().Where(entjudgelink.LinkIDEQ(linkPO.ID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, judgebiz.ErrScoringLinkNotFound
		}
		return nil, err
	}
	return r.findLinkByPO(ctx, po)
}

// FindLinkByEvent 按赛事 ID 查询评分链接。
func (r *judgeRepo) FindLinkByEvent(ctx context.Context, eventID uuid.UUID) (*judgebiz.ScoringLink, error) {
	po, err := r.data.db.JudgeScoringLink.Query().Where(entjudgelink.EventIDEQ(eventID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, judgebiz.ErrScoringLinkNotFound
		}
		return nil, err
	}
	return r.findLinkByPO(ctx, po)
}

// ListLinks 按过滤与分页条件查询评分链接列表。
func (r *judgeRepo) ListLinks(ctx context.Context, filter *judgebiz.LinkFilter, opts ...biz.ListOption) ([]*judgebiz.ScoringLink, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.JudgeScoringLink.Query()
	if filter != nil && filter.EventID != nil {
		query = query.Where(entjudgelink.EventIDEQ(*filter.EventID))
	}
	query = query.Where(ents.ApplyFilter(o.Filter))
	query = query.Order(entjudgelink.ByCreatedAt(sql.OrderDesc()), entjudgelink.ByID(sql.OrderDesc()))
	if o.Limit >= 0 {
		query = query.Offset(o.Offset).Limit(o.Limit)
	} else if o.Offset > 0 {
		query = query.Offset(o.Offset)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*judgebiz.ScoringLink, 0, len(pos))
	for _, po := range pos {
		linkPO, err := r.data.db.PublicLink.Query().Where(entlink.IDEQ(po.LinkID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		eventPO, err := r.data.db.Event.Query().Where(entevent.IDEQ(po.EventID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				out = append(out, toBizJudgeLink(po, nil, linkPO))
				continue
			}
			return nil, err
		}
		out = append(out, toBizJudgeLink(po, eventPO, linkPO))
	}
	return out, nil
}

// mapJudgeLinkConstraintError 区分 token 冲突与赛事重复。
func mapJudgeLinkConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "token") {
		return judgebiz.ErrLinkTokenConflict
	}
	if strings.Contains(msg, "event_id") || strings.Contains(msg, "judge_scoring_links") {
		return judgebiz.ErrScoringLinkAlreadyExists
	}
	return err
}

// CreateLink 在同一事务内创建 public_links（kind=judge_score）与 judge_scoring_links。
func (r *judgeRepo) CreateLink(ctx context.Context, l *judgebiz.ScoringLink) (*judgebiz.ScoringLink, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	title := l.EventName
	linkPO, err := tx.PublicLink.Create().
		SetToken(l.LinkToken).
		SetKind(linkbiz.KindJudgeScore).
		SetNillableTitle(&title).
		SetAuthPolicy(linkbiz.AuthPolicyNone).
		SetStatus(linkbiz.StatusActive).
		SetNillableCreatedByAdminID(l.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapJudgeLinkConstraintError(err)
	}
	po, err := tx.JudgeScoringLink.Create().
		SetEventID(l.EventID).
		SetLinkID(linkPO.ID).
		SetNillableCreatedByAdminID(l.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapJudgeLinkConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := toBizJudgeLink(po, nil, linkPO)
	out.EventName = l.EventName
	out.EventStatus = l.EventStatus
	out.EventDate = l.EventDate
	out.EventStartAt = l.EventStartAt
	return out, nil
}

// Performers 查询赛事唯一抽签会话下指定组别+舞种的条目，并判断整场抽签是否已完成。
func (r *judgeRepo) Performers(ctx context.Context, eventID uuid.UUID, level, danceType string) ([]*judgebiz.Performer, bool, error) {
	sessionPO, err := r.data.db.LotterySession.Query().
		Where(lotsession.EventIDEQ(eventID)).
		Order(lotsession.ByCreatedAt(sql.OrderDesc()), lotsession.ByID(sql.OrderDesc())).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	entries, err := r.data.db.LotteryEntry.Query().
		Where(lotentry.SessionIDEQ(sessionPO.ID)).
		Order(lotentry.ByCreatedAt(sql.OrderAsc()), lotentry.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, false, err
	}
	if len(entries) == 0 {
		return nil, false, nil
	}
	ready := true
	for _, e := range entries {
		if e.GroupLetter == nil || strings.TrimSpace(*e.GroupLetter) == "" || e.SlotNo == nil || *e.SlotNo <= 0 {
			ready = false
			break
		}
	}
	out := make([]*judgebiz.Performer, 0, len(entries))
	playerIDs := make([]uuid.UUID, 0, len(entries))
	seenPlayer := make(map[uuid.UUID]bool, len(entries))
	for _, e := range entries {
		if e.AgeGroup != level || e.Genre != danceType {
			continue
		}
		p := &judgebiz.Performer{
			PlayerID:    e.PlayerID,
			Name:        e.NameSnapshot,
			Institution: derefStringPtr(e.InstitutionSnapshot),
			Program:     derefStringPtr(e.ProgramSnapshot),
		}
		if e.GroupLetter != nil {
			p.GroupLetter = strings.TrimSpace(*e.GroupLetter)
		}
		if e.SlotNo != nil {
			p.SlotNo = *e.SlotNo
		}
		out = append(out, p)
		if !seenPlayer[e.PlayerID] {
			seenPlayer[e.PlayerID] = true
			playerIDs = append(playerIDs, e.PlayerID)
		}
	}
	if len(playerIDs) > 0 {
		players, err := r.data.db.Player.Query().Where(entplayer.IDIn(playerIDs...)).All(ctx)
		if err != nil {
			return nil, false, err
		}
		avatarByPlayer := make(map[uuid.UUID]string, len(players))
		for _, po := range players {
			if po.AvatarPath != nil {
				avatarByPlayer[po.ID] = strings.TrimSpace(*po.AvatarPath)
			}
		}
		for _, p := range out {
			p.AvatarPath = avatarByPlayer[p.PlayerID]
		}
	}
	return out, ready, nil
}

// derefStringPtr 安全解引用可空字符串指针。
func derefStringPtr(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// FindDevice 按赛事+设备标识查询设备，不存在返回 (nil, nil)。
func (r *judgeRepo) FindDevice(ctx context.Context, eventID uuid.UUID, deviceID string) (*judgebiz.Device, error) {
	po, err := r.data.db.JudgeDevice.Query().
		Where(entjudgedevice.EventIDEQ(eventID), entjudgedevice.DeviceIDEQ(deviceID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return toBizJudgeDevice(po), nil
}

// ListActiveDevices 查询最近心跳在线的设备。
func (r *judgeRepo) ListActiveDevices(ctx context.Context, eventID uuid.UUID, cutoff time.Time) ([]*judgebiz.Device, error) {
	pos, err := r.data.db.JudgeDevice.Query().
		Where(entjudgedevice.EventIDEQ(eventID), entjudgedevice.LastSeenAtGTE(cutoff)).
		Order(entjudgedevice.BySlotNo(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*judgebiz.Device, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizJudgeDevice(po))
	}
	return out, nil
}

// mapJudgeDeviceConstraintError 将设备唯一约束冲突映射为席位上限错误。
func mapJudgeDeviceConstraintError(err error) error {
	if ent.IsConstraintError(err) {
		return judgebiz.ErrDeviceLimitReached
	}
	return err
}

// mapJudgeScoreConstraintError 将评分唯一约束冲突映射为重复提交错误。
func mapJudgeScoreConstraintError(err error) error {
	if ent.IsConstraintError(err) {
		return judgebiz.ErrScoreAlreadySubmitted
	}
	return err
}

// applyDeviceUpdate 将 DO 的可变字段写入更新语句。
func applyJudgeDeviceUpdate(update *ent.JudgeDeviceUpdateOne, d *judgebiz.Device, now time.Time) *ent.JudgeDeviceUpdateOne {
	update = update.
		SetLastSeenAt(d.LastSeenAt).
		SetCurrentIndex(d.CurrentIndex).
		SetPending(d.Pending).
		SetUpdatedAt(now)
	if d.CurrentLevel != nil {
		update = update.SetCurrentLevel(*d.CurrentLevel)
	} else {
		update = update.ClearCurrentLevel()
	}
	if d.CurrentDanceType != nil {
		update = update.SetCurrentDanceType(*d.CurrentDanceType)
	} else {
		update = update.ClearCurrentDanceType()
	}
	if d.CurrentRound != nil {
		update = update.SetCurrentRound(*d.CurrentRound)
	} else {
		update = update.ClearCurrentRound()
	}
	return update
}

// MutateDevices 在事务内清理超时设备、加载赛事全部设备，执行 fn 并持久化结果与可选评分。
func (r *judgeRepo) MutateDevices(ctx context.Context, eventID uuid.UUID, cutoff time.Time, fn judgebiz.DeviceMutator) ([]*judgebiz.Device, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	if _, err := tx.JudgeDevice.Delete().
		Where(entjudgedevice.EventIDEQ(eventID), entjudgedevice.LastSeenAtLT(cutoff)).
		Exec(ctx); err != nil {
		rollback()
		return nil, err
	}
	pos, err := tx.JudgeDevice.Query().
		Where(entjudgedevice.EventIDEQ(eventID)).
		Order(entjudgedevice.BySlotNo(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	devices := make([]*judgebiz.Device, 0, len(pos))
	for _, po := range pos {
		devices = append(devices, toBizJudgeDevice(po))
	}
	updated, score, err := fn(devices)
	if err != nil {
		rollback()
		return nil, err
	}
	if score != nil {
		createdAt := score.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		po, err := tx.JudgeScore.Create().
			SetEventID(score.EventID).
			SetLevel(score.Level).
			SetDanceType(score.DanceType).
			SetRound(score.Round).
			SetPlayerID(score.PlayerID).
			SetJudgeNo(score.JudgeNo).
			SetScore(score.Score).
			SetDeviceID(score.DeviceID).
			SetCreatedAt(createdAt).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, mapJudgeScoreConstraintError(err)
		}
		score.ID = po.ID
		score.CreatedAt = po.CreatedAt
	}
	now := time.Now().UTC()
	for _, d := range updated {
		if d == nil {
			continue
		}
		ts := d.UpdatedAt
		if ts.IsZero() {
			ts = now
		}
		if d.ID == uuid.Nil {
			create := tx.JudgeDevice.Create().
				SetEventID(eventID).
				SetDeviceID(d.DeviceID).
				SetSlotNo(d.SlotNo).
				SetLastSeenAt(d.LastSeenAt).
				SetCurrentIndex(d.CurrentIndex).
				SetPending(d.Pending).
				SetCreatedAt(ts).
				SetUpdatedAt(ts)
			if d.CurrentLevel != nil {
				create = create.SetCurrentLevel(*d.CurrentLevel)
			}
			if d.CurrentDanceType != nil {
				create = create.SetCurrentDanceType(*d.CurrentDanceType)
			}
			if d.CurrentRound != nil {
				create = create.SetCurrentRound(*d.CurrentRound)
			}
			po, err := create.Save(ctx)
			if err != nil {
				rollback()
				return nil, mapJudgeDeviceConstraintError(err)
			}
			d.ID = po.ID
			d.CreatedAt = po.CreatedAt
			d.UpdatedAt = po.UpdatedAt
			continue
		}
		po, err := applyJudgeDeviceUpdate(tx.JudgeDevice.UpdateOneID(d.ID), d, ts).Save(ctx)
		if err != nil {
			rollback()
			if ent.IsNotFound(err) {
				return nil, judgebiz.ErrDeviceNotFound
			}
			return nil, err
		}
		d.UpdatedAt = po.UpdatedAt
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

// FindScore 查询指定评委对指定选手的评分，不存在返回 (nil, nil)。
func (r *judgeRepo) FindScore(ctx context.Context, eventID uuid.UUID, level, danceType, round string, playerID uuid.UUID, judgeNo int) (*judgebiz.JudgeScore, error) {
	po, err := r.data.db.JudgeScore.Query().
		Where(
			entjudgescore.EventIDEQ(eventID),
			entjudgescore.LevelEQ(level),
			entjudgescore.DanceTypeEQ(danceType),
			entjudgescore.RoundEQ(round),
			entjudgescore.PlayerIDEQ(playerID),
			entjudgescore.JudgeNoEQ(judgeNo),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return toBizJudgeScore(po), nil
}

// ListScores 查询某评分组合下的全部评分。
func (r *judgeRepo) ListScores(ctx context.Context, eventID uuid.UUID, level, danceType, round string) ([]*judgebiz.JudgeScore, error) {
	pos, err := r.data.db.JudgeScore.Query().
		Where(
			entjudgescore.EventIDEQ(eventID),
			entjudgescore.LevelEQ(level),
			entjudgescore.DanceTypeEQ(danceType),
			entjudgescore.RoundEQ(round),
		).
		Order(entjudgescore.ByJudgeNo(sql.OrderAsc()), entjudgescore.ByCreatedAt(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*judgebiz.JudgeScore, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizJudgeScore(po))
	}
	return out, nil
}
