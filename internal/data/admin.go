package data

import (
	"context"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/admin"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
)

func convertAdmin(po *ent.Admin) *adminbiz.Admin {
	return &adminbiz.Admin{
		ID:        po.ID,
		Name:      po.Name,
		Email:     po.Email,
		Avatar:    po.Avatar,
		Access:    po.Access,
		Password:  po.Password,
		Status:    adminbiz.AdminStatus(po.Status),
		CreatedAt: po.CreatedAt,
		UpdatedAt: po.UpdatedAt,
	}
}

// notDeleted excludes soft-deleted rows. Every read goes through it, so a
// deleted admin is invisible above `data` without the caller opting in.
func notDeleted() predicate.Admin {
	return admin.StatusNEQ(int32(adminbiz.AdminStatusDeleted))
}

type adminRepo struct {
	data *Data
}

// NewAdminRepo creates a new AdminRepo instance.
func NewAdminRepo(data *Data) adminbiz.AdminRepo {
	return &adminRepo{
		data: data,
	}
}

func (r *adminRepo) FindByID(ctx context.Context, id uuid.UUID) (*adminbiz.Admin, error) {
	po, err := r.data.db.Admin.Query().Where(admin.IDEQ(id), notDeleted()).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, err
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) FindByName(ctx context.Context, name string) (*adminbiz.Admin, error) {
	po, err := r.data.db.Admin.Query().Where(admin.NameEQ(name), notDeleted()).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, err
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) FindByEmail(ctx context.Context, email string) (*adminbiz.Admin, error) {
	po, err := r.data.db.Admin.Query().Where(admin.EmailEQ(email), notDeleted()).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, err
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) ListAdmins(ctx context.Context, opts ...biz.ListOption) ([]*adminbiz.Admin, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Admin.Query().
		Where(notDeleted(), ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	var admins []*adminbiz.Admin
	for _, po := range pos {
		admins = append(admins, convertAdmin(po))
	}
	return admins, nil
}

func (r *adminRepo) CreateAdmin(ctx context.Context, admin *adminbiz.Admin) (*adminbiz.Admin, error) {
	create := r.data.db.Admin.Create().
		SetName(admin.Name).
		SetEmail(admin.Email).
		SetAvatar(admin.Avatar).
		SetAccess(admin.Access).
		SetPassword(admin.Password)
	// An unspecified status falls through to the column default.
	if admin.Status != adminbiz.AdminStatusUnspecified {
		create.SetStatus(int32(admin.Status))
	}
	po, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) UpdateAdmin(ctx context.Context, admin *adminbiz.Admin) (*adminbiz.Admin, error) {
	update := r.data.db.Admin.UpdateOneID(admin.ID).
		Where(notDeleted()).
		SetName(admin.Name).
		SetEmail(admin.Email).
		SetAccess(admin.Access).
		SetAvatar(admin.Avatar)
	// Only update the password if it's not empty
	if admin.Password != "" {
		update.SetPassword(admin.Password)
	}
	// An unspecified status leaves the stored one unchanged.
	if admin.Status != adminbiz.AdminStatusUnspecified {
		update.SetStatus(int32(admin.Status))
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, err
	}
	return convertAdmin(po), nil
}

// DeleteAdmin soft-deletes the row: the record stays in storage with a
// DELETED status, which every read in this repo filters out.
func (r *adminRepo) DeleteAdmin(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.Admin.UpdateOneID(id).
		Where(notDeleted()).
		SetStatus(int32(adminbiz.AdminStatusDeleted)).
		Exec(ctx)
	if ent.IsNotFound(err) {
		return adminbiz.ErrAdminNotFound
	}
	return err
}
