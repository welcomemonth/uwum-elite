package audit

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

var (
	// 独立的 11 位手机号（\b 避免误伤订单号等长数字串）。
	phoneTextPattern = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	// 18 位身份证号（末位可为 X）。
	idCardTextPattern = regexp.MustCompile(`\b\d{17}[\dXx]\b`)
)

// EncodeDetail 将任意 detail 结构序列化为脱敏后的 JSON 字符串。
// nil 返回空串；无法序列化时返回错误。
func EncodeDetail(detail any) (string, error) {
	if detail == nil {
		return "", nil
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return "", err
	}
	value = sanitizeValue(value)
	out, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// MaskText 对自由文本中的手机号与身份证号打码。
func MaskText(s string) string {
	s = phoneTextPattern.ReplaceAllStringFunc(s, mask.Phone)
	s = idCardTextPattern.ReplaceAllStringFunc(s, maskIDCard)
	return s
}

func maskIDCard(s string) string {
	if len(s) < 7 {
		return "***"
	}
	return s[:3] + "***********" + s[len(s)-4:]
}

func sanitizeValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for key, item := range val {
			out[key] = sanitizeField(key, item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = sanitizeValue(item)
		}
		return out
	case string:
		return MaskText(val)
	default:
		return v
	}
}

func sanitizeField(key string, value any) any {
	k := strings.ToLower(key)
	switch {
	case strings.Contains(k, "password"), strings.Contains(k, "passwd"),
		strings.Contains(k, "secret"), strings.Contains(k, "token"),
		strings.Contains(k, "authorization"), strings.Contains(k, "signature"),
		strings.Contains(k, "api_key"), strings.Contains(k, "private_key"),
		strings.Contains(k, "id_card"), strings.Contains(k, "idcard"),
		strings.Contains(k, "id_number"):
		// 布尔标记（如 token_regenerated）保留原值，其余敏感字段统一屏蔽。
		switch value.(type) {
		case bool, json.Number, float64, nil:
			return value
		default:
			return "***"
		}
	case strings.Contains(k, "phone"), strings.Contains(k, "mobile"):
		switch tv := value.(type) {
		case string:
			return mask.Phone(tv)
		case json.Number:
			return mask.Phone(tv.String())
		default:
			return sanitizeValue(value)
		}
	default:
		return sanitizeValue(value)
	}
}
