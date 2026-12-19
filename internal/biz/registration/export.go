package registration

import (
	"context"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

// RegistrationExportRow 是报名名单导出的聚合行。
type RegistrationExportRow struct {
	OrderNo      string
	PlayerName   string
	PlayerNo     string
	Level        string
	DanceType    string
	Institution  string
	Completed    int
	Total        int
	MissingItems []string
	ContactPhone string
	Status       RegistrationStatus
	CreatedAt    time.Time
}

// RegistrationExportRepo 是报名名单导出的只读聚合查询接口，由 data 层实现。
type RegistrationExportRepo interface {
	// ListRegistrationExports 查询赛事报名名单并聚合选手、订单、资料完成度信息。
	ListRegistrationExports(context.Context, uuid.UUID, bool) ([]*RegistrationExportRow, error)
}

// RegistrationExportUsecase 负责报名名单导出查询。
type RegistrationExportUsecase struct {
	repo   RegistrationExportRepo
	events eventbiz.EventRepo
}

// NewRegistrationExportUsecase 创建报名名单导出用例。
func NewRegistrationExportUsecase(repo RegistrationExportRepo, events eventbiz.EventRepo) *RegistrationExportUsecase {
	return &RegistrationExportUsecase{repo: repo, events: events}
}

// ExportRegistrations 导出指定赛事报名名单。
// 默认仅包含 active 报名；includeCanceled 为 true 时一并包含 canceled（对账留档）。
// 赛事不存在时返回 eventbiz.ErrEventNotFound。
func (uc *RegistrationExportUsecase) ExportRegistrations(ctx context.Context, eventID uuid.UUID, includeCanceled bool) ([]*RegistrationExportRow, error) {
	if _, err := uc.events.FindByID(ctx, eventID); err != nil {
		return nil, err
	}
	return uc.repo.ListRegistrationExports(ctx, eventID, includeCanceled)
}
