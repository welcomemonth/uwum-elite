package miniapp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

func TestGetConfig_ContentSummariesAndAdvanceQuota(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	seasonID := uuid.New()
	seasonAt := now.Add(-2 * time.Hour)
	contentAt := now.Add(time.Minute)
	quotaAt := now.Add(2 * time.Minute)
	longText := strings.Repeat("长文本", 40)

	seasons := map[uuid.UUID]*seasonbiz.Season{
		seasonID: {
			ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive,
			CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: seasonAt,
		},
	}
	settings := map[string]*systembiz.Content{
		"points_rules_desc":             {Key: "points_rules_desc", Value: `{"text":"积分规则说明"}`, UpdatedAt: &contentAt},
		"event_faq":                     {Key: "event_faq", Value: `{"title":"赛事 FAQ 标题","text":"  常见\n问题  "}`, UpdatedAt: &contentAt},
		"official_account":              {Key: "official_account", Value: `{"title":"优舞盟公众号","image_url":"/static/content/qr.png"}`, UpdatedAt: &contentAt},
		"announcement":                  {Key: "announcement", Value: `{"text":"` + longText + `"}`, UpdatedAt: &contentAt},
		systembiz.SettingSensitiveWords: {Key: systembiz.SettingSensitiveWords, Value: `["禁词"]`, UpdatedAt: &now},
		systembiz.SettingAdvanceQuota:   {Key: systembiz.SettingAdvanceQuota, Value: `25`, UpdatedAt: &quotaAt},
		"unrelated_private_setting":     {Key: "unrelated_private_setting", Value: `{"secret":"别泄露"}`, UpdatedAt: &quotaAt},
	}
	uc, _, _, _, _, _ := newTestUsecase(map[uuid.UUID]*eventbiz.Event{}, nil, seasons, settings, nil)

	cfg, err := uc.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig failed: %v", err)
	}
	if cfg.AdvanceQuota != 25 {
		t.Fatalf("advance_quota 应读取 settings: got=%d", cfg.AdvanceQuota)
	}
	if cfg.UpdatedAt == nil || !cfg.UpdatedAt.Equal(quotaAt) {
		t.Fatalf("updatedAt 应包含公开内容与晋级名额配置时间: got=%v want=%v", cfg.UpdatedAt, quotaAt)
	}
	if len(cfg.Contents) != len(publicContentKeys) {
		t.Fatalf("应返回四个公开内容摘要，实际=%d", len(cfg.Contents))
	}
	for i, key := range publicContentKeys {
		if cfg.Contents[i].Key != key {
			t.Fatalf("摘要顺序异常: idx=%d key=%s want=%s", i, cfg.Contents[i].Key, key)
		}
		if cfg.Contents[i].UpdatedAt == nil || !cfg.Contents[i].UpdatedAt.Equal(contentAt) {
			t.Fatalf("内容 %s 更新时间异常: %v", key, cfg.Contents[i].UpdatedAt)
		}
	}
	if cfg.Contents[0].Summary != "积分规则说明" {
		t.Fatalf("points_rules_desc 摘要异常: %q", cfg.Contents[0].Summary)
	}
	if cfg.Contents[1].Summary != "常见 问题" {
		t.Fatalf("event_faq 摘要应优先取 text 并折叠空白: %q", cfg.Contents[1].Summary)
	}
	if cfg.Contents[2].Summary != "优舞盟公众号" {
		t.Fatalf("official_account 摘要异常: %q", cfg.Contents[2].Summary)
	}
	ann := cfg.Contents[3].Summary
	if !strings.HasSuffix(ann, "…") {
		t.Fatalf("超长内容摘要应截断并追加省略号: %q", ann)
	}
	if got := len([]rune(ann)); got > 81 {
		t.Fatalf("摘要长度应限制在 80 字以内加省略号，实际=%d", got)
	}
	for _, c := range cfg.Contents {
		if strings.Contains(c.Summary, "禁词") || strings.Contains(c.Summary, "别泄露") {
			t.Fatalf("公开配置不应泄露非公开 settings: %+v", c)
		}
	}
}

func TestGetConfig_MissingOrInvalidContentAndQuota(t *testing.T) {
	seasonID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	contentAt := now.Add(-time.Hour)
	seasons := map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive, CreatedAt: now, UpdatedAt: now},
	}
	settings := map[string]*systembiz.Content{
		"announcement":                {Key: "announcement", Value: `not-json`, UpdatedAt: &contentAt},
		systembiz.SettingAdvanceQuota: {Key: systembiz.SettingAdvanceQuota, Value: `0`, UpdatedAt: &contentAt},
	}
	uc, _, _, _, _, _ := newTestUsecase(map[uuid.UUID]*eventbiz.Event{}, nil, seasons, settings, nil)

	cfg, err := uc.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig 容错失败: %v", err)
	}
	if cfg.AdvanceQuota != AdvanceQuota {
		t.Fatalf("非法 advance_quota 应回落默认 %d，实际=%d", AdvanceQuota, cfg.AdvanceQuota)
	}
	if len(cfg.Contents) != len(publicContentKeys) {
		t.Fatalf("缺少种子行时也应返回四条摘要: %+v", cfg.Contents)
	}
	for _, c := range cfg.Contents {
		switch c.Key {
		case "announcement":
			if c.Summary != "" || c.UpdatedAt == nil || !c.UpdatedAt.Equal(contentAt) {
				t.Fatalf("非法 JSON 内容摘要容错异常: %+v", c)
			}
		default:
			if c.Summary != "" || c.UpdatedAt != nil {
				t.Fatalf("未配置内容摘要应为空且无更新时间: %+v", c)
			}
		}
	}
	if cfg.UpdatedAt == nil || !cfg.UpdatedAt.Equal(now) {
		t.Fatalf("updatedAt 异常: %v", cfg.UpdatedAt)
	}

	// 非正整数配置同样回退默认
	settings[systembiz.SettingAdvanceQuota].Value = `"not-a-number"`
	cfg, err = uc.GetConfig(context.Background())
	if err != nil || cfg.AdvanceQuota != AdvanceQuota {
		t.Fatalf("非数字 advance_quota 应回落默认: cfg=%+v err=%v", cfg, err)
	}
}
