package player

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	playerv1 "github.com/welcomemonth/uwum-elite/api/player/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// fakePlayerRepo 是内存版 PlayerRepo，用于隔离测试 biz 规则。
type fakePlayerRepo struct {
	items       map[uuid.UUID]*Player
	createCalls int
	updateCalls int
}

func newFakePlayerRepo() *fakePlayerRepo {
	return &fakePlayerRepo{items: make(map[uuid.UUID]*Player)}
}

func (r *fakePlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *fakePlayerRepo) FindByPlayerNo(_ context.Context, playerNo string) (*Player, error) {
	for _, p := range r.items {
		if p.PlayerNo == playerNo {
			cp := *p
			return &cp, nil
		}
	}
	return nil, ErrPlayerNotFound
}

func (r *fakePlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, ErrPlayerNotFound
}

func (r *fakePlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*Player, error) {
	out := make([]*Player, 0, len(r.items))
	for _, p := range r.items {
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakePlayerRepo) CreatePlayer(_ context.Context, p *Player) (*Player, error) {
	r.createCalls++
	for _, existing := range r.items {
		if existing.PlayerNo == p.PlayerNo {
			return nil, ErrPlayerNoConflict
		}
		if p.IDCardHash != nil && existing.IDCardHash != nil && *existing.IDCardHash == *p.IDCardHash {
			return nil, ErrPlayerIDCardExists
		}
	}
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	cp := *p
	r.items[p.ID] = &cp
	return p, nil
}

func (r *fakePlayerRepo) UpdatePlayer(_ context.Context, p *Player) (*Player, error) {
	r.updateCalls++
	existing, ok := r.items[p.ID]
	if !ok {
		return nil, ErrPlayerNotFound
	}
	for id, other := range r.items {
		if id == p.ID {
			continue
		}
		if p.IDCardHash != nil && other.IDCardHash != nil && *other.IDCardHash == *p.IDCardHash {
			return nil, ErrPlayerIDCardExists
		}
	}
	// 保留已有审计/未变更字段由 biz 负责；仓储仅落库
	cp := *p
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = existing.CreatedAt
	}
	r.items[p.ID] = &cp
	return p, nil
}

func requirePlayerReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreatePlayer_GeneratesNoAndHashesIDCard(t *testing.T) {
	t.Setenv("ID_CARD_HMAC_KEY", "test-secret")
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)

	got, err := uc.CreatePlayer(context.Background(), &Player{Name: "张小雨"}, "11010119900101123x")
	if err != nil {
		t.Fatalf("创建选手失败: %v", err)
	}
	if len(got.PlayerNo) != 8 {
		t.Fatalf("player_no 应为 8 位，实际=%q", got.PlayerNo)
	}
	for _, ch := range got.PlayerNo {
		if !strings.ContainsRune(playerNoAlphabet, ch) {
			t.Fatalf("player_no 含非法字符: %q", got.PlayerNo)
		}
	}
	if got.IDType != IDTypeIDCard {
		t.Fatalf("默认证件类型应为 id_card，实际=%s", got.IDType)
	}
	if got.IDCardHash == nil || len(*got.IDCardHash) != 64 {
		t.Fatalf("证件号哈希应为 64 位十六进制，实际=%v", got.IDCardHash)
	}
	if *got.IDCardHash == "11010119900101123X" || strings.Contains(*got.IDCardHash, "110101") {
		t.Fatal("证件号哈希不应包含明文")
	}

	// 大小写/空白归一化后哈希一致
	other := NewPlayerUsecase(newFakePlayerRepo(), nil)
	normalized, err := other.CreatePlayer(context.Background(), &Player{Name: "李四"}, "  11010119900101123X  ")
	if err != nil {
		t.Fatal(err)
	}
	if *normalized.IDCardHash != *got.IDCardHash {
		t.Fatal("归一化后相同证件号应得到相同哈希")
	}
}

