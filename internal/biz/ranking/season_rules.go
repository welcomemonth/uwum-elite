package ranking

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// SeasonRules 是赛季级规则查询/更新结果。
type SeasonRules struct {
	SeasonID  uuid.UUID
	Rules     string
	Source    string
	UpdatedAt *time.Time
}

// GetSeasonScoreRules 读取赛季级积分规则；未配置或配置损坏时回退内置默认模板。
func (uc *RankingUsecase) GetSeasonScoreRules(ctx context.Context, seasonID uuid.UUID) (*SeasonRules, error) {
	return uc.getSeasonRules(ctx, seasonID, systembiz.SeasonScoreRulesKey(seasonID.String()), ValidateScoreRules, DefaultScoreRulesJSON)
}

// UpdateSeasonScoreRules 校验并保存赛季级积分规则，写操作记录审计日志。
func (uc *RankingUsecase) UpdateSeasonScoreRules(ctx context.Context, seasonID uuid.UUID, rules string, adminID *uuid.UUID) (*SeasonRules, error) {
	return uc.updateSeasonRules(ctx, seasonID, rules,
		systembiz.SeasonScoreRulesKey(seasonID.String()), ValidateScoreRules,
		audit.ActionSeasonScoreRulesUpdate, adminID)
}

// GetSeasonPrizeRules 读取赛季级奖金规则；未配置或配置损坏时回退内置默认模板。
func (uc *RankingUsecase) GetSeasonPrizeRules(ctx context.Context, seasonID uuid.UUID) (*SeasonRules, error) {
	return uc.getSeasonRules(ctx, seasonID, systembiz.SeasonPrizeRulesKey(seasonID.String()), ValidatePrizeRules, DefaultPrizeRulesJSON)
}

// UpdateSeasonPrizeRules 校验并保存赛季级奖金规则，写操作记录审计日志。
func (uc *RankingUsecase) UpdateSeasonPrizeRules(ctx context.Context, seasonID uuid.UUID, rules string, adminID *uuid.UUID) (*SeasonRules, error) {
	return uc.updateSeasonRules(ctx, seasonID, rules,
		systembiz.SeasonPrizeRulesKey(seasonID.String()), ValidatePrizeRules,
		audit.ActionSeasonPrizeRulesUpdate, adminID)
}

// getSeasonRules 读取 settings 中的赛季规则，校验失败时返回默认模板。
func (uc *RankingUsecase) getSeasonRules(
	ctx context.Context,
	seasonID uuid.UUID,
	key string,
	validate func(string) error,
	defaultJSON func() (string, error),
) (*SeasonRules, error) {
	if _, err := uc.seasons.FindByID(ctx, seasonID); err != nil {
		return nil, err
	}
	if uc.settings != nil {
		content, err := uc.settings.FindSetting(ctx, key)
		if err != nil {
			return nil, err
		}
		if content != nil {
			raw := strings.TrimSpace(content.Value)
			if raw != "" && validate(raw) == nil {
				return &SeasonRules{
					SeasonID: seasonID, Rules: raw,
					Source: RuleSourceSeason, UpdatedAt: content.UpdatedAt,
				}, nil
			}
		}
	}
	defaultRules, err := defaultJSON()
	if err != nil {
		return nil, err
	}
	return &SeasonRules{SeasonID: seasonID, Rules: defaultRules, Source: RuleSourceDefault}, nil
}

// updateSeasonRules 校验后写入 settings，并记录审计日志（审计失败不阻断写入）。
func (uc *RankingUsecase) updateSeasonRules(
	ctx context.Context,
	seasonID uuid.UUID,
	raw, key string,
	validate func(string) error,
	action string,
	adminID *uuid.UUID,
) (*SeasonRules, error) {
	if _, err := uc.seasons.FindByID(ctx, seasonID); err != nil {
		return nil, err
	}
	if err := validate(raw); err != nil {
		return nil, err
	}
	compact, err := compactRulesJSON(raw)
	if err != nil {
		return nil, invalidRankingParam("规则不是合法 JSON: %v", err)
	}
	if uc.settings == nil {
		return nil, invalidRankingParam("settings 仓储未配置")
	}
	old, err := uc.settings.FindSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	saved, err := uc.settings.SaveSetting(ctx, key, compact, now)
	if err != nil {
		return nil, err
	}
	var beforeValue any
	if old != nil {
		beforeValue = old.Value
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: action,
		TargetType: "settings", TargetID: key,
		Detail: map[string]any{
			"season_id": seasonID.String(),
			"key":       key,
			"before":    map[string]any{"rules": beforeValue},
			"after":     map[string]any{"rules": compact},
		},
	})
	updatedAt := saved.UpdatedAt
	if updatedAt == nil {
		updatedAt = &now
	}
	return &SeasonRules{
		SeasonID: seasonID, Rules: saved.Value,
		Source: RuleSourceSeason, UpdatedAt: updatedAt,
	}, nil
}

// findSeasonRuleRaw 读取赛季级规则原始文本，未配置时返回空串。
func (uc *RankingUsecase) findSeasonRuleRaw(ctx context.Context, key string) (string, error) {
	if uc.settings == nil {
		return "", nil
	}
	content, err := uc.settings.FindSetting(ctx, key)
	if err != nil {
		return "", err
	}
	if content == nil {
		return "", nil
	}
	return content.Value, nil
}

// resolveScoreRules 按 events > season(settings) > 内置默认 解析积分规则。
func (uc *RankingUsecase) resolveScoreRules(ctx context.Context, seasonID uuid.UUID, eventRaw string) (*ScoreRules, error) {
	seasonRaw := ""
	if strings.TrimSpace(eventRaw) == "" {
		raw, err := uc.findSeasonRuleRaw(ctx, systembiz.SeasonScoreRulesKey(seasonID.String()))
		if err != nil {
			return nil, err
		}
		seasonRaw = raw
	}
	rules, _, err := ResolveScoreRules(eventRaw, seasonRaw)
	return rules, err
}

// resolvePrizeRules 按 events > season(settings) > 内置默认 解析奖金规则。
func (uc *RankingUsecase) resolvePrizeRules(ctx context.Context, seasonID uuid.UUID, eventRaw string) (*PrizeRules, error) {
	seasonRaw := ""
	if strings.TrimSpace(eventRaw) == "" {
		raw, err := uc.findSeasonRuleRaw(ctx, systembiz.SeasonPrizeRulesKey(seasonID.String()))
		if err != nil {
			return nil, err
		}
		seasonRaw = raw
	}
	rules, _, err := ResolvePrizeRules(eventRaw, seasonRaw)
	return rules, err
}
