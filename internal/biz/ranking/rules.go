package ranking

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

// SizeBand 是参赛人数系数分档。
type SizeBand struct {
	MinPlayers int     `json:"min_players"`
	Factor     float64 `json:"factor"`
}

// ScoreRules 是积分规则（赛事级优先，缺省用内置默认值）。
type ScoreRules struct {
	BasePoints   map[string]float64 `json:"base_points"`
	LevelWeights map[string]float64 `json:"level_weights"`
	SizeBands    []SizeBand         `json:"size_bands"`
}

// LevelPrizeRule 是单个赛事级别的奖金规则。
type LevelPrizeRule struct {
	Threshold int              `json:"threshold"`
	High      map[string]int64 `json:"high"`
	Low       map[string]int64 `json:"low"`
	Awards    map[string]int64 `json:"awards"`
}

// InstitutionPrizeRule 是机构年度奖金规则。
type InstitutionPrizeRule struct {
	Top3 int64 `json:"top3"`
}

// PrizeRules 是奖金规则。
type PrizeRules struct {
	GradeA      *LevelPrizeRule       `json:"grade_a"`
	Super       *LevelPrizeRule       `json:"super"`
	Final       *LevelPrizeRule       `json:"final"`
	Institution *InstitutionPrizeRule `json:"institution"`
}

// defaultScoreRules 返回内置默认积分规则。
func defaultScoreRules() *ScoreRules {
	return &ScoreRules{
		BasePoints: map[string]float64{
			AwardChampion:    100,
			AwardRunnerUp:    80,
			AwardThird:       60,
			AwardEliteDancer: 40,
			AwardSpecialGold: 35,
			AwardGold:        30,
			AwardSilver:      20,
		},
		LevelWeights: map[string]float64{
			eventbiz.EventLevelGradeA: 1.0,
			eventbiz.EventLevelSuper:  1.5,
			eventbiz.EventLevelFinal:  0,
		},
		SizeBands: []SizeBand{
			{MinPlayers: 40, Factor: 1.2},
			{MinPlayers: 0, Factor: 1.0},
		},
	}
}

// defaultPrizeRules 返回内置默认奖金规则（金额单位：分）。
func defaultPrizeRules() *PrizeRules {
	return &PrizeRules{
		GradeA: &LevelPrizeRule{
			Threshold: 40,
			High:      map[string]int64{AwardChampion: 200000},
			Low:       map[string]int64{AwardChampion: 100000},
		},
		Super: &LevelPrizeRule{
			Threshold: 40,
			High:      map[string]int64{AwardChampion: 300000, AwardRunnerUp: 150000},
			Low:       map[string]int64{AwardChampion: 200000, AwardRunnerUp: 100000},
		},
		Final: &LevelPrizeRule{
			Awards: map[string]int64{
				AwardChampion:    1000000,
				AwardRunnerUp:    300000,
				AwardThird:       200000,
				AwardEliteDancer: 100000,
				AwardSpecialGold: 100000,
				AwardGold:        100000,
				AwardSilver:      100000,
			},
		},
		Institution: &InstitutionPrizeRule{Top3: 1000000},
	}
}

// parseScoreRules 解析赛事积分规则，空串使用默认规则。
func parseScoreRules(raw string) (*ScoreRules, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultScoreRules(), nil
	}
	var rules ScoreRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, invalidRankingParam("score_rules 不是合法 JSON: %v", err)
	}
	sort.SliceStable(rules.SizeBands, func(i, j int) bool {
		return rules.SizeBands[i].MinPlayers > rules.SizeBands[j].MinPlayers
	})
	return &rules, nil
}

// parsePrizeRules 解析赛事奖金规则，空串使用默认规则。
func parsePrizeRules(raw string) (*PrizeRules, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultPrizeRules(), nil
	}
	var rules PrizeRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, invalidRankingParam("prize_rules 不是合法 JSON: %v", err)
	}
	return &rules, nil
}

