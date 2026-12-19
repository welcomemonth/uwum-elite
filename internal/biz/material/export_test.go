package material

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// TestListMissingMaterials_Unlimited 验证导出传入 Limit < 0 时返回全部匹配记录。
func TestListMissingMaterials_Unlimited(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	phone := "13800138000"

	// 25 条缺 photo 的候选记录：超过默认分页 20 条
	for i := 0; i < 25; i++ {
		regID := uuid.New()
		env.repo.candidates = append(env.repo.candidates, &MissingCandidate{
			RegistrationID: regID,
			EventID:        env.eventID,
			EventName:      "2027 资料测试赛",
			GroupID:        uuid.New(),
			Level:          "U11",
			DanceType:      "classical",
			PlayerNo:       "p" + uuid.NewString()[:7],
			PlayerName:     "选手",
			ContactPhone:   &phone,
		})
	}

	// 默认分页仍为 20
	page, total, err := env.uc.ListMissingMaterials(ctx, &MissingQuery{Offset: 0, Limit: 0, Now: now})
	if err != nil || total != 25 || len(page) != 20 {
		t.Fatalf("默认分页异常: total=%d len=%d err=%v", total, len(page), err)
	}
	// 导出无上限返回全部
	all, total, err := env.uc.ListMissingMaterials(ctx, &MissingQuery{Offset: 0, Limit: -1, Now: now})
	if err != nil || total != 25 || len(all) != 25 {
		t.Fatalf("无上限查询异常: total=%d len=%d err=%v", total, len(all), err)
	}
}
