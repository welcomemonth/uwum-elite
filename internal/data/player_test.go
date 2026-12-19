package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
)

func TestPlayerRepo_CRUD(t *testing.T) {
	d := newTestData(t)
	repo := NewPlayerRepo(d)
	ctx := context.Background()

	gender := "female"
	nationality := "CN"
	hash := "hash-a"
	birth := time.Date(2015, 5, 1, 0, 0, 0, 0, time.UTC)
	created, err := repo.CreatePlayer(ctx, &playerbiz.Player{
		PlayerNo:    "a8K2mP9x",
		Name:        "张小雨",
		IDCardHash:  &hash,
		IDType:      playerbiz.IDTypeIDCard,
		Gender:      &gender,
		BirthDate:   &birth,
		Nationality: &nationality,
	})
	if err != nil {
		t.Fatalf("创建选手失败: %v", err)
	}
	if created.ID == uuid.Nil {
		t.Fatal("应生成主键 UUID")
	}

	// 查询：ID / player_no / 证件号哈希
	byID, err := repo.FindByID(ctx, created.ID)
	if err != nil || byID.Name != "张小雨" {
		t.Fatalf("按 ID 查询失败: %+v err=%v", byID, err)
	}
	if byID.Gender == nil || *byID.Gender != "female" || byID.BirthDate == nil || !byID.BirthDate.Equal(birth) {
		t.Fatalf("可空字段读取异常: %+v", byID)
	}
	byNo, err := repo.FindByPlayerNo(ctx, "a8K2mP9x")
	if err != nil || byNo.ID != created.ID {
		t.Fatalf("按编号查询失败: %v", err)
	}
	byHash, err := repo.FindByIDCardHash(ctx, "hash-a")
	if err != nil || byHash.ID != created.ID {
		t.Fatalf("按哈希查询失败: %v", err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err != playerbiz.ErrPlayerNotFound {
		t.Fatalf("不存在应返回 ErrPlayerNotFound，实际=%v", err)
	}
	if _, err := repo.FindByIDCardHash(ctx, "missing"); err != playerbiz.ErrPlayerNotFound {
		t.Fatalf("哈希不存在应返回 ErrPlayerNotFound，实际=%v", err)
	}

	// 唯一约束：player_no
	_, err = repo.CreatePlayer(ctx, &playerbiz.Player{
		PlayerNo: "a8K2mP9x", Name: "重号", IDType: playerbiz.IDTypeIDCard,
	})
	if err != playerbiz.ErrPlayerNoConflict {
		t.Fatalf("重复 player_no 应返回 ErrPlayerNoConflict，实际=%v", err)
	}
	// 唯一约束：id_card_hash
	_, err = repo.CreatePlayer(ctx, &playerbiz.Player{
		PlayerNo: "b7J3nQ2y", Name: "重证", IDCardHash: &hash, IDType: playerbiz.IDTypeIDCard,
	})
	if err != playerbiz.ErrPlayerIDCardExists {
		t.Fatalf("重复证件号哈希应返回 ErrPlayerIDCardExists，实际=%v", err)
	}

	// 更新：可空字段置空、合并指向写入、哈希冲突映射
	mergedInto := uuid.New()
	updated, err := repo.UpdatePlayer(ctx, &playerbiz.Player{
		ID:         created.ID,
		PlayerNo:   created.PlayerNo,
		Name:       "张小雨改",
		IDCardHash: &hash,
		IDType:     playerbiz.IDTypePassport,
		MergedInto: &mergedInto,
	})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Name != "张小雨改" || updated.Gender != nil || updated.BirthDate != nil || updated.Nationality != nil {
		t.Fatalf("可空字段应被清空: %+v", updated)
	}
	if updated.MergedInto == nil || *updated.MergedInto != mergedInto {
		t.Fatalf("merged_into 未写入: %v", updated.MergedInto)
	}

	otherHash := "hash-b"
	second, err := repo.CreatePlayer(ctx, &playerbiz.Player{
		PlayerNo: "c9L4oR3z", Name: "李四", IDCardHash: &otherHash, IDType: playerbiz.IDTypeIDCard,
	})
	if err != nil {
		t.Fatal(err)
	}
	conflictHash := "hash-a"
	_, err = repo.UpdatePlayer(ctx, &playerbiz.Player{
		ID: second.ID, PlayerNo: second.PlayerNo, Name: second.Name,
		IDCardHash: &conflictHash, IDType: playerbiz.IDTypeIDCard,
	})
	if err != playerbiz.ErrPlayerIDCardExists {
		t.Fatalf("更新为重复哈希应返回 ErrPlayerIDCardExists，实际=%v", err)
	}

	list, err := repo.ListPlayers(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("列表查询异常: len=%d err=%v", len(list), err)
	}
}

func TestPlayerRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewPlayerRepo(d)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := repo.CreatePlayer(ctx, &playerbiz.Player{
			PlayerNo: "no00000" + string(rune('a'+i)), Name: "选手", IDType: playerbiz.IDTypeIDCard,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 通过 ListOption 限制条数
	list, err := repo.ListPlayers(ctx, biz.ListLimit(2))
	if err != nil {
		t.Fatalf("分页查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("limit=2 应返回 2 条，实际=%d", len(list))
	}
}
