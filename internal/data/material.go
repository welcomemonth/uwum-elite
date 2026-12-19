package data

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/materialcontact"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationform"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
)

// toBizRegistrationForm 将 Ent 的报名文本资料 PO 转换为领域模型 DO。
func toBizRegistrationForm(po *ent.RegistrationForm) *materialbiz.RegistrationForm {
	if po == nil {
		return nil
	}
	return &materialbiz.RegistrationForm{
		RegistrationID: po.ID,
		ProgramName:    po.ProgramName,
		TeacherName:    po.TeacherName,
		ExpressAddress: po.ExpressAddress,
		WorkIntro:      po.WorkIntro,
		SpecialReq:     po.SpecialReq,
		CreatedAt:      po.CreatedAt,
		UpdatedAt:      po.UpdatedAt,
	}
}

// toBizRegistrationMaterial 将 Ent 的报名资料文件 PO 转换为领域模型 DO。
func toBizRegistrationMaterial(po *ent.RegistrationMaterial) *materialbiz.RegistrationMaterial {
	if po == nil {
		return nil
	}
	return &materialbiz.RegistrationMaterial{
		ID:                po.ID,
		RegistrationID:    po.RegistrationID,
		Kind:              po.Kind,
		Path:              po.Path,
		OriginalName:      po.OriginalName,
		SizeBytes:         po.SizeBytes,
		MimeType:          po.MimeType,
		UploadedByUserID:  po.UploadedByUserID,
		UploadedByAdminID: po.UploadedByAdminID,
		Status:            po.Status,
		UploadedAt:        po.UploadedAt,
		DeletedAt:         po.DeletedAt,
		CleanedAt:         po.CleanedAt,
	}
}

// toBizMaterialContact 将 Ent 的催收记录 PO 转换为领域模型 DO。
func toBizMaterialContact(po *ent.MaterialContact) *materialbiz.MaterialContact {
	if po == nil {
		return nil
	}
	return &materialbiz.MaterialContact{
		ID:               po.ID,
		RegistrationID:   po.RegistrationID,
		Note:             po.Note,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
	}
}

// mapMaterialConstraintError 将唯一约束冲突映射为领域错误。
func mapMaterialConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "registration_materials") || strings.Contains(msg, "uq_registration_materials_active") {
		return materialbiz.ErrMaterialActiveConflict
	}
	return err
}

// materialRepo 实现 materialbiz.MaterialRepo。
type materialRepo struct {
	data      *Data
	uploadDir string
}

// NewMaterialRepo 创建报名资料仓储，返回接口类型以保持依赖倒置。
func NewMaterialRepo(data *Data) materialbiz.MaterialRepo {
	return &materialRepo{data: data, uploadDir: materialbiz.UploadDir()}
}

