package season

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	seasonv1 "github.com/welcomemonth/uwum-elite/api/season/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// fakeSeasonRepo 是内存版 SeasonRepo，用于隔离 biz 逻辑，不依赖 data 层。
type fakeSeasonRepo struct {
	items          map[uuid.UUID]*Season
	activateCalls  int
	archiveCalls   int
	deleteCalls    int
	lastActivateAt time.Time
}

func newFakeSeasonRepo() *fakeSeasonRepo {
	return &fakeSeasonRepo{items: make(map[uuid.UUID]*Season)}
}

func (r *fakeSeasonRepo) FindByID(_ context.Context, id uuid.UUID) (*Season, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrSeasonNotFound
	}
	// 返回副本，避免测试里调用方修改影响仓储内部状态
	cp := *s
	return &cp, nil
}

func (r *fakeSeasonRepo) ListSeasons(context.Context, ...biz.ListOption) ([]*Season, error) {
	out := make([]*Season, 0, len(r.items))
	for _, s := range r.items {
		cp := *s
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeSeasonRepo) CreateSeason(_ context.Context, s *Season) (*Season, error) {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	cp := *s
	r.items[s.ID] = &cp
	return s, nil
}

func (r *fakeSeasonRepo) UpdateSeason(_ context.Context, s *Season) (*Season, error) {
	if _, ok := r.items[s.ID]; !ok {
		return nil, ErrSeasonNotFound
	}
	cp := *s
	r.items[s.ID] = &cp
	return s, nil
}

func (r *fakeSeasonRepo) DeleteSeason(_ context.Context, id uuid.UUID) error {
	if _, ok := r.items[id]; !ok {
		return ErrSeasonNotFound
	}
	r.deleteCalls++
	delete(r.items, id)
	return nil
}

func (r *fakeSeasonRepo) ActivateSeason(_ context.Context, id uuid.UUID, now time.Time) (*Season, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrSeasonNotFound
	}
	r.activateCalls++
	r.lastActivateAt = now
	s.Status = SeasonStatusActive
	s.ArchivedAt = nil
	cp := *s
	return &cp, nil
}

func (r *fakeSeasonRepo) ArchiveSeason(_ context.Context, id uuid.UUID, now time.Time) (*Season, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrSeasonNotFound
	}
	r.archiveCalls++
	s.Status = SeasonStatusArchived
	s.ArchivedAt = &now
	cp := *s
	return &cp, nil
}

// requireSeasonReason 断言错误存在且 reason 与预期一致。
func requireSeasonReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateSeason_DefaultsToUpcoming(t *testing.T) {
	repo := newFakeSeasonRepo()
	uc := NewSeasonUsecase(repo, nil)
	archived := time.Now()

	got, err := uc.CreateSeason(context.Background(), &Season{
		Name:       "2027 赛季",
		Status:     SeasonStatusActive,
		ArchivedAt: &archived,
	})
	if err != nil {
		t.Fatalf("创建赛季失败: %v", err)
	}
	if got.Status != SeasonStatusUpcoming {
		t.Fatalf("新建赛季状态应为 upcoming，实际=%s", got.Status)
	}
	if got.ArchivedAt != nil {
		t.Fatal("新建赛季 archived_at 应为空")
	}
}

func TestCreateSeason_Validation(t *testing.T) {
	uc := NewSeasonUsecase(newFakeSeasonRepo(), nil)

	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		in   *Season
	}{
		{name: "空名称", in: &Season{Name: "   "}},
		{name: "结束日期早于开始日期", in: &Season{Name: "2027", StartDate: &start, EndDate: &end}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateSeason(context.Background(), tc.in)
			requireSeasonReason(t, err, seasonv1.ErrorReason_INVALID_SEASON_PARAMETER.String())
		})
	}
}

func TestUpdateSeason_ArchivedRejected(t *testing.T) {
	repo := newFakeSeasonRepo()
	id := uuid.New()
	repo.items[id] = &Season{ID: id, Name: "旧", Status: SeasonStatusArchived}

	uc := NewSeasonUsecase(repo, nil)
	_, err := uc.UpdateSeason(context.Background(), &Season{ID: id, Name: "新"})
	requireSeasonReason(t, err, seasonv1.ErrorReason_INVALID_SEASON_STATUS.String())
}

