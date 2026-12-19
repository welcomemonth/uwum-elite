package data

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// TestSeasonConfigSettingsRepo 在临时 SQLite 上验证赛季规则键与敏感词 JSON 配置的持久化。
func TestSeasonConfigSettingsRepo(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewSettingRepo(d)

	seasonID := uuid.New()
	scoreKey := systembiz.SeasonScoreRulesKey(seasonID.String())
	prizeKey := systembiz.SeasonPrizeRulesKey(seasonID.String())
	if scoreKey != "season:"+seasonID.String()+":score_rules" {
		t.Fatalf("积分规则 key 约定异常: %s", scoreKey)
	}
	if prizeKey != "season:"+seasonID.String()+":prize_rules" {
		t.Fatalf("奖金规则 key 约定异常: %s", prizeKey)
	}

	scoreRules := `{"schema_version":1,"base_points":{"champion":120},"level_weights":{"grade_a":1.0},"size_bands":[{"min_players":0,"factor":1.0}]}`
	prizeRules := `{"schema_version":1,"grade_a":{"threshold":40,"high":{"champion":180000},"low":{"champion":90000}}}`
	sensitiveWords := `["禁词","banned"]`

	t1 := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	for _, tc := range []struct {
		key, value string
	}{
		{scoreKey, scoreRules},
		{prizeKey, prizeRules},
		{systembiz.SettingSensitiveWords, sensitiveWords},
	} {
		saved, err := repo.SaveSetting(ctx, tc.key, tc.value, t1)
		if err != nil {
			t.Fatalf("保存配置 %s 失败: %v", tc.key, err)
		}
		if saved.Key != tc.key || saved.Value != tc.value || saved.UpdatedAt == nil || !saved.UpdatedAt.Equal(t1) {
			t.Fatalf("保存配置 %s 返回异常: %+v", tc.key, saved)
		}
	}

	// 规则 JSON 可完整读回并解析，且落库 value 为合法 JSON。
	gotScore, err := repo.FindSetting(ctx, scoreKey)
	if err != nil || gotScore == nil {
		t.Fatalf("读取积分规则失败: %+v err=%v", gotScore, err)
	}
	var parsedScore map[string]any
	if err := json.Unmarshal([]byte(gotScore.Value), &parsedScore); err != nil {
		t.Fatalf("积分规则落库不是合法 JSON: %v", err)
	}
	gotPrize, err := repo.FindSetting(ctx, prizeKey)
	if err != nil || gotPrize == nil || !json.Valid([]byte(gotPrize.Value)) {
		t.Fatalf("奖金规则读取/JSON 校验失败: %+v err=%v", gotPrize, err)
	}

	// 更新保留 created_at、刷新 updated_at 与 value。
	t2 := t1.Add(time.Minute)
	updatedRules := `{"schema_version":1,"base_points":{"champion":200},"level_weights":{"grade_a":1.0},"size_bands":[{"min_players":0,"factor":1.0}]}`
	updated, err := repo.SaveSetting(ctx, scoreKey, updatedRules, t2)
	if err != nil {
		t.Fatalf("更新积分规则失败: %v", err)
	}
	if !updated.CreatedAt.Equal(t1) || !updated.UpdatedAt.Equal(t2) || updated.Value != updatedRules {
		t.Fatalf("更新配置时间戳/值异常: %+v", updated)
	}

	// 敏感词配置完整往返。
	gotWords, err := repo.FindSetting(ctx, systembiz.SettingSensitiveWords)
	if err != nil || gotWords == nil || gotWords.Value != sensitiveWords {
		t.Fatalf("读取敏感词配置异常: %+v err=%v", gotWords, err)
	}
	var words []string
	if err := json.Unmarshal([]byte(gotWords.Value), &words); err != nil || len(words) != 2 || words[0] != "禁词" {
		t.Fatalf("敏感词配置 JSON 解析异常: %v %v", words, err)
	}

	// 直接查 SQLite 确认 key 列与值一致。
	var raw string
	rows, err := d.db.QueryContext(ctx, `SELECT value FROM settings WHERE key = ?`, scoreKey)
	if err != nil {
		t.Fatalf("SQLite 查询 season 规则键失败: %v", err)
	}
	if !rows.Next() {
		rows.Close()
		t.Fatal("SQLite 未查到 season 规则键")
	}
	if err := rows.Scan(&raw); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if raw != updatedRules {
		t.Fatalf("SQLite 存储值不一致: got=%s", raw)
	}
	var count int
	rows, err = d.db.QueryContext(ctx, `SELECT COUNT(*) FROM settings WHERE key LIKE ?`, "season:"+seasonID.String()+":%")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		if err := rows.Scan(&count); err != nil {
			rows.Close()
			t.Fatal(err)
		}
	}
	rows.Close()
	if count != 2 {
		t.Fatalf("season 规则键数量异常: count=%d", count)
	}
}

