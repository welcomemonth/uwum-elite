package data

import (
	"context"
	"testing"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
)

func TestAddOnServiceRepo_CRUD(t *testing.T) {
	d := newTestData(t)
	repo := NewAddOnServiceRepo(d)
	ctx := context.Background()

	created, err := repo.CreateAddOnService(ctx, &addonbiz.AddOnService{
		Name:    "赛事摄影",
		Price:   29900,
		Summary: "专业摄影师全程跟拍",
		Detail:  "包含舞台高清照片不少于 15 张。",
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("创建增值服务失败: %v", err)
	}
	if created.ID == uuid.Nil || created.CreatedAt.IsZero() {
		t.Fatalf("创建结果异常: %+v", created)
	}

	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.Name != "赛事摄影" || got.Price != 29900 || !got.Enabled {
		t.Fatalf("查询结果异常: got=%+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err != addonbiz.ErrAddOnServiceNotFound {
		t.Fatalf("不存在应返回 ErrAddOnServiceNotFound，实际=%v", err)
	}

	// 更新
	created.Name = "赛事摄影（升级版）"
	created.Price = 39900
	created.Detail = "新增精修 10 张。"
	created.Enabled = false
	updated, err := repo.UpdateAddOnService(ctx, created)
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Name != "赛事摄影（升级版）" || updated.Price != 39900 || updated.Enabled {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatal("updated_at 更新不应改变 created_at")
	}

	// 分页列表
	for i, name := range []string{"选手化妆", "证书邮寄"} {
		if _, err := repo.CreateAddOnService(ctx, &addonbiz.AddOnService{
			Name: name, Price: int64(i+1) * 1000, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListAddOnServices(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	all, err := repo.ListAddOnServices(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表异常: len=%d err=%v", len(all), err)
	}

	// 删除
	if err := repo.DeleteAddOnService(ctx, created.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := repo.FindByID(ctx, created.ID); err != addonbiz.ErrAddOnServiceNotFound {
		t.Fatalf("删除后应不存在，实际=%v", err)
	}
	if err := repo.DeleteAddOnService(ctx, created.ID); err != addonbiz.ErrAddOnServiceNotFound {
		t.Fatalf("重复删除应返回 ErrAddOnServiceNotFound，实际=%v", err)
	}
}