func TestCreatePlayer_WithoutIDCardAllowed(t *testing.T) {
	uc := NewPlayerUsecase(newFakePlayerRepo(), nil)
	got, err := uc.CreatePlayer(context.Background(), &Player{Name: "无证件"}, "")
	if err != nil {
		t.Fatalf("无证件号创建失败: %v", err)
	}
	if got.IDCardHash != nil {
		t.Fatalf("未传证件号时哈希应为空，实际=%v", *got.IDCardHash)
	}
}

func TestCreatePlayer_Validation(t *testing.T) {
	uc := NewPlayerUsecase(newFakePlayerRepo(), nil)
	genderBad := "other"
	birth := time.Date(2015, 5, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   *Player
	}{
		{name: "空姓名", in: &Player{Name: "  "}},
		{name: "非法证件类型", in: &Player{Name: "x", IDType: "license"}},
		{name: "非法性别", in: &Player{Name: "x", Gender: &genderBad}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreatePlayer(context.Background(), tc.in, "")
			requirePlayerReason(t, err, playerv1.ErrorReason_INVALID_PLAYER_PARAMETER.String())
		})
	}
	// 合法字段
	if _, err := uc.CreatePlayer(context.Background(), &Player{
		Name: "合法", IDType: IDTypePassport, BirthDate: &birth, Gender: strPtr("female"),
	}, "E12345678"); err != nil {
		t.Fatalf("合法选手创建失败: %v", err)
	}
}

func TestCreatePlayer_DuplicateIDCard(t *testing.T) {
	uc := NewPlayerUsecase(newFakePlayerRepo(), nil)
	if _, err := uc.CreatePlayer(context.Background(), &Player{Name: "甲"}, "110101199001011234"); err != nil {
		t.Fatal(err)
	}
	_, err := uc.CreatePlayer(context.Background(), &Player{Name: "乙"}, "110101199001011234")
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_ID_CARD_EXISTS.String())
}

func TestGetAndListPlayers(t *testing.T) {
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)
	created, err := uc.CreatePlayer(context.Background(), &Player{Name: "张小雨"}, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := uc.GetPlayer(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got.Name != "张小雨" {
		t.Fatalf("查询结果异常: %+v", got)
	}
	list, err := uc.ListPlayers(context.Background())
	if err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("应返回 1 条，实际=%d", len(list))
	}
	_, err = uc.GetPlayer(context.Background(), uuid.New())
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_NOT_FOUND.String())
}

func TestUpdatePlayer_PreservesImmutableFields(t *testing.T) {
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)
	created, err := uc.CreatePlayer(context.Background(), &Player{Name: "旧名"}, "110101199001011234")
	if err != nil {
		t.Fatal(err)
	}
	// 不传新证件号：保留原哈希与 player_no
	updated, err := uc.UpdatePlayer(context.Background(), &Player{
		ID:       created.ID,
		Name:     "新名",
		PlayerNo: "篡改编号",
		IDType:   IDTypeIDCard,
		Gender:   strPtr("male"),
	}, "")
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Name != "新名" || updated.PlayerNo != created.PlayerNo {
		t.Fatalf("更新结果异常: name=%s player_no=%s", updated.Name, updated.PlayerNo)
	}
	if updated.IDCardHash == nil || *updated.IDCardHash != *created.IDCardHash {
		t.Fatal("未传新证件号时应保留原哈希")
	}

	// 传新证件号：重算哈希
	updated2, err := uc.UpdatePlayer(context.Background(), &Player{ID: created.ID, Name: "新名", IDType: IDTypeIDCard}, "E99999999")
	if err != nil {
		t.Fatalf("更新证件号失败: %v", err)
	}
	if updated2.IDCardHash == nil || *updated2.IDCardHash == *created.IDCardHash {
		t.Fatal("传入新证件号后哈希应更新")
	}
}