// TestSensitiveWordsFilterWithSQLiteSettings 通过真实 settings 仓储验证资料文本敏感词过滤。
func TestSensitiveWordsFilterWithSQLiteSettings(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	settingRepo := NewSettingRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	_, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no35001", "20270101093000003501", "42000003501")

	uc := materialbiz.NewMaterialUsecase(
		NewMaterialRepo(d), NewRegistrationRepo(d), NewEventRepo(d), NewPlayerRepo(d),
		settingRepo, audit.Noop(),
	)

	// 写入敏感词配置后命中拦截
	if _, err := settingRepo.SaveSetting(ctx, systembiz.SettingSensitiveWords, `["禁词","banned"]`, time.Now().UTC()); err != nil {
		t.Fatalf("写入敏感词配置失败: %v", err)
	}
	_, err := uc.UpdateMaterialText(ctx, regID, &materialbiz.TextUpdate{ProgramName: strPtr("含有禁词的节目")})
	if errors.Reason(err) != materialv1.ErrorReason_MATERIAL_CONTAINS_SENSITIVE_WORD.String() {
		t.Fatalf("命中敏感词应返回 MATERIAL_CONTAINS_SENSITIVE_WORD，实际 err=%v", err)
	}
	// 拦截后不应写入文本资料
	var formCount int
	rows, err := d.db.QueryContext(ctx, `SELECT COUNT(*) FROM registration_forms WHERE registration_id = ?`, regID)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		if err := rows.Scan(&formCount); err != nil {
			rows.Close()
			t.Fatal(err)
		}
	}
	rows.Close()
	if formCount != 0 {
		t.Fatalf("命中敏感词不应落库资料，实际表单数=%d", formCount)
	}

	// 未命中允许保存
	snap, err := uc.UpdateMaterialText(ctx, regID, &materialbiz.TextUpdate{
		ProgramName: strPtr(" 春闺梦 "), TeacherName: strPtr("王老师"),
	})
	if err != nil {
		t.Fatalf("未命中敏感词应保存成功: %v", err)
	}
	if snap.ProgramName == nil || *snap.ProgramName != "春闺梦" {
		t.Fatalf("保存结果异常: %+v", snap)
	}

	// 非法 JSON / 空数组容错为不拦截
	for _, raw := range []string{`not-json`, `[]`, `{"words":["禁词"]}`} {
		if _, err := settingRepo.SaveSetting(ctx, systembiz.SettingSensitiveWords, raw, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		if _, err := uc.UpdateMaterialText(ctx, regID, &materialbiz.TextUpdate{ProgramName: strPtr("禁词节目")}); err != nil {
			t.Fatalf("配置 %q 应容错放行: %v", raw, err)
		}
	}

	// 配置行缺失同样放行
	if err := d.db.Settings.DeleteOneID(systembiz.SettingSensitiveWords).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateMaterialText(ctx, regID, &materialbiz.TextUpdate{ProgramName: strPtr("禁词节目")}); err != nil {
		t.Fatalf("配置缺失应放行: %v", err)
	}
}
