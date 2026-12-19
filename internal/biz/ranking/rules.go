package ranking

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

// 规则来源标识，用于解析优先级与接口返回。
const (
	RuleSourceEvent   = "event"
	RuleSourceSeason  = "season"
	RuleSourceDefault = "default"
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

// ResolveScoreRules 按优先级解析积分规则：赛事级 > 赛季 settings > 内置默认。
// 赛事级规则一旦存在即严格解析（非法时返回错误）；
// 赛季级规则 JSON 损坏时容错回落内置默认，避免系统配置异常阻断榜单计算。
func ResolveScoreRules(eventRaw, seasonRaw string) (*ScoreRules, string, error) {
	if strings.TrimSpace(eventRaw) != "" {
		rules, err := parseScoreRules(eventRaw)
		if err != nil {
			return nil, RuleSourceEvent, err
		}
		return rules, RuleSourceEvent, nil
	}
	if strings.TrimSpace(seasonRaw) != "" && ValidateScoreRules(seasonRaw) == nil {
		if rules, err := parseScoreRules(seasonRaw); err == nil {
			return rules, RuleSourceSeason, nil
		}
	}
	return defaultScoreRules(), RuleSourceDefault, nil
}

// ResolvePrizeRules 按优先级解析奖金规则：赛事级 > 赛季 settings > 内置默认。
// 赛事级规则非法时返回错误；赛季级规则 JSON 损坏时容错回落内置默认。
func ResolvePrizeRules(eventRaw, seasonRaw string) (*PrizeRules, string, error) {
	if strings.TrimSpace(eventRaw) != "" {
		rules, err := parsePrizeRules(eventRaw)
		if err != nil {
			return nil, RuleSourceEvent, err
		}
		return rules, RuleSourceEvent, nil
	}
	if strings.TrimSpace(seasonRaw) != "" && ValidatePrizeRules(seasonRaw) == nil {
		if rules, err := parsePrizeRules(seasonRaw); err == nil {
			return rules, RuleSourceSeason, nil
		}
	}
	return defaultPrizeRules(), RuleSourceDefault, nil
}

// DefaultScoreRulesJSON 返回内置默认积分规则 JSON 文本。
func DefaultScoreRulesJSON() (string, error) {
	raw, err := json.Marshal(defaultScoreRules())
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// DefaultPrizeRulesJSON 返回内置默认奖金规则 JSON 文本。
func DefaultPrizeRulesJSON() (string, error) {
	raw, err := json.Marshal(defaultPrizeRules())
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// ValidateScoreRules 校验积分规则 JSON 文本及其结构（用于赛季级配置写入）。
func ValidateScoreRules(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return invalidRankingParam("score_rules 不能为空")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
		return invalidRankingParam("score_rules 必须是合法 JSON 对象")
	}
	var rules ScoreRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return invalidRankingParam("score_rules 结构不合法: %v", err)
	}
	if len(rules.BasePoints) == 0 {
		return invalidRankingParam("score_rules.base_points 不能为空")
	}
	for award, value := range rules.BasePoints {
		if strings.TrimSpace(award) == "" {
			return invalidRankingParam("score_rules.base_points 奖项不能为空")
		}
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return invalidRankingParam("score_rules.base_points[%s] 必须是非负数值", award)
		}
	}
	if len(rules.LevelWeights) == 0 {
		return invalidRankingParam("score_rules.level_weights 不能为空")
	}
	for level, weight := range rules.LevelWeights {
		if strings.TrimSpace(level) == "" {
			return invalidRankingParam("score_rules.level_weights 级别不能为空")
		}
		if weight < 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
			return invalidRankingParam("score_rules.level_weights[%s] 必须是非负数值", level)
		}
	}
	if len(rules.SizeBands) == 0 {
		return invalidRankingParam("score_rules.size_bands 不能为空")
	}
	for i, band := range rules.SizeBands {
		if band.MinPlayers < 0 {
			return invalidRankingParam("score_rules.size_bands[%d].min_players 不能为负数", i)
		}
		if band.Factor <= 0 || math.IsNaN(band.Factor) || math.IsInf(band.Factor, 0) {
			return invalidRankingParam("score_rules.size_bands[%d].factor 必须大于 0", i)
		}
	}
	return nil
}

// ValidatePrizeRules 校验奖金规则 JSON 文本及其结构（用于赛季级配置写入，金额单位分）。
func ValidatePrizeRules(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return invalidRankingParam("prize_rules 不能为空")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
		return invalidRankingParam("prize_rules 必须是合法 JSON 对象")
	}
	var rules PrizeRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return invalidRankingParam("prize_rules 结构不合法: %v", err)
	}
	if rules.GradeA == nil && rules.Super == nil && rules.Final == nil && rules.Institution == nil {
		return invalidRankingParam("prize_rules 至少需要配置一个赛事级别或机构奖金规则")
	}
	levels := []struct {
		name string
		rule *LevelPrizeRule
	}{
		{"grade_a", rules.GradeA}, {"super", rules.Super}, {"final", rules.Final},
	}
	for _, item := range levels {
		if item.rule == nil {
			continue
		}
		if item.rule.Threshold < 0 {
			return invalidRankingParam("prize_rules.%s.threshold 不能为负数", item.name)
		}
		if len(item.rule.Awards) == 0 && (len(item.rule.High) == 0 || len(item.rule.Low) == 0) {
			return invalidRankingParam("prize_rules.%s 需配置 awards 或同时配置 high/low", item.name)
		}
		for field, awards := range map[string]map[string]int64{
			"high": item.rule.High, "low": item.rule.Low, "awards": item.rule.Awards,
		} {
			for award, amount := range awards {
				if strings.TrimSpace(award) == "" {
					return invalidRankingParam("prize_rules.%s.%s 奖项不能为空", item.name, field)
				}
				if amount < 0 {
					return invalidRankingParam("prize_rules.%s.%s[%s] 不能为负数", item.name, field, award)
				}
			}
		}
	}
	if rules.Institution != nil && rules.Institution.Top3 < 0 {
		return invalidRankingParam("prize_rules.institution.top3 不能为负数")
	}
	return nil
}

// compactRulesJSON 将已校验的规则 JSON 压缩为紧凑文本，保留 schema_version 等扩展字段。
func compactRulesJSON(raw string) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(strings.TrimSpace(raw))); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// normalizeAward 归一化奖项枚举（兼容 third_place 旧写法及中英文别名）。
func normalizeAward(raw string) (string, error) {
	return parseAwardAlias(raw)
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
