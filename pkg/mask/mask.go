package mask

import "strings"

// IDCardRegisteredMask 是已登记证件号但系统无明文时的全脱敏占位。
// 系统只保存证件号 HMAC 哈希，无法还原证件号任何位数，导出时统一以全掩码表示。
const IDCardRegisteredMask = "******"

// IDCardMaskedFromHash 根据证件号哈希返回脱敏占位；无证件号返回空串。
func IDCardMaskedFromHash(hash *string) string {
	if hash == nil || strings.TrimSpace(*hash) == "" {
		return ""
	}
	return IDCardRegisteredMask
}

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

// OpenID 对微信 openid 脱敏：保留前 4 位与后 4 位，中间用 **** 代替；
// 长度不足 9 位时全掩码，空串返回空串。
func OpenID(openID string) string {
	openID = strings.TrimSpace(openID)
	if openID == "" {
		return ""
	}
	runes := []rune(openID)
	if len(runes) <= 8 {
		return "****"
	}
	return string(runes[:4]) + "****" + string(runes[len(runes)-4:])
}

// BankAccount 对银行账号脱敏：仅保留后 4 位，前缀 ****；长度不足 5 位时全掩码。
func BankAccount(account string) string {
	account = strings.TrimSpace(account)
	if account == "" {
		return ""
	}
	runes := []rune(account)
	if len(runes) <= 4 {
		return "****"
	}
	return "****" + string(runes[len(runes)-4:])
}

// Name 对姓名脱敏：保留首字，其余以 ** 代替；单字姓名全掩码，空串返回空串。
func Name(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	runes := []rune(name)
	if len(runes) == 1 {
		return "*"
	}
	return string(runes[0]) + "**"
}
