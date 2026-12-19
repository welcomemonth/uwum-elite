package service

import (
	"context"

	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// convertSeasonScoreRules 将赛季积分规则 DO 转换为 DTO。
func convertSeasonScoreRules(r *rankingbiz.SeasonRules) *rankingv1.SeasonScoreRules {
	if r == nil {
		return nil
	}
	return &rankingv1.SeasonScoreRules{
		SeasonId:   r.SeasonID.String(),
		ScoreRules: r.Rules,
		Source:     r.Source,
		UpdatedAt:  conv.TimestampOrNil(r.UpdatedAt),
	}
}

// convertSeasonPrizeRules 将赛季奖金规则 DO 转换为 DTO。
func convertSeasonPrizeRules(r *rankingbiz.SeasonRules) *rankingv1.SeasonPrizeRules {
	if r == nil {
		return nil
	}
	return &rankingv1.SeasonPrizeRules{
		SeasonId:   r.SeasonID.String(),
		PrizeRules: r.Rules,
		Source:     r.Source,
		UpdatedAt:  conv.TimestampOrNil(r.UpdatedAt),
	}
}

// GetSeasonScoreRules 读取赛季级积分规则（仅 admin/super_admin）。
func (s *RankingService) GetSeasonScoreRules(ctx context.Context, req *rankingv1.GetSeasonScoreRulesRequest) (*rankingv1.SeasonScoreRules, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rules, err := s.uc.GetSeasonScoreRules(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	return convertSeasonScoreRules(rules), nil
}

// UpdateSeasonScoreRules 写入赛季级积分规则并记录操作审计（仅 admin/super_admin）。
func (s *RankingService) UpdateSeasonScoreRules(ctx context.Context, req *rankingv1.UpdateSeasonScoreRulesRequest) (*rankingv1.SeasonScoreRules, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rules, err := s.uc.UpdateSeasonScoreRules(ctx, seasonID, req.GetScoreRules(), auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertSeasonScoreRules(rules), nil
}

// GetSeasonPrizeRules 读取赛季级奖金规则（仅 admin/super_admin）。
func (s *RankingService) GetSeasonPrizeRules(ctx context.Context, req *rankingv1.GetSeasonPrizeRulesRequest) (*rankingv1.SeasonPrizeRules, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rules, err := s.uc.GetSeasonPrizeRules(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	return convertSeasonPrizeRules(rules), nil
}

// UpdateSeasonPrizeRules 写入赛季级奖金规则并记录操作审计（仅 admin/super_admin）。
func (s *RankingService) UpdateSeasonPrizeRules(ctx context.Context, req *rankingv1.UpdateSeasonPrizeRulesRequest) (*rankingv1.SeasonPrizeRules, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rules, err := s.uc.UpdateSeasonPrizeRules(ctx, seasonID, req.GetPrizeRules(), auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertSeasonPrizeRules(rules), nil
}
