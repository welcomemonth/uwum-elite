package auth

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// 允许的 JWT 签名算法：机构/管理员/用户 token 统一使用 HS256。
func verifySigningMethod(token *jwt.Token) error {
	if token.Method != jwt.SigningMethodHS256 {
		return ErrUnauthenticated
	}
	return nil
}

// GenerateToken generates a JWT token for the given username.
func GenerateToken(userID uuid.UUID, access, secret string, expiresAt time.Time) (string, error) {
	token, _, err := GenerateTokenWithID(userID, access, secret, expiresAt)
	return token, err
}

// GenerateTokenWithID 签发后台管理员 token 并同时返回 jti，便于登记吊销名单。
func GenerateTokenWithID(userID uuid.UUID, access, secret string, expiresAt time.Time) (string, string, error) {
	now := time.Now()
	jti := uuid.NewString()
	claims := Auth{
		UserID: userID,
		Access: access,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        jti,
			Issuer:    "kratos",
			Subject:   "user",
			Audience:  []string{AudienceAdmin},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		return "", "", err
	}
	return token, jti, nil
}

// GenerateUserToken 为小程序/微信用户签发 JWT：只包含 user_id 与 identity_id，不包含 openid。
func GenerateUserToken(userID, identityID uuid.UUID, expiresAt time.Time) (string, error) {
	now := time.Now()
	claims := Auth{
		UserID:     userID,
		IdentityID: identityID,
		Access:     AccessUser,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Issuer:    "kratos",
			Subject:   "user",
			Audience:  []string{AudienceUser},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(authSecretKey))
}

// GenerateInstitutionToken 为机构账号签发独立 JWT：aud=institution，
// claims 仅包含 institution_id、account_id 与标准注册声明。
func GenerateInstitutionToken(institutionID, accountID uuid.UUID, expiresAt time.Time) (string, error) {
	now := time.Now()
	claims := InstitutionAuth{
		InstitutionID: institutionID,
		AccountID:     accountID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Issuer:    "kratos",
			Subject:   "institution",
			Audience:  []string{AudienceInstitution},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(authSecretKey))
}

// ParseInstitutionToken 解析并校验机构 token：签名算法 HS256、aud=institution、
// 且必须同时携带合法的 institution_id 与 account_id；管理员/用户 token 会被拒绝。
func ParseInstitutionToken(tokenStr, secret string) (*InstitutionAuth, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &InstitutionAuth{},
		func(token *jwt.Token) (interface{}, error) {
			if err := verifySigningMethod(token); err != nil {
				return nil, err
			}
			return []byte(secret), nil
		},
		jwt.WithAudience(AudienceInstitution),
	)
	if err != nil {
		return nil, ErrUnauthenticated.WithCause(err)
	}
	if !token.Valid {
		return nil, ErrUnauthenticated
	}
	claims, ok := token.Claims.(*InstitutionAuth)
	if !ok || claims.InstitutionID == uuid.Nil || claims.AccountID == uuid.Nil {
		return nil, ErrUnauthenticated
	}
	if !hasAudience(claims.Audience, AudienceInstitution) {
		return nil, ErrUnauthenticated
	}
	return claims, nil
}

// ParseToken parses the JWT token string and returns the Auth claims.
func ParseToken(tokenStr, secret string) (*Auth, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Auth{}, func(token *jwt.Token) (interface{}, error) {
		if err := verifySigningMethod(token); err != nil {
			return nil, err
		}
		return []byte(secret), nil
	})
	if err != nil {
		// Map the jwt driver error to a typed one; returning it raw would make
		// callers see a 500 for a merely expired or malformed token. The cause
		// is kept so logs can still tell expiry from a bad signature.
		return nil, ErrUnauthenticated.WithCause(err)
	}
	if !token.Valid {
		return nil, ErrUnauthenticated
	}
	auth, ok := token.Claims.(*Auth)
	if !ok {
		return nil, ErrUnauthenticated
	}
	// 管理员/用户接口不接受机构 token（即使复用同一 secret 也不得混用）。
	if hasAudience(auth.Audience, AudienceInstitution) {
		return nil, ErrUnauthenticated
	}
	if auth.Access == "" {
		return nil, ErrUnauthenticated
	}
	return auth, nil
}

// hasAudience 判断 audience 列表中是否包含期望值。
func hasAudience(aud jwt.ClaimStrings, want string) bool {
	for _, v := range aud {
		if v == want {
			return true
		}
	}
	return false
}
