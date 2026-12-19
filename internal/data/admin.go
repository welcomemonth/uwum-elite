package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entadmin "github.com/welcomemonth/uwum-elite/internal/data/ent/admin"
)

func convertAdmin(po *ent.Admin) *adminbiz.Admin {
	if po == nil {
		return nil
	}
	name := ""
	if po.Name != nil {
		name = *po.Name
	}
	return &adminbiz.Admin{
		ID: po.ID, Username: po.Username, Name: name, PasswordHash: po.PasswordHash,
		Role: po.Role, Status: po.Status, LastLoginAt: po.LastLoginAt,
		CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func mapAdminConstraintError(err error) error {
	if ent.IsConstraintError(err) && strings.Contains(err.Error(), "username") {
		return adminbiz.ErrAdminUsernameExists
	}
	return err
}

type adminRepo struct {
	data *Data
}

// NewAdminRepo 创建管理员仓储。
func NewAdminRepo(data *Data) adminbiz.AdminRepo {
	return &adminRepo{data: data}
}

func (r *adminRepo) FindByID(ctx context.Context, id uuid.UUID) (*adminbiz.Admin, error) {
	po, err := r.data.db.Admin.Query().Where(entadmin.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, err
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) FindByUsername(ctx context.Context, username string) (*adminbiz.Admin, error) {
	po, err := r.data.db.Admin.Query().Where(entadmin.UsernameEQ(username)).Only(ctx)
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
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*adminbiz.Admin, 0, len(pos))
	for _, po := range pos {
		out = append(out, convertAdmin(po))
	}
	return out, nil
}

func (r *adminRepo) CreateAdmin(ctx context.Context, a *adminbiz.Admin) (*adminbiz.Admin, error) {
	create := r.data.db.Admin.Create().
		SetUsername(a.Username).
		SetPasswordHash(a.PasswordHash).
		SetRole(a.Role).
		SetStatus(a.Status)
	if a.Name != "" {
		create.SetName(a.Name)
	}
	po, err := create.Save(ctx)
	if err != nil {
		return nil, mapAdminConstraintError(err)
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) UpdateAdmin(ctx context.Context, a *adminbiz.Admin) (*adminbiz.Admin, error) {
	update := r.data.db.Admin.UpdateOneID(a.ID)
	if a.Username != "" {
		update.SetUsername(a.Username)
	}
	if a.Name != "" {
		update.SetName(a.Name)
	} else {
		update.ClearName()
	}
	if a.Role != "" {
		update.SetRole(a.Role)
	}
	if a.Status != "" {
		update.SetStatus(a.Status)
	}
	if a.PasswordHash != "" {
		update.SetPasswordHash(a.PasswordHash)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, adminbiz.ErrAdminNotFound
		}
		return nil, mapAdminConstraintError(err)
	}
	return convertAdmin(po), nil
}

func (r *adminRepo) DeleteAdmin(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.Admin.UpdateOneID(id).
		SetStatus(adminbiz.StatusDisabled).
		Exec(ctx)
	if ent.IsNotFound(err) {
		return adminbiz.ErrAdminNotFound
	}
	return err
}

func (r *adminRepo) UpdateLastLogin(ctx context.Context, id uuid.UUID, now time.Time) error {
	err := r.data.db.Admin.UpdateOneID(id).
		SetLastLoginAt(now).
		Exec(ctx)
	if ent.IsNotFound(err) {
		return adminbiz.ErrAdminNotFound
	}
	return err
}
