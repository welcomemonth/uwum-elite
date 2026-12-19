package material

import (
	"context"
	"encoding/json"
	"strings"

	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

// materialTextField 是参与敏感词过滤的文本字段。
type materialTextField struct {
	label string
	value string
}

// parseSensitiveWords 解析 settings.sensitive_words 的 JSON 字符串数组。
// 容错策略：空值、非法 JSON、非字符串数组一律视为未配置（返回 nil，不拦截）。
func parseSensitiveWords(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	words := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, word := range list {
		word = strings.ToLower(strings.TrimSpace(word))
		if word == "" || seen[word] {
			continue
		}
		seen[word] = true
		words = append(words, word)
	}
	return words
}

// checkSensitiveWords 对提交的文本资料做关键词过滤；命中返回 ErrMaterialSensitiveWord。
// 配置缺失/空数组/非法 JSON 放行；读取配置的存储错误直接返回，避免静默绕过。
func (uc *MaterialUsecase) checkSensitiveWords(ctx context.Context, fields ...materialTextField) error {
	hasText := false
	for _, field := range fields {
		if strings.TrimSpace(field.value) != "" {
			hasText = true
			break
		}
	}
	if !hasText || uc.settings == nil {
		return nil
	}
	content, err := uc.settings.FindSetting(ctx, systembiz.SettingSensitiveWords)
	if err != nil {
		return err
	}
	if content == nil {
		return nil
	}
	words := parseSensitiveWords(content.Value)
	if len(words) == 0 {
		return nil
	}
	for _, field := range fields {
		lower := strings.ToLower(field.value)
		if lower == "" {
			continue
		}
		for _, word := range words {
			if strings.Contains(lower, word) {
				return ErrMaterialSensitiveWord
			}
		}
	}
	return nil
}
