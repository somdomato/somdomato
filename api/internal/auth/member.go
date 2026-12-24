package auth

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Sessão dos ouvintes no site (cookie sdm_conta), separada da do painel: a
// audiência impede que um token de uma sirva na outra. Vale MemberTTL e é
// renovada com o uso.
const (
	MemberTTL      = 30 * 24 * time.Hour
	memberAudience = "conta"
)

func IssueMemberToken(secret, account string) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   account,
		Audience:  jwt.ClaimStrings{memberAudience},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(MemberTTL)),
	}).SignedString([]byte(secret))
}

// ParseMemberToken devolve a conta ("" se o token não vale) e se já está na
// hora de renová-lo.
func ParseMemberToken(secret, token string) (account string, renew bool) {
	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience(memberAudience), jwt.WithExpirationRequired())
	if err != nil {
		return "", false
	}
	return claims.Subject, claims.IssuedAt != nil && time.Since(claims.IssuedAt.Time) > renewAfter
}
