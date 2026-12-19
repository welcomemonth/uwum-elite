package data

import (
	"context"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	entform "github.com/welcomemonth/uwum-elite/internal/data/ent/registrationform"
	entmaterial "github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
)

// materialArchiveRepo 实现 materialbiz.MaterialArchiveRepo。
type materialArchiveRepo struct {
	data *Data
}

// NewMaterialArchiveRepo 创建赛事媒体归档仓储，返回接口类型保持依赖倒置。
func NewMaterialArchiveRepo(data *Data) materialbiz.MaterialArchiveRepo {
	return &materialArchiveRepo{data: data}
}

// ListArchiveRecords 查询赛事有效报名（可选含已取消）的 active 照片/音频资料记录。
func (r *materialArchiveRepo) ListArchiveRecords(ctx context.Context, eventID uuid.UUID, includeCanceled bool) ([]*materialbiz.ArchiveRecord, error) {
	statuses := []string{string(regbiz.StatusActive)}
	if includeCanceled {
		statuses = append(statuses, string(regbiz.StatusCanceled))
	}
	regs, err := r.data.db.Registration.Query().
		Where(
			registration.EventIDEQ(eventID),
			registration.StatusIn(statuses...),
		).
		Order(registration.ByCreatedAt(sql.OrderAsc()), registration.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]*materialbiz.ArchiveRecord, 0)
	for _, reg := range regs {
		playerPO, err := r.data.db.Player.Get(ctx, reg.PlayerID)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		formPO, err := r.data.db.RegistrationForm.Query().
			Where(entform.IDEQ(reg.ID)).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		materials, err := r.data.db.RegistrationMaterial.Query().
			Where(
				entmaterial.RegistrationIDEQ(reg.ID),
				entmaterial.StatusEQ(materialbiz.StatusActive),
				entmaterial.KindIn(materialbiz.KindPhoto, materialbiz.KindAudio),
			).
			Order(entmaterial.ByUploadedAt(sql.OrderAsc()), entmaterial.ByID(sql.OrderAsc())).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range materials {
			rec := &materialbiz.ArchiveRecord{
				RegistrationID: reg.ID,
				PlayerID:       reg.PlayerID,
				PlayerName:     playerPO.Name,
				PlayerNo:       playerPO.PlayerNo,
				Kind:           m.Kind,
				Path:           m.Path,
				MimeType:       m.MimeType,
			}
			if formPO != nil {
				rec.ProgramName = formPO.ProgramName
			}
			records = append(records, rec)
		}
	}
	return records, nil
}
