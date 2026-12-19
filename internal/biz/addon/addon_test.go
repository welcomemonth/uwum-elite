package addon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	addonv1 "github.com/welcomemonth/uwum-elite/api/addon/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

type fakeAddonRepo struct {
	items       map[uuid.UUID]*AddOnService
	deleteCalls int
}

func newFakeAddonRepo() *fakeAddonRepo {
	return &fakeAddonRepo{items: make(map[uuid.UUID]*AddOnService)}
}

func (r *fakeAddonRepo) FindByID(_ context.Context, id uuid.UUID) (*AddOnService, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrAddOnServiceNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *fakeAddonRepo) ListAddOnServices(context.Context, ...biz.ListOption) ([]*AddOnService, error) {
	out := make([]*AddOnService, 0, len(r.items))
	for _, s := range r.items {
		cp := *s
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeAddonRepo) CreateAddOnService(_ context.Context, s *AddOnService) (*AddOnService, error) {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	cp := *s
	r.items[s.ID] = &cp
	return s, nil
}

func (r *fakeAddonRepo) UpdateAddOnService(_ context.Context, s *AddOnService) (*AddOnService, error) {
	if _, ok := r.items[s.ID]; !ok {
		return nil, ErrAddOnServiceNotFound
	}
	cp := *s
	r.items[s.ID] = &cp
	return s, nil
}

func (r *fakeAddonRepo) DeleteAddOnService(_ context.Context, id uuid.UUID) error {
	if _, ok := r.items[id]; !ok {
		return ErrAddOnServiceNotFound
	}
	r.deleteCalls++
	delete(r.items, id)
	return nil
}

func requireAddonReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateAddOnService_Success(t *testing.T) {
	repo := newFakeAddonRepo()
	uc := NewAddOnServiceUsecase(repo, nil)

	got, err := uc.CreateAddOnService(context.Background(), &AddOnService{
		Name:    " 赛事摄影 ",
		Price:   29900,
		Summary: "专业摄影师全程跟拍",
		Detail:  "包含舞台高清照片不少于 15 张。",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("创建增值服务失败: %v", err)
	}
	if got.Name != "赛事摄影" {
		t.Fatalf("名称应去除首尾空白，实际=%q", got.Name)
	}
	if got.Price != 29900 || !got.Enabled {
		t.Fatalf("创建结果异常: %+v", got)
	}
}

func TestCreateAddOnService_Validation(t *testing.T) {
	uc := NewAddOnServiceUsecase(newFakeAddonRepo(), nil)
	cases := []struct {
		name string
		in   *AddOnService
	}{
		{name: "空名称", in: &AddOnService{Name: "  ", Price: 100}},
		{name: "名称超长", in: &AddOnService{Name: strings.Repeat("测", 41), Price: 100}},
		{name: "负价格", in: &AddOnService{Name: "摄影", Price: -1}},
		{name: "摘要超长", in: &AddOnService{Name: "摄影", Price: 0, Summary: strings.Repeat("a", 101)}},
		{name: "详情超长", in: &AddOnService{Name: "摄影", Price: 0, Detail: strings.Repeat("a", 1001)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateAddOnService(context.Background(), tc.in)
			requireAddonReason(t, err, addonv1.ErrorReason_INVALID_ADD_ON_SERVICE_PARAMETER.String())
		})
	}

	// 边界值合法（按字符数计算，中文按 1 字符）
	if _, err := uc.CreateAddOnService(context.Background(), &AddOnService{
		Name:    strings.Repeat("测", 40),
		Price:   0,
		Summary: strings.Repeat("摘", 100),
		Detail:  strings.Repeat("详", 1000),
		Enabled: true,
	}); err != nil {
		t.Fatalf("边界值应合法: %v", err)
	}
}

func TestUpdateAddOnService(t *testing.T) {
	repo := newFakeAddonRepo()
	createdAt := time.Now().Add(-time.Hour)
	id := uuid.New()
	repo.items[id] = &AddOnService{
		ID: id, Name: "旧名", Price: 100, Summary: "旧摘要", Detail: "旧详情",
		Enabled: true, CreatedAt: createdAt,
	}
	uc := NewAddOnServiceUsecase(repo, nil)

	got, err := uc.UpdateAddOnService(context.Background(), &AddOnService{
		ID: id, Name: " 新名 ", Price: 200, Summary: "新摘要", Detail: "新详情", Enabled: false,
	})
	if err != nil {
		t.Fatalf("更新增值服务失败: %v", err)
	}
	if got.Name != "新名" || got.Price != 200 || got.Enabled {
		t.Fatalf("更新结果异常: %+v", got)
	}
	if !got.CreatedAt.Equal(createdAt) {
		t.Fatalf("应保留 createdAt，实际=%v", got.CreatedAt)
	}

	// 校验失败
	_, err = uc.UpdateAddOnService(context.Background(), &AddOnService{ID: id, Name: "", Price: 0})
	requireAddonReason(t, err, addonv1.ErrorReason_INVALID_ADD_ON_SERVICE_PARAMETER.String())
	// 不存在
	_, err = uc.UpdateAddOnService(context.Background(), &AddOnService{ID: uuid.New(), Name: "x", Price: 0})
	requireAddonReason(t, err, addonv1.ErrorReason_ADD_ON_SERVICE_NOT_FOUND.String())
}

func TestGetListDeleteAddOnService(t *testing.T) {
	repo := newFakeAddonRepo()
	uc := NewAddOnServiceUsecase(repo, nil)
	created, err := uc.CreateAddOnService(context.Background(), &AddOnService{Name: "摄影", Price: 100, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := uc.GetAddOnService(context.Background(), created.ID)
	if err != nil || got.Name != "摄影" {
		t.Fatalf("查询失败: %+v err=%v", got, err)
	}
	list, err := uc.ListAddOnServices(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("列表异常: len=%d err=%v", len(list), err)
	}
	_, err = uc.GetAddOnService(context.Background(), uuid.New())
	requireAddonReason(t, err, addonv1.ErrorReason_ADD_ON_SERVICE_NOT_FOUND.String())

	if err := uc.DeleteAddOnService(context.Background(), created.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if repo.deleteCalls != 1 {
		t.Fatalf("应调用一次删除，实际=%d", repo.deleteCalls)
	}
	err = uc.DeleteAddOnService(context.Background(), created.ID)
	requireAddonReason(t, err, addonv1.ErrorReason_ADD_ON_SERVICE_NOT_FOUND.String())
}

var _ AddOnServiceRepo = (*fakeAddonRepo)(nil)