// GetMaterialBundle 返回文本资料、当前有效文件与催收历史（倒序）。
func (r *materialRepo) GetMaterialBundle(ctx context.Context, registrationID uuid.UUID) (*materialbiz.MaterialBundle, error) {
	bundle := &materialbiz.MaterialBundle{}

	formPO, err := r.data.db.RegistrationForm.Query().
		Where(registrationform.IDEQ(registrationID)).
		Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		bundle.Form = toBizRegistrationForm(formPO)
	}

	materials, err := r.data.db.RegistrationMaterial.Query().
		Where(
			registrationmaterial.RegistrationIDEQ(registrationID),
			registrationmaterial.StatusEQ(materialbiz.StatusActive),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range materials {
		switch m.Kind {
		case materialbiz.KindPhoto:
			bundle.Photo = toBizRegistrationMaterial(m)
		case materialbiz.KindAudio:
			bundle.Audio = toBizRegistrationMaterial(m)
		}
	}

	contacts, err := r.data.db.MaterialContact.Query().
		Where(materialcontact.RegistrationIDEQ(registrationID)).
		Order(
			materialcontact.ByCreatedAt(sql.OrderDesc()),
			materialcontact.ByID(sql.OrderDesc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	bundle.Contacts = make([]*materialbiz.MaterialContact, 0, len(contacts))
	for _, c := range contacts {
		bundle.Contacts = append(bundle.Contacts, toBizMaterialContact(c))
	}
	return bundle, nil
}

// SaveMaterialText 在同一事务内 upsert 文本资料，并按需更新报名单联系电话。
func (r *materialRepo) SaveMaterialText(ctx context.Context, registrationID uuid.UUID, form *materialbiz.RegistrationForm, setContactPhone bool, contactPhone *string, now time.Time) (*materialbiz.RegistrationForm, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	if _, err := tx.Registration.Get(ctx, registrationID); err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, regbiz.ErrRegistrationNotFound
		}
		return nil, err
	}

	var saved *ent.RegistrationForm
	_, err = tx.RegistrationForm.Query().Where(registrationform.IDEQ(registrationID)).Only(ctx)
	switch {
	case ent.IsNotFound(err):
		saved, err = tx.RegistrationForm.Create().
			SetID(registrationID).
			SetNillableProgramName(form.ProgramName).
			SetNillableTeacherName(form.TeacherName).
			SetNillableExpressAddress(form.ExpressAddress).
			SetNillableWorkIntro(form.WorkIntro).
			SetNillableSpecialReq(form.SpecialReq).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx)
	case err != nil:
		rollback()
		return nil, err
	default:
		update := tx.RegistrationForm.UpdateOneID(registrationID)
		applyMaterialText(form.ProgramName,
			func(v string) { update.SetProgramName(v) },
			func() { update.ClearProgramName() })
		applyMaterialText(form.TeacherName,
			func(v string) { update.SetTeacherName(v) },
			func() { update.ClearTeacherName() })
		applyMaterialText(form.ExpressAddress,
			func(v string) { update.SetExpressAddress(v) },
			func() { update.ClearExpressAddress() })
		applyMaterialText(form.WorkIntro,
			func(v string) { update.SetWorkIntro(v) },
			func() { update.ClearWorkIntro() })
		applyMaterialText(form.SpecialReq,
			func(v string) { update.SetSpecialReq(v) },
			func() { update.ClearSpecialReq() })
		update.SetUpdatedAt(now)
		saved, err = update.Save(ctx)
	}
	if err != nil {
		rollback()
		return nil, err
	}

	if setContactPhone {
		update := tx.Registration.UpdateOneID(registrationID)
		if contactPhone != nil {
			update.SetContactPhone(*contactPhone)
		} else {
			update.ClearContactPhone()
		}
		if _, err := update.Save(ctx); err != nil {
			rollback()
			if ent.IsNotFound(err) {
				return nil, regbiz.ErrRegistrationNotFound
			}
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRegistrationForm(saved), nil
}

// ReplaceMaterial 先写入新文件，再在事务内将旧有效行置 deleted 并插入新行；
// 照片会同步更新选手 avatar_path，提交后清理旧文件。
func (r *materialRepo) ReplaceMaterial(ctx context.Context, input *materialbiz.MaterialUpload) (*materialbiz.RegistrationMaterial, error) {
	if input == nil || input.Material == nil {
		return nil, fmt.Errorf("material upload is empty")
	}
	m := input.Material
	now := m.UploadedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if m.DeletedAt == nil {
		// 保留原始值，下面仅用于旧行时间
	}

	// 计算并写入新文件
	written := make([]string, 0, 2)
	cleanupWritten := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
	}
	fullPath, err := r.safeJoin(m.Path)
	if err != nil {
		return nil, err
	}
	if err := writeUploadFile(fullPath, input.Content); err != nil {
		return nil, err
	}
	written = append(written, fullPath)

	var avatarFullPath string
	if len(input.AvatarContent) > 0 && input.AvatarPath != "" {
		avatarFullPath, err = r.safeJoin(input.AvatarPath)
		if err != nil {
			cleanupWritten()
			return nil, err
		}
		if err := writeUploadFile(avatarFullPath, input.AvatarContent); err != nil {
			cleanupWritten()
			return nil, err
		}
		written = append(written, avatarFullPath)
	}

	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		cleanupWritten()
		return nil, err
	}
	rollback := func() {
		_ = tx.Rollback()
		cleanupWritten()
	}

	// 旧有效行置 deleted，记录待清理文件
	oldRows, err := tx.RegistrationMaterial.Query().
		Where(
			registrationmaterial.RegistrationIDEQ(m.RegistrationID),
			registrationmaterial.KindEQ(m.Kind),
			registrationmaterial.StatusEQ(materialbiz.StatusActive),
		).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	oldFiles := make([]string, 0, len(oldRows))
	for _, old := range oldRows {
		if _, err := tx.RegistrationMaterial.UpdateOneID(old.ID).
			SetStatus(materialbiz.StatusDeleted).
			SetDeletedAt(now).
			Save(ctx); err != nil {
			rollback()
			return nil, mapMaterialConstraintError(err)
		}
		oldFiles = append(oldFiles, old.Path)
	}

	created, err := tx.RegistrationMaterial.Create().
		SetRegistrationID(m.RegistrationID).
		SetKind(m.Kind).
		SetPath(m.Path).
		SetOriginalName(m.OriginalName).
		SetSizeBytes(m.SizeBytes).
		SetMimeType(m.MimeType).
		SetNillableUploadedByUserID(m.UploadedByUserID).
		SetNillableUploadedByAdminID(m.UploadedByAdminID).
		SetStatus(m.Status).
		SetUploadedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapMaterialConstraintError(err)
	}

	// 照片同步更新选手头像副本路径
	oldAvatarPath := ""
	if m.Kind == materialbiz.KindPhoto && input.PlayerID != uuid.Nil && input.AvatarPath != "" {
		playerPO, err := tx.Player.Get(ctx, input.PlayerID)
		if err != nil {
			rollback()
			return nil, err
		}
		if playerPO.AvatarPath != nil {
			oldAvatarPath = *playerPO.AvatarPath
		}
		if _, err := tx.Player.UpdateOneID(input.PlayerID).
			SetAvatarPath(input.AvatarPath).
			Save(ctx); err != nil {
			rollback()
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		cleanupWritten()
		return nil, err
	}

	// 事务提交后再清理旧文件，失败不影响主流程
	for _, rel := range oldFiles {
		if rel == "" || rel == m.Path {
			continue
		}
		if full, err := r.safeJoin(rel); err == nil {
			_ = os.Remove(full)
		}
	}
	if oldAvatarPath != "" && oldAvatarPath != input.AvatarPath {
		if full, err := r.safeJoin(oldAvatarPath); err == nil {
			_ = os.Remove(full)
		}
	}
	return toBizRegistrationMaterial(created), nil
}

