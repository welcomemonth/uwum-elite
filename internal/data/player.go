package data

import (
	"context"
	"strings"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/player"
)

// toBizPlayer 将 Ent 的 PO 转换为选手档案领域模型 DO。
func toBizPlayer(po *ent.Player) *playerbiz.Player {
	return &playerbiz.Player{
		ID:          po.ID,
		PlayerNo:    po.PlayerNo,
		Name:        po.Name,
		IDCardHash:  po.IDCardHash,
		IDType:      po.IDType,
		Gender:      po.Gender,
		BirthDate:   po.BirthDate,
		Nationality: po.Nationality,
		AvatarPath:  po.AvatarPath,
		MergedInto:  po.MergedInto,
		CreatedAt:   po.CreatedAt,
		UpdatedAt:   po.UpdatedAt,
	}
}

// mapPlayerConstraintError 将唯一约束冲突映射为领域错误。
func mapPlayerConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "id_card_hash"):
		return playerbiz.ErrPlayerIDCardExists
	case strings.Contains(msg, "player_no"):
		return playerbiz.ErrPlayerNoConflict
	default:
		return err
	}
}

// playerRepo 实现 playerbiz.PlayerRepo。
type playerRepo struct {
	data *Data
}

// NewPlayerRepo 创建选手档案仓储，返回接口类型以保持依赖倒置。
func NewPlayerRepo(data *Data) playerbiz.PlayerRepo {
	return &playerRepo{data: data}
}

// FindByID 按主键查询选手档案。
func (r *playerRepo) FindByID(ctx context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	po, err := r.data.db.Player.Query().Where(player.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, playerbiz.ErrPlayerNotFound
		}
		return nil, err
	}
	return toBizPlayer(po), nil
}

// FindByPlayerNo 按 player_no 查询选手档案。
func (r *playerRepo) FindByPlayerNo(ctx context.Context, playerNo string) (*playerbiz.Player, error) {
	po, err := r.data.db.Player.Query().Where(player.PlayerNoEQ(playerNo)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, playerbiz.ErrPlayerNotFound
		}
		return nil, err
	}
	return toBizPlayer(po), nil
}

// FindByIDCardHash 按证件号哈希查询选手档案。
func (r *playerRepo) FindByIDCardHash(ctx context.Context, hash string) (*playerbiz.Player, error) {
	po, err := r.data.db.Player.Query().Where(player.IDCardHashEQ(hash)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, playerbiz.ErrPlayerNotFound
		}
		return nil, err
	}
	return toBizPlayer(po), nil
}

// ListPlayers 按 biz 层传入的 ListOption 查询选手列表。
func (r *playerRepo) ListPlayers(ctx context.Context, opts ...biz.ListOption) ([]*playerbiz.Player, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Player.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	players := make([]*playerbiz.Player, 0, len(pos))
	for _, po := range pos {
		players = append(players, toBizPlayer(po))
	}
	return players, nil
}

// CreatePlayer 新增选手档案，唯一约束冲突映射为领域错误。
func (r *playerRepo) CreatePlayer(ctx context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	po, err := r.data.db.Player.Create().
		SetPlayerNo(p.PlayerNo).
		SetName(p.Name).
		SetNillableIDCardHash(p.IDCardHash).
		SetIDType(p.IDType).
		SetNillableGender(p.Gender).
		SetNillableBirthDate(p.BirthDate).
		SetNillableNationality(p.Nationality).
		SetNillableAvatarPath(p.AvatarPath).
		SetNillableMergedInto(p.MergedInto).
		Save(ctx)
	if err != nil {
		return nil, mapPlayerConstraintError(err)
	}
	return toBizPlayer(po), nil
}

// UpdatePlayer 更新选手档案；可空字段为 nil 时显式清空。
func (r *playerRepo) UpdatePlayer(ctx context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	update := r.data.db.Player.UpdateOneID(p.ID).
		SetName(p.Name).
		SetIDType(p.IDType)

	applyNullablePlayerString(p.IDCardHash,
		func(v string) { update.SetIDCardHash(v) },
		func() { update.ClearIDCardHash() })
	applyNullablePlayerString(p.Gender,
		func(v string) { update.SetGender(v) },
		func() { update.ClearGender() })
	applyNullablePlayerString(p.Nationality,
		func(v string) { update.SetNationality(v) },
		func() { update.ClearNationality() })
	applyNullablePlayerString(p.AvatarPath,
		func(v string) { update.SetAvatarPath(v) },
		func() { update.ClearAvatarPath() })
	if p.BirthDate != nil {
		update.SetBirthDate(*p.BirthDate)
	} else {
		update.ClearBirthDate()
	}
	if p.MergedInto != nil {
		update.SetMergedInto(*p.MergedInto)
	} else {
		update.ClearMergedInto()
	}

	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, playerbiz.ErrPlayerNotFound
		}
		return nil, mapPlayerConstraintError(err)
	}
	return toBizPlayer(po), nil
}

// applyNullablePlayerString 根据值是否为空执行写入或清空。
func applyNullablePlayerString(v *string, set func(string), clear func()) {
	if v == nil {
		clear()
		return
	}
	set(*v)
}
