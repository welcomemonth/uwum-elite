package mask

import "strings"

// Phone 对手机号脱敏：保留前 3 位与后 4 位，中间用 **** 代替；空串返回空串。
func Phone(phone string) string {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return ""
	}
	runes := []rune(phone)
	if len(runes) >= 7 {
		return string(runes[:3]) + "****" + string(runes[len(runes)-4:])
	}
	return "****"
}