// ListContacts 查询某报名的催收历史（按时间倒序）。
func (r *materialRepo) ListContacts(ctx context.Context, registrationID uuid.UUID) ([]*materialbiz.MaterialContact, error) {
	pos, err := r.data.db.MaterialContact.Query().
		Where(materialcontact.RegistrationIDEQ(registrationID)).
		Order(
			materialcontact.ByCreatedAt(sql.OrderDesc()),
			materialcontact.ByID(sql.OrderDesc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*materialbiz.MaterialContact, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizMaterialContact(po))
	}
	return out, nil
}

// CreateContact 追加一条催收记录。
func (r *materialRepo) CreateContact(ctx context.Context, contact *materialbiz.MaterialContact) (*materialbiz.MaterialContact, error) {
	create := r.data.db.MaterialContact.Create().
		SetRegistrationID(contact.RegistrationID).
		SetNillableNote(contact.Note).
		SetNillableCreatedByAdminID(contact.CreatedByAdminID)
	if !contact.CreatedAt.IsZero() {
		create.SetCreatedAt(contact.CreatedAt)
	}
	po, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizMaterialContact(po), nil
}

// ListCandidates 查询 active 报名并聚合赛事/选手/订单/资料/最近催收信息。
func (r *materialRepo) ListCandidates(ctx context.Context, filter *materialbiz.CandidateFilter) ([]*materialbiz.MissingCandidate, error) {
	query := r.data.db.Registration.Query().
		Where(registration.StatusEQ(string(regbiz.StatusActive)))
	if filter != nil {
		if filter.EventID != nil {
			query = query.Where(registration.EventIDEQ(*filter.EventID))
		}
		if filter.Level != "" {
			query = query.Where(registration.LevelEQ(filter.Level))
		}
		if filter.DanceType != "" {
			query = query.Where(registration.DanceTypeEQ(filter.DanceType))
		}
	}
	regs, err := query.
		Order(
			registration.ByCreatedAt(sql.OrderAsc()),
			registration.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*materialbiz.MissingCandidate, 0, len(regs))
	for _, reg := range regs {
		eventPO, err := r.data.db.Event.Get(ctx, reg.EventID)
		if err != nil {
			return nil, err
		}
		playerPO, err := r.data.db.Player.Get(ctx, reg.PlayerID)
		if err != nil {
			return nil, err
		}
		candidate := &materialbiz.MissingCandidate{
			RegistrationID:   reg.ID,
			EventID:          reg.EventID,
			EventName:        eventPO.Name,
			GroupID:          reg.GroupID,
			Level:            reg.Level,
			DanceType:        reg.DanceType,
			PlayerNo:         playerPO.PlayerNo,
			PlayerName:       playerPO.Name,
			ContactPhone:     reg.ContactPhone,
			MaterialDeadline: eventPO.MaterialCheckAt,
		}

		// 文本资料
		formPO, err := r.data.db.RegistrationForm.Query().
			Where(registrationform.IDEQ(reg.ID)).
			Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			candidate.Form = toBizRegistrationForm(formPO)
		}

		// 当前有效文件
		materials, err := r.data.db.RegistrationMaterial.Query().
			Where(
				registrationmaterial.RegistrationIDEQ(reg.ID),
				registrationmaterial.StatusEQ(materialbiz.StatusActive),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range materials {
			switch m.Kind {
			case materialbiz.KindPhoto:
				candidate.Photo = toBizRegistrationMaterial(m)
			case materialbiz.KindAudio:
				candidate.Audio = toBizRegistrationMaterial(m)
			}
		}

		// 最近一次催收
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
		if err == nil {
			at := latestContact.CreatedAt
			candidate.LatestContactAt = &at
		}

		// 关联订单号（registration_fee 明细）
		itemPO, err := r.data.db.OrderItem.Query().
			Where(
				orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
				orderitem.RefIDEQ(reg.ID),
			).
			Order(
				orderitem.ByCreatedAt(sql.OrderDesc()),
				orderitem.ByID(sql.OrderDesc()),
			).
			First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			orderPO, err := r.data.db.Order.Query().Where(order.IDEQ(itemPO.OrderID)).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return nil, err
			}
			if err == nil {
				no := orderPO.OrderNo
				candidate.OrderNo = &no
			}
		}
		out = append(out, candidate)
	}
	return out, nil
}

// safeJoin 将相对路径安全拼接到上传根目录，防止路径穿越。
func (r *materialRepo) safeJoin(rel string) (string, error) {
	return joinUploadPath(r.uploadDir, rel)
}

// joinUploadPath 将相对路径安全拼接到上传根目录，防止路径穿越。
func joinUploadPath(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == string(filepath.Separator) || filepath.IsAbs(clean) ||
		clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid upload relative path: %q", rel)
	}
	return filepath.Join(root, clean), nil
}

// writeUploadFile 创建目录并落盘文件。
func writeUploadFile(fullPath string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(fullPath, content, 0o644)
}

// applyMaterialText 根据指针是否为空执行文本字段写入或清空。
func applyMaterialText(v *string, set func(string), clear func()) {
	if v == nil {
		clear()
		return
	}
	set(*v)
}
