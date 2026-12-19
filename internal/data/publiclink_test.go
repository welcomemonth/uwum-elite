package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
)

func TestPublicLinkRepo_CRUD(t *testing.T) {
	d := newTestData(t)
	repo := NewPublicLinkRepo(d)
	ctx := context.Background()
	adminID := uuid.New()
	title := "2027 抽签"
	cfg := `{"schema_version":1}`

	created, err := repo.CreatePublicLink(ctx, &linkbiz.PublicLink{
		Token:            "tokenAAAA11112222",
		Kind:             linkbiz.KindLottery,
		Title:            &title,
		AuthPolicy:       linkbiz.AuthPolicyWechatOAuth,
		Status:           linkbiz.StatusActive,
		Config:           &cfg,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建公共链接失败: %v", err)
	}
	if created.ID == uuid.Nil || created.CreatedAt.IsZero() {
		t.Fatalf("创建结果异常: %+v", created)
	}
	// token 唯一约束
	_, err = repo.CreatePublicLink(ctx, &linkbiz.PublicLink{
		Token: "tokenAAAA11112222", Kind: linkbiz.KindLottery,
		AuthPolicy: linkbiz.AuthPolicyWechatOAuth, Status: linkbiz.StatusActive,
	})
	if err != linkbiz.ErrPublicLinkTokenConflict {
		t.Fatalf("重复 token 应返回 ErrPublicLinkTokenConflict，实际=%v", err)
	}

	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.Token != "tokenAAAA11112222" || got.Config == nil || *got.Config != cfg {
		t.Fatalf("详情查询异常: got=%+v err=%v", got, err)
	}
	byToken, err := repo.FindByToken(ctx, "tokenAAAA11112222")
	if err != nil || byToken.ID != created.ID {
		t.Fatalf("按 token 查询异常: got=%+v err=%v", byToken, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("不存在应返回 ErrPublicLinkNotFound，实际=%v", err)
	}
	if _, err := repo.FindByToken(ctx, "missing"); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("token 不存在应返回 ErrPublicLinkNotFound，实际=%v", err)
	}

	// 更新：可空字段清空、状态/ token 变更
	start := time.Now().UTC()
	created.Status = linkbiz.StatusDisabled
	created.Token = "tokenBBBB33334444"
	created.Title = nil
	created.Config = nil
	created.StartAt = &start
	updated, err := repo.UpdatePublicLink(ctx, created)
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Status != linkbiz.StatusDisabled || updated.Token != "tokenBBBB33334444" {
		t.Fatalf("状态/token 未更新: %+v", updated)
	}
	if updated.Title != nil || updated.Config != nil || updated.StartAt == nil {
		t.Fatalf("可空字段未正确清空/写入: %+v", updated)
	}
	if _, err := repo.FindByToken(ctx, "tokenAAAA11112222"); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("旧 token 应已失效，实际=%v", err)
	}
	if _, err := repo.UpdatePublicLink(ctx, &linkbiz.PublicLink{ID: uuid.New(), Token: "x", Kind: linkbiz.KindLottery, AuthPolicy: linkbiz.AuthPolicyWechatOAuth, Status: linkbiz.StatusActive}); err != linkbiz.ErrPublicLinkNotFound {
		t.Fatalf("更新不存在应返回 ErrPublicLinkNotFound，实际=%v", err)
	}
}

func TestPublicLinkRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewPublicLinkRepo(d)
	ctx := context.Background()
	for i, token := range []string{"tokenPaginate000001", "tokenPaginate000002", "tokenPaginate000003"} {
		kind := linkbiz.KindAudioReview
		policy := linkbiz.AuthPolicyNone
		if i == 0 {
			kind = linkbiz.KindLottery
			policy = linkbiz.AuthPolicyWechatOAuth
		}
		if _, err := repo.CreatePublicLink(ctx, &linkbiz.PublicLink{
			Token: token, Kind: kind, AuthPolicy: policy, Status: linkbiz.StatusActive,
		}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListPublicLinks(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	all, err := repo.ListPublicLinks(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表异常: len=%d err=%v", len(all), err)
	}
}