// normalizeAward 归一化奖项枚举（兼容 third_place 旧写法）。
func normalizeAward(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "third_place" {
		v = AwardThird
	}
	switch v {
	case AwardChampion, AwardRunnerUp, AwardThird, AwardEliteDancer, AwardSpecialGold, AwardGold, AwardSilver:
		return v, nil
	default:
		return "", invalidRankingParam("奖项不合法：%s", raw)
	}
}

// normalizeRound 归一化评委打分轮次。
func normalizeRound(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case RoundRegular, RoundFinal:
		return v, nil
	default:
		return "", invalidRankingParam("打分轮次必须是 regular、final 之一")
	}
}

// validateScores 校验评委打分：轮次合法、评委序号 > 0、同轮评委序号不重复。
func validateScores(inputs []*ScoreInput) ([]*ResultScore, error) {
	out := make([]*ResultScore, 0, len(inputs))
	seen := make(map[string]bool, len(inputs))
	for _, in := range inputs {
		if in == nil {
			return nil, invalidRankingParam("评委打分不能为空")
		}
		round, err := normalizeRound(in.Round)
		if err != nil {
			return nil, err
		}
		if in.JudgeNo <= 0 {
			return nil, invalidRankingParam("评委序号必须大于 0")
		}
		if math.IsNaN(in.Score) || math.IsInf(in.Score, 0) {
			return nil, invalidRankingParam("评委打分不是合法数值")
		}
		key := round + ":" + strconv.Itoa(in.JudgeNo)
		if seen[key] {
			return nil, invalidRankingParam("同一轮次评委序号不能重复")
		}
		seen[key] = true
		out = append(out, &ResultScore{Round: round, JudgeNo: in.JudgeNo, Score: in.Score})
	}
	return out, nil
}

// sumScoresByRound 按轮次汇总评委分，返回常规赛/决赛总分（无该轮打分时为 nil）。
func sumScoresByRound(scores []*ResultScore) (regular, final *float64) {
	hasRegular, hasFinal := false, false
	var rSum, fSum float64
	for _, sc := range scores {
		switch sc.Round {
		case RoundRegular:
			rSum += sc.Score
			hasRegular = true
		case RoundFinal:
			fSum += sc.Score
			hasFinal = true
		}
	}
	if hasRegular {
		regular = &rSum
	}
	if hasFinal {
		final = &fSum
	}
	return regular, final
}

// computePoints 计算单条成绩积分 = base_points[award] × level_weight × size_band(participants)，四舍五入取整。
func computePoints(rules *ScoreRules, level, award string, participants int) int {
	base := rules.BasePoints[award]
	weight := rules.LevelWeights[level]
	if weight == 0 && level != eventbiz.EventLevelFinal {
		weight = 1
	}
	factor := 1.0
	for _, band := range rules.SizeBands {
		if participants >= band.MinPlayers {
			factor = band.Factor
			break
		}
	}
	value := base * weight * factor
	if value <= 0 {
		return 0
	}
	return int(math.Round(value))
}

// computePrize 计算单条成绩奖金（分）；不参与评奖的赛事返回 0。
func computePrize(rules *PrizeRules, event *SeasonEvent, award string, participants int) int64 {
	if event == nil || event.ExcludeFromPrize {
		return 0
	}
	var rule *LevelPrizeRule
	switch event.Level {
	case eventbiz.EventLevelGradeA:
		rule = rules.GradeA
	case eventbiz.EventLevelSuper:
		rule = rules.Super
	case eventbiz.EventLevelFinal:
		rule = rules.Final
	}
	if rule == nil {
		return 0
	}
	if len(rule.Awards) > 0 {
		return rule.Awards[award]
	}
	if participants >= rule.Threshold {
		return rule.High[award]
	}
	return rule.Low[award]
}

// awardLabel 将奖项枚举映射为中文荣誉名。
func awardLabel(award string) string {
	switch award {
	case AwardChampion:
		return "冠军"
	case AwardRunnerUp:
		return "亚军"
	case AwardThird:
		return "季军"
	case AwardEliteDancer:
		return "菁英舞者"
	case AwardSpecialGold:
		return "特金奖"
	case AwardGold:
		return "金奖"
	case AwardSilver:
		return "银奖"
	default:
		return award
	}
}
