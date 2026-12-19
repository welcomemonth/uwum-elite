package ranking

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"strconv"
	"strings"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakeSeasonSettingRepo 是 settings 仓储的测试替身。
type fakeSeasonSettingRepo struct {
	items      map[string]*systembiz.Content
	findErr    error
	saveErr    error
	saveCalls  int
	lastKey    string
	lastValue  string
	lastSaveAt time.Time
}

func newFakeSeasonSettingRepo() *fakeSeasonSettingRepo {
	return &fakeSeasonSettingRepo{items: make(map[string]*systembiz.Content)}
}

func (r *fakeSeasonSettingRepo) FindSetting(_ context.Context, key string) (*systembiz.Content, error) {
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

func (r *fakeSeasonSettingRepo) SaveSetting(_ context.Context, key, value string, now time.Time) (*systembiz.Content, error) {
	r.saveCalls++
	r.lastKey, r.lastValue, r.lastSaveAt = key, value, now
	if r.saveErr != nil {
		return nil, r.saveErr
	}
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

// captureAuditRecorder 记录审计条目并支持模拟写入失败。
type captureAuditRecorder struct {
	entries []audit.Entry
	err     error
}

func (r *captureAuditRecorder) Record(_ context.Context, entry audit.Entry) error {
	r.entries = append(r.entries, entry)
	return r.err
}

func jsonValid(raw string) bool { return json.Valid([]byte(raw)) }

func seasonScoreRulesJSON(champion float64) string {
	return `{"base_points":{"champion":` + strconv.FormatFloat(champion, 'f', -1, 64) + `},"level_weights":{"grade_a":1.0},"size_bands":[{"min_players":0,"factor":1.0}]}`
}

func seasonPrizeRulesJSON(champion int64) string {
	high := strconv.FormatInt(champion, 10)
	low := strconv.FormatInt(champion, 10)
	top3 := strconv.FormatInt(champion+1, 10)
	return `{"grade_a":{"threshold":1,"high":{"champion":` + high + `},"low":{"champion":` + low + `}},"institution":{"top3":` + top3 + `}}`
}

// TestResolveScoreAndPrizeRulesPriority 覆盖三级规则优先级：赛事 > 赛季 settings > 内置默认。
func TestResolveScoreAndPrizeRulesPriority(t *testing.T) {
	// 积分规则：默认 champion=100，赛季=222，赛事=111
	eventRaw := seasonScoreRulesJSON(111)
	seasonRaw := seasonScoreRulesJSON(222)

	rules, source, err := ResolveScoreRules(eventRaw, seasonRaw)
	if err != nil || source != RuleSourceEvent {
		t.Fatalf("赛事规则存在时应取赛事级: source=%s err=%v", source, err)
	}
	if got := computePoints(rules, eventbiz.EventLevelGradeA, AwardChampion, 10); got != 111 {
		t.Fatalf("赛事级积分规则未生效: got=%d", got)
	}

	rules, source, err = ResolveScoreRules("  ", seasonRaw)
	if err != nil || source != RuleSourceSeason {
		t.Fatalf("赛事缺省时应回落赛季 settings: source=%s err=%v", source, err)
	}
	if got := computePoints(rules, eventbiz.EventLevelGradeA, AwardChampion, 10); got != 222 {
		t.Fatalf("赛季级积分规则未生效: got=%d", got)
	}

	rules, source, err = ResolveScoreRules("", "")
	if err != nil || source != RuleSourceDefault {
		t.Fatalf("两者缺省时应回落内置默认: source=%s err=%v", source, err)
	}
	if got := computePoints(rules, eventbiz.EventLevelGradeA, AwardChampion, 10); got != 100 {
		t.Fatalf("默认积分规则异常: got=%d", got)
	}

	// 赛季规则 JSON 损坏时容错回落默认值
	rules, source, err = ResolveScoreRules("", "not-json")
	if err != nil || source != RuleSourceDefault {
		t.Fatalf("非法赛季规则应容错回落默认: source=%s err=%v", source, err)
	}
	if got := computePoints(rules, eventbiz.EventLevelGradeA, AwardChampion, 10); got != 100 {
		t.Fatalf("损坏赛季规则回落默认值异常: got=%d", got)
	}

	// 赛事规则非法时保持原有一致性：返回参数错误
	if _, _, err := ResolveScoreRules("{bad", seasonRaw); err == nil {
		t.Fatal("非法赛事规则应返回错误")
	}

	// 奖金规则：默认 grade_a 低档 champion=100000，赛季=55500，赛事=12345
	ev := &SeasonEvent{Level: eventbiz.EventLevelGradeA}
	prules, source, err := ResolvePrizeRules(seasonPrizeRulesJSON(12345), seasonPrizeRulesJSON(55500))
	if err != nil || source != RuleSourceEvent {
		t.Fatalf("赛事奖金规则存在时应取赛事级: source=%s err=%v", source, err)
	}
	if got := computePrize(prules, ev, AwardChampion, 10); got != 12345 {
		t.Fatalf("赛事级奖金规则未生效: got=%d", got)
	}

	prules, source, err = ResolvePrizeRules("", seasonPrizeRulesJSON(55500))
	if err != nil || source != RuleSourceSeason {
		t.Fatalf("赛事奖金缺省时应回落赛季 settings: source=%s err=%v", source, err)
	}
	if got := computePrize(prules, ev, AwardChampion, 10); got != 55500 {
		t.Fatalf("赛季级奖金规则未生效: got=%d", got)
	}

	prules, source, err = ResolvePrizeRules("", "")
	if err != nil || source != RuleSourceDefault {
		t.Fatalf("两者缺省时应回落内置默认奖金规则: source=%s err=%v", source, err)
	}
	if got := computePrize(prules, ev, AwardChampion, 10); got != 100000 {
		t.Fatalf("默认奖金规则异常: got=%d", got)
	}

	if _, _, err := ResolvePrizeRules("{bad", seasonRaw); err == nil {
		t.Fatal("非法赛事奖金规则应返回错误")
	}
}

// TestValidateSeasonRulesJSON 校验赛季规则写入时的 JSON 与结构检查。
func TestValidateSeasonRulesJSON(t *testing.T) {
	validScore := `{"schema_version":1,"base_points":{"champion":100},"level_weights":{"grade_a":1},"size_bands":[{"min_players":0,"factor":1}]}`
	if err := ValidateScoreRules(validScore); err != nil {
		t.Fatalf("合法积分规则不应失败: %v", err)
	}
	validPrize := `{"schema_version":1,"grade_a":{"threshold":40,"high":{"champion":200000},"low":{"champion":100000}},"institution":{"top3":1000000}}`
	if err := ValidatePrizeRules(validPrize); err != nil {
		t.Fatalf("合法奖金规则不应失败: %v", err)
	}

	invalidScores := []string{
		"",
		"not-json",
		`[1,2]`,
		`{}`,
		`{"base_points":{}}`,
		`{"base_points":{"champion":-1},"level_weights":{"grade_a":1},"size_bands":[{"min_players":0,"factor":1}]}`,
		`{"base_points":{"champion":100},"level_weights":{},"size_bands":[{"min_players":0,"factor":1}]}`,
		`{"base_points":{"champion":100},"level_weights":{"grade_a":1},"size_bands":[]}`,
		`{"base_points":{"champion":100},"level_weights":{"grade_a":1},"size_bands":[{"min_players":-1,"factor":1}]}`,
		`{"base_points":{"champion":100},"level_weights":{"grade_a":1},"size_bands":[{"min_players":0,"factor":0}]}`,
	}
	for _, raw := range invalidScores {
		if err := ValidateScoreRules(raw); err == nil {
			t.Errorf("非法积分规则应被拒绝: %s", raw)
		}
	}

	invalidPrizes := []string{
		"",
		"not-json",
		`[1,2]`,
		`{}`,
		`{"grade_a":{"high":{"champion":100}}}`,
		`{"grade_a":{"threshold":-1,"high":{"champion":100},"low":{"champion":100}}}`,
		`{"grade_a":{"threshold":1,"high":{"champion":-100},"low":{"champion":100}}}`,
		`{"institution":{"top3":-1}}`,
	}
	for _, raw := range invalidPrizes {
		if err := ValidatePrizeRules(raw); err == nil {
			t.Errorf("非法奖金规则应被拒绝: %s", raw)
		}
	}
}

// TestSeasonRulesUsecaseCRUD 覆盖赛季级规则的读取/写入、默认回退、校验与审计。
func TestSeasonRulesUsecaseCRUD(t *testing.T) {
	seasonID := uuid.New()
	seasons := &fakeSeasonRepo{items: map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季"},
	}}
	settings := newFakeSeasonSettingRepo()
	rec := &captureAuditRecorder{}
	uc := NewRankingUsecase(nil, seasons, nil, nil, settings, rec)
	ctx := context.Background()
	adminID := uuid.New()

	// 未配置时返回内置默认模板
	got, err := uc.GetSeasonScoreRules(ctx, seasonID)
	if err != nil {
		t.Fatalf("读取默认积分规则失败: %v", err)
	}
	if got.Source != RuleSourceDefault || got.Rules == "" || got.UpdatedAt != nil {
		t.Fatalf("默认积分规则返回异常: %+v", got)
	}
	if err := ValidateScoreRules(got.Rules); err != nil {
		t.Fatalf("默认积分规则模板应为合法 JSON: %v", err)
	}

	// 赛季不存在
	_, err = uc.GetSeasonScoreRules(ctx, uuid.New())
	requireRankingReason(t, err, kerrors.Reason(seasonbiz.ErrSeasonNotFound))

	// 非法写入
	if _, err := uc.UpdateSeasonScoreRules(ctx, seasonID, "{bad", &adminID); kerrors.Reason(err) != rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String() {
		t.Fatalf("非法积分规则应返回 INVALID_RANKING_PARAMETER: %v", err)
	}
	if _, err := uc.UpdateSeasonScoreRules(ctx, seasonID, "{}", &adminID); kerrors.Reason(err) != rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String() {
		t.Fatalf("空结构积分规则应返回 INVALID_RANKING_PARAMETER: %v", err)
	}
	if settings.saveCalls != 0 {
		t.Fatalf("校验失败不应写 settings: calls=%d", settings.saveCalls)
	}

	// 合法写入：key 约定、压缩存储、审计动作
	rawScore := "  " + seasonScoreRulesJSON(200) + "  "
	updated, err := uc.UpdateSeasonScoreRules(ctx, seasonID, rawScore, &adminID)
	if err != nil {
		t.Fatalf("写入赛季积分规则失败: %v", err)
	}
	wantKey := "season:" + seasonID.String() + ":score_rules"
	if updated.Source != RuleSourceSeason || updated.Rules == "" || updated.UpdatedAt == nil {
		t.Fatalf("写入积分规则返回异常: %+v", updated)
	}
	if settings.lastKey != wantKey {
		t.Fatalf("积分规则 key 约定异常: got=%s want=%s", settings.lastKey, wantKey)
	}
	if strings.Contains(settings.lastValue, "\n") || !jsonValid(settings.lastValue) {
		t.Fatalf("存入的规则应为合法紧凑 JSON: %q", settings.lastValue)
	}
	if len(rec.entries) != 1 || rec.entries[0].Action != audit.ActionSeasonScoreRulesUpdate ||
		rec.entries[0].TargetType != "settings" || rec.entries[0].TargetID != wantKey {
		t.Fatalf("积分规则审计异常: %+v", rec.entries)
	}

	// 读取已存规则
	got, err = uc.GetSeasonScoreRules(ctx, seasonID)
	if err != nil || got.Source != RuleSourceSeason || got.Rules != settings.lastValue || got.UpdatedAt == nil {
		t.Fatalf("读取已存积分规则异常: %+v err=%v", got, err)
	}

	// 奖金规则写入与读取
	rawPrize := seasonPrizeRulesJSON(55500)
	prizeUpdated, err := uc.UpdateSeasonPrizeRules(ctx, seasonID, rawPrize, &adminID)
	if err != nil {
		t.Fatalf("写入赛季奖金规则失败: %v", err)
	}
	wantPrizeKey := "season:" + seasonID.String() + ":prize_rules"
	if settings.lastKey != wantPrizeKey || prizeUpdated.Source != RuleSourceSeason {
		t.Fatalf("奖金规则 key/返回异常: key=%s result=%+v", settings.lastKey, prizeUpdated)
	}
	if len(rec.entries) != 2 || rec.entries[1].Action != audit.ActionSeasonPrizeRulesUpdate ||
		rec.entries[1].TargetID != wantPrizeKey {
		t.Fatalf("奖金规则审计异常: %+v", rec.entries)
	}
	prizeGot, err := uc.GetSeasonPrizeRules(ctx, seasonID)
	if err != nil || prizeGot.Rules != settings.lastValue || prizeGot.Source != RuleSourceSeason {
		t.Fatalf("读取已存奖金规则异常: %+v err=%v", prizeGot, err)
	}
	if _, err := uc.UpdateSeasonPrizeRules(ctx, seasonID, `{}`, &adminID); kerrors.Reason(err) != rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String() {
		t.Fatalf("非法奖金规则应返回 INVALID_RANKING_PARAMETER: %v", err)
	}

	// 审计写入失败不阻断主流程
	rec.err = stderrors.New("audit down")
	if _, err := uc.UpdateSeasonScoreRules(ctx, seasonID, seasonScoreRulesJSON(222), &adminID); err != nil {
		t.Fatalf("审计失败不应阻断规则写入: %v", err)
	}
}

// TestRankingRulesPriorityAffectsCalculation 验证赛季规则实际影响积分、赛事奖金与机构奖金计算路径。
func TestRankingRulesPriorityAffectsCalculation(t *testing.T) {
	ctx := context.Background()

	// 1. 赛事未配置规则 -> 使用赛季 settings 规则
	env := newRankingEnv(t)
	env.settings.items[systembiz.SeasonScoreRulesKey(env.seasonID.String())] = &systembiz.Content{
		Key: systembiz.SeasonScoreRulesKey(env.seasonID.String()), Value: seasonScoreRulesJSON(200),
	}
	env.settings.items[systembiz.SeasonPrizeRulesKey(env.seasonID.String())] = &systembiz.Content{
		Key: systembiz.SeasonPrizeRulesKey(env.seasonID.String()), Value: seasonPrizeRulesJSON(55500),
	}
	ev := env.events.items[env.eventID]
	ev.ScoreRules = ""
	ev.PrizeRules = ""
	env.repo.seasonEvents[0].ScoreRules = ""
	env.repo.seasonEvents[0].PrizeRules = ""

	results, err := env.uc.PublishEventScores(ctx, env.eventID, env.boardID, []*ScorePublishRow{
		{PlayerID: env.playerIDs[0], Award: AwardChampion, InstitutionNameSnapshot: strPtr("小天鹅")},
	}, nil, nil)
	if err != nil {
		t.Fatalf("使用赛季规则发布成绩失败: %v", err)
	}
	if len(results) != 1 || results[0].Points != 200 || results[0].PrizeAmount != 55500 {
		t.Fatalf("赛季级规则应影响积分与奖金: %+v", results)
	}
	// 机构奖金取赛季级 prize_rules.institution.top3 = 55501
	if len(env.repo.instPrizes) != 1 || env.repo.instPrizes[0].Amount != 55501 {
		t.Fatalf("机构奖金应使用赛季级奖金规则: %+v", env.repo.instPrizes)
	}

	// 2. 赛事级规则存在时优先于赛季 settings
	env2 := newRankingEnv(t)
	env2.settings.items[systembiz.SeasonScoreRulesKey(env2.seasonID.String())] = &systembiz.Content{
		Key: systembiz.SeasonScoreRulesKey(env2.seasonID.String()), Value: seasonScoreRulesJSON(222),
	}
	env2.settings.items[systembiz.SeasonPrizeRulesKey(env2.seasonID.String())] = &systembiz.Content{
		Key: systembiz.SeasonPrizeRulesKey(env2.seasonID.String()), Value: seasonPrizeRulesJSON(55500),
	}
	env2.events.items[env2.eventID].ScoreRules = seasonScoreRulesJSON(111)
	env2.events.items[env2.eventID].PrizeRules = seasonPrizeRulesJSON(12345)
	env2.repo.seasonEvents[0].ScoreRules = seasonScoreRulesJSON(111)
	env2.repo.seasonEvents[0].PrizeRules = seasonPrizeRulesJSON(12345)
	results2, err := env2.uc.PublishEventScores(ctx, env2.eventID, env2.boardID, []*ScorePublishRow{
		{PlayerID: env2.playerIDs[0], Award: AwardChampion, InstitutionNameSnapshot: strPtr("小天鹅")},
	}, nil, nil)
	if err != nil {
		t.Fatalf("事件规则优先发布成绩失败: %v", err)
	}
	if len(results2) != 1 || results2[0].Points != 111 || results2[0].PrizeAmount != 12345 {
		t.Fatalf("赛事级规则应优先于赛季 settings: %+v", results2)
	}
	if len(env2.repo.instPrizes) != 1 || env2.repo.instPrizes[0].Amount != 12346 {
		t.Fatalf("机构奖金应优先使用赛事级规则: %+v", env2.repo.instPrizes)
	}

	// 3. 两侧均无规则 -> 内置默认（冠军 100 分，甲级赛低档奖金 100000）
	env3 := newRankingEnv(t)
	env3.events.items[env3.eventID].ScoreRules = ""
	env3.events.items[env3.eventID].PrizeRules = ""
	env3.repo.seasonEvents[0].ScoreRules = ""
	env3.repo.seasonEvents[0].PrizeRules = ""
	results3, err := env3.uc.PublishEventScores(ctx, env3.eventID, env3.boardID, []*ScorePublishRow{
		{PlayerID: env3.playerIDs[0], Award: AwardChampion},
	}, nil, nil)
	if err != nil {
		t.Fatalf("使用默认规则发布成绩失败: %v", err)
	}
	if len(results3) != 1 || results3[0].Points != 100 || results3[0].PrizeAmount != 100000 {
		t.Fatalf("缺省时应使用内置默认规则: %+v", results3)
	}
}
