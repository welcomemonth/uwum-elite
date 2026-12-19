package data

import (
	"context"

	"github.com/google/uuid"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
)

// miniappRegistrationRepo 实现小程序公开接口所需的报名查询接口。
type miniappRegistrationRepo struct {
	data *Data
}

// NewMiniappRegistrationRepo 创建小程序公开接口报名查询仓储。
func NewMiniappRegistrationRepo(data *Data) miniappbiz.UserRegistrationRepo {
	return &miniappRegistrationRepo{data: data}
}

// ListActiveEventIDsByUser 查询用户有效报名（active）涉及的赛事 ID（去重）。
func (r *miniappRegistrationRepo) ListActiveEventIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	pos, err := r.data.db.Registration.Query().
		Where(
			registration.UserIDEQ(userID),
			registration.StatusEQ(string(regbiz.StatusActive)),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[uuid.UUID]bool, len(pos))
	ids := make([]uuid.UUID, 0, len(pos))
	for _, po := range pos {
		if !seen[po.EventID] {
			seen[po.EventID] = true
			ids = append(ids, po.EventID)
		}
	}
	return ids, nil
}