func TestUpdatePlayer_RejectsMergedAndValidation(t *testing.T) {
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)
	created, err := uc.CreatePlayer(context.Background(), &Player{Name: "旧名"}, "")
	if err != nil {
		t.Fatal(err)
	}
	// 非法姓名
	_, err = uc.UpdatePlayer(context.Background(), &Player{ID: created.ID, Name: " "}, "")
	requirePlayerReason(t, err, playerv1.ErrorReason_INVALID_PLAYER_PARAMETER.String())

	// 已合并档案不可编辑
	target := uuid.New()
	repo.items[created.ID].MergedInto = &target
	_, err = uc.UpdatePlayer(context.Background(), &Player{ID: created.ID, Name: "新名"}, "")
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_ALREADY_MERGED.String())
}

func TestMergePlayer(t *testing.T) {
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)
	src, err := uc.CreatePlayer(context.Background(), &Player{Name: "来源"}, "110101199001011234")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := uc.CreatePlayer(context.Background(), &Player{Name: "目标"}, "E12345678")
	if err != nil {
		t.Fatal(err)
	}

	// 合并到自身
	_, err = uc.MergePlayer(context.Background(), src.ID, src.ID)
	requirePlayerReason(t, err, playerv1.ErrorReason_INVALID_PLAYER_MERGE.String())

	// 正常合并
	merged, err := uc.MergePlayer(context.Background(), src.ID, dst.ID)
	if err != nil {
		t.Fatalf("合并失败: %v", err)
	}
	if merged.MergedInto == nil || *merged.MergedInto != dst.ID {
		t.Fatalf("merged_into 未指向目标: %v", merged.MergedInto)
	}

	// 已合并档案不能再次合并
	_, err = uc.MergePlayer(context.Background(), src.ID, dst.ID)
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_ALREADY_MERGED.String())

	// 目标已合并也不允许
	src2, _ := uc.CreatePlayer(context.Background(), &Player{Name: "来源2"}, "")
	_, err = uc.MergePlayer(context.Background(), src2.ID, src.ID)
	requirePlayerReason(t, err, playerv1.ErrorReason_INVALID_PLAYER_MERGE.String())

	// 不存在
	_, err = uc.MergePlayer(context.Background(), uuid.New(), dst.ID)
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_NOT_FOUND.String())
	_, err = uc.MergePlayer(context.Background(), src2.ID, uuid.New())
	requirePlayerReason(t, err, playerv1.ErrorReason_PLAYER_NOT_FOUND.String())
}

func strPtr(s string) *string { return &s }

var _ PlayerRepo = (*fakePlayerRepo)(nil)

func TestFindPlayerByIdCard_NormalizesAndHashes(t *testing.T) {
	t.Setenv("ID_CARD_HMAC_KEY", "find-by-idcard-secret")
	repo := newFakePlayerRepo()
	uc := NewPlayerUsecase(repo, nil)
	ctx := context.Background()

	created, err := uc.CreatePlayer(ctx, &Player{Name: "张小雨", IDType: IDTypeIDCard}, "11010119900101123x")
	if err != nil {
		t.Fatalf("创建选手失败: %v", err)
	}
	// 首尾空白与大小写差异应归一化为同一哈希
	found, err := uc.FindPlayerByIdCard(ctx, " 11010119900101123X ", IDTypeIDCard)
	if err != nil || found.ID != created.ID {
		t.Fatalf("按证件号查找失败: got=%+v err=%v", found, err)
	}
	// 省略证件类型默认 id_card
	found, err = uc.FindPlayerByIdCard(ctx, "11010119900101123x", "")
	if err != nil || found.ID != created.ID {
		t.Fatalf("默认证件类型查找失败: got=%+v err=%v", found, err)
	}
	// 未建档
	if _, err := uc.FindPlayerByIdCard(ctx, "110101199909099999", IDTypeIDCard); !errors.Is(err, ErrPlayerNotFound) {
		t.Fatalf("不存在证件号应返回 ErrPlayerNotFound，实际=%v", err)
	}
	// 参数校验
	if _, err := uc.FindPlayerByIdCard(ctx, "  ", IDTypeIDCard); err == nil {
		t.Fatal("空证件号应校验失败")
	}
	if _, err := uc.FindPlayerByIdCard(ctx, "E123", "bogus"); err == nil {
		t.Fatal("非法证件类型应校验失败")
	}
}
