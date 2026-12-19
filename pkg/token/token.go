package token

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// DefaultLength 是默认随机 token 长度（满足文档 16 位以上要求）。
const DefaultLength = 20

// alphabet 是 token 字符集：大小写字母与数字。
const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// Generate 生成默认长度的字母数字随机 token。
func Generate() (string, error) {
	return GenerateAlnum(DefaultLength)
}

// GenerateAlnum 生成长度为 length 的字母数字随机 token。
func GenerateAlnum(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("token length must be positive: %d", length)
	}
	max := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}