func TestUpdateSeason_PreservesProtectedFields(t *testing.T) {
	repo := newFakeSeasonRepo()
	id := uuid.New()
	archived := time.Now()
	repo.items[id] = &Season{
		ID:         id,
		Name:       "旧名称",
		Status:     SeasonStatusActive,
		GroupRules: `{"schema_version":1}`,
		ArchivedAt: &archived,
	}

	uc := NewSeasonUsecase(repo, nil)
	got, err := uc.UpdateSeason(context.Background(), &Season{
		ID:         id,
		Name:       "新名称",
		Status:     SeasonStatusArchived,
		GroupRules: "被篡改",
	})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if got.Name != "新名称" {
		t.Fatalf("名称未更新，实际=%s", got.Name)
	}
	if got.Status != SeasonStatusActive {
		t.Fatalf("更新接口不应改变状态，实际=%s", got.Status)
	}
	if got.GroupRules != `{"schema_version":1}` {
		t.Fatalf("group_rules 应保持不变，实际=%s", got.GroupRules)
	}
}

func TestActivateSeason(t *testing.T) {
	repo := newFakeSeasonRepo()
	id := uuid.New()
	repo.items[id] = &Season{ID: id, Name: "2027", Status: SeasonStatusUpcoming}
	uc := NewSeasonUsecase(repo, nil)

	got, err := uc.ActivateSeason(context.Background(), id)
	if err != nil {
		t.Fatalf("激活失败: %v", err)
	}
	if got.Status != SeasonStatusActive {
		t.Fatalf("激活后状态应为 active，实际=%s", got.Status)
	}
	if repo.activateCalls != 1 || repo.lastActivateAt.IsZero() {
		t.Fatal("应调用一次仓储 ActivateSeason 并传入时间")
	}
}

func TestActivateSeason_OnlyUpcoming(t *testing.T) {
	repo := newFakeSeasonRepo()
	activeID := uuid.New()
	archivedID := uuid.New()
	repo.items[activeID] = &Season{ID: activeID, Status: SeasonStatusActive}
	repo.items[archivedID] = &Season{ID: archivedID, Status: SeasonStatusArchived}
	uc := NewSeasonUsecase(repo, nil)

	for _, id := range []uuid.UUID{activeID, archivedID} {
		_, err := uc.ActivateSeason(context.Background(), id)
		requireSeasonReason(t, err, seasonv1.ErrorReason_INVALID_SEASON_STATUS.String())
	}
	if repo.activateCalls != 0 {
		t.Fatal("状态不允许时不应调用仓储")
	}
}

func TestArchiveSeason(t *testing.T) {
	repo := newFakeSeasonRepo()
	id := uuid.New()
	repo.items[id] = &Season{ID: id, Status: SeasonStatusActive}
	uc := NewSeasonUsecase(repo, nil)

	got, err := uc.ArchiveSeason(context.Background(), id)
	if err != nil {
		t.Fatalf("归档失败: %v", err)
	}
	if got.Status != SeasonStatusArchived || got.ArchivedAt == nil {
		t.Fatalf("归档后状态/时间不正确: status=%s archived_at=%v", got.Status, got.ArchivedAt)
	}

	// 重复归档应被拒绝
	_, err = uc.ArchiveSeason(context.Background(), id)
	requireSeasonReason(t, err, seasonv1.ErrorReason_INVALID_SEASON_STATUS.String())
}

func TestDeleteSeason_OnlyUpcoming(t *testing.T) {
	repo := newFakeSeasonRepo()
	upcomingID := uuid.New()
	activeID := uuid.New()
	repo.items[upcomingID] = &Season{ID: upcomingID, Status: SeasonStatusUpcoming}
	repo.items[activeID] = &Season{ID: activeID, Status: SeasonStatusActive}
	uc := NewSeasonUsecase(repo, nil)

	if _, err := uc.GetSeason(context.Background(), upcomingID); err != nil {
		t.Fatalf("预置数据读取失败: %v", err)
	}

	// active 不可删除
	err := uc.DeleteSeason(context.Background(), activeID)
	requireSeasonReason(t, err, seasonv1.ErrorReason_INVALID_SEASON_STATUS.String())
	if repo.deleteCalls != 0 {
		t.Fatal("删除被拒绝时不应调用仓储")
	}

	// upcoming 可删除
	if err := uc.DeleteSeason(context.Background(), upcomingID); err != nil {
		t.Fatalf("删除 upcoming 赛季失败: %v", err)
	}
	if repo.deleteCalls != 1 {
		t.Fatalf("应调用一次仓储删除，实际=%d", repo.deleteCalls)
	}
}

func TestOperation_NotFound(t *testing.T) {
	uc := NewSeasonUsecase(newFakeSeasonRepo(), nil)
	_, err := uc.GetSeason(context.Background(), uuid.New())
	requireSeasonReason(t, err, seasonv1.ErrorReason_SEASON_NOT_FOUND.String())
}
