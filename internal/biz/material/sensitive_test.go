package material

import (
	"context"
	"errors"
	"testing"
	"time"

	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

// fakeSensitiveSettingRepo 是 settings 仓储的测试替身。
type fakeSensitiveSettingRepo struct {
	items   map[string]*systembiz.Content
	findErr error
}

func newFakeSensitiveSettingRepo() *fakeSensitiveSettingRepo {
	return &fakeSensitiveSettingRepo{items: make(map[string]*systembiz.Content)}
}

func (r *fakeSensitiveSettingRepo) FindSetting(_ context.Context, key string) (*systembiz.Content, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	c, ok := r.items[key]
	if !ok {
		return nil, nil
	}
	cp := *c
	return &cp, nil
}

func (r *fakeSensitiveSettingRepo) SaveSetting(_ context.Context, key, value string, now time.Time) (*systembiz.Content, error) {
	if c, ok := r.items[key]; ok {
		c.Value = value
		c.UpdatedAt = &now
		cp := *c
		return &cp, nil
	}
	created := now
	c := &systembiz.Content{Key: key, Value: value, CreatedAt: &created, UpdatedAt: &created}
	r.items[key] = c
	cp := *c
	return &cp, nil
}

// setSensitiveWords 将敏感词配置写入测试替身。
func (r *fakeSensitiveSettingRepo) setSensitiveWords(raw string) {
	r.items[systembiz.SettingSensitiveWords] = &systembiz.Content{
		Key: systembiz.SettingSensitiveWords, Value: raw,
	}
}

func newSensitiveTestEnv(t *testing.T) (*materialTestEnv, *fakeSensitiveSettingRepo) {
	t.Helper()
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	settings := newFakeSensitiveSettingRepo()
	env.uc.settings = settings
	return env, settings
}

func TestUpdateMaterialText_SensitiveWordsTolerance(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name    string
		raw     string
		missing bool
	}{
		{name: "配置缺失", missing: true},
		{name: "空数组", raw: `[]`},
		{name: "空白值", raw: "   "},
		{name: "非法 JSON", raw: `not-json`},
		{name: "非数组 JSON", raw: `{"words":["禁词"]}`},
		{name: "数组元素非字符串", raw: `["禁词",123]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, settings := newSensitiveTestEnv(t)
			if !tc.missing {
				settings.setSensitiveWords(tc.raw)
			}
			// 容错策略：缺失/空数组/非法 JSON 均视为不拦截
			if _, err := env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{
				ProgramName: strPtr("这是禁词节目"),
				TeacherName: strPtr("普通老师"),
			}); err != nil {
				t.Fatalf("配置 %q 不应拦截更新: %v", tc.raw, err)
			}
		})
	}
}

func TestUpdateMaterialText_SensitiveWordsHit(t *testing.T) {
	ctx := context.Background()
	env, settings := newSensitiveTestEnv(t)
	settings.setSensitiveWords(`[" 违禁词 ", "", "banned"]`)

	fields := []struct {
		name   string
		update *TextUpdate
	}{
		{"节目名称", &TextUpdate{ProgramName: strPtr("含有违禁词的节目")}},
		{"指导教师", &TextUpdate{TeacherName: strPtr("王违禁词老师")}},
		{"快递地址", &TextUpdate{ExpressAddress: strPtr("违禁词路 1 号")}},
		{"作品说明", &TextUpdate{WorkIntro: strPtr("说明含违禁词内容")}},
		{"特殊要求", &TextUpdate{SpecialReq: strPtr("特殊要求：违禁词")}},
		{"英文大小写不敏感", &TextUpdate{ProgramName: strPtr("BANNED Show")}},
	}
	for _, tc := range fields {
		t.Run(tc.name, func(t *testing.T) {
			beforeSaves := env.repo.saveCalls
			_, err := env.uc.UpdateMaterialText(ctx, env.regID, tc.update)
			requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_CONTAINS_SENSITIVE_WORD.String())
			if env.repo.saveCalls != beforeSaves {
				t.Fatal("命中敏感词时不应写入资料")
			}
		})
	}

	// 未命中允许保存
	if _, err := env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{
		ProgramName: strPtr("春闺梦"),
		TeacherName: strPtr("王老师"),
	}); err != nil {
		t.Fatalf("未命中敏感词应允许保存: %v", err)
	}
	form := env.repo.forms[env.regID]
	if form == nil || form.ProgramName == nil || *form.ProgramName != "春闺梦" {
		t.Fatalf("未命中保存结果异常: %+v", form)
	}
	// 清空字段不触发敏感词匹配
	if _, err := env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{ProgramName: strPtr("")}); err != nil {
		t.Fatalf("清空字段不应被拦截: %v", err)
	}
}

func TestUpdateMaterialText_SensitiveWordsSettingsError(t *testing.T) {
	ctx := context.Background()
	env, settings := newSensitiveTestEnv(t)
	settings.findErr = errors.New("db down")
	if _, err := env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{ProgramName: strPtr("正常节目")}); err == nil {
		t.Fatal("读取敏感词配置失败时应返回错误，避免静默绕过")
	}
}
