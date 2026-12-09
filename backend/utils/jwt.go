package utils

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SEC-001: secrets are read lazily through requireEnv so they resolve after
// config.LoadConfig has exported .env into the process environment. There is
// deliberately NO fallback: a missing or empty secret panics instead of signing
// tokens with a well-known constant.
func accessTokenSecret() []byte {
	return []byte(requireEnv("JWT_ACCESS_SECRET"))
}

func refreshTokenSecret() []byte {
	return []byte(requireEnv("JWT_REFRESH_SECRET"))
}

const AccessTokenTTL = 15 * time.Minute
const RefreshTokenTTL = 15 * 24 * time.Hour

func GenerateRefreshToken(userID string) (string, error) {
	claims := jwt.MapClaims{
		"user_id": userID,
		"exp":     time.Now().Add(RefreshTokenTTL).Unix(),
		"type":    "refresh",
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(refreshTokenSecret())
}

func GenerateAccessToken(userID string, sessionID string) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"user_id":    userID,
		"session_id": sessionID,
		"iat":        now.Unix(),
		"exp":        now.Add(AccessTokenTTL).Unix(),
		"type":       "access",
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(accessTokenSecret())
}

// FIX: exported so middleware can reuse the SAME secret instead of hardcoding its own copy.
func GetAccessSecret() []byte {
	return accessTokenSecret()
}

func ValidateRefreshToken(tokenStr string) (jwt.MapClaims, error) {

	token, err := jwt.ParseWithClaims(tokenStr, jwt.MapClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return refreshTokenSecret(), nil
	})

	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid token claims")
	}

	tokenType, ok := claims["type"].(string)
	if !ok || tokenType != "refresh" {
		return nil, errors.New("not a refresh token")
	}

	userID, ok := claims["user_id"].(string)
	if !ok || userID == "" {
		return nil, errors.New("user id missing in token")
	}

	return claims, nil
}

// FIX (Bug 7 support): parse claims (already-valid token) just to read exp,
// used only to compute blacklist TTL — not a substitute for full validation.
func ParseAccessTokenUnverifiedExpiry(tokenStr string) (*jwt.RegisteredClaims, error) {
	claims := &jwt.RegisteredClaims{}
	_, _, err := jwt.NewParser().ParseUnverified(tokenStr, claims)
	if err != nil {
		return nil, err
	}
	return claims, nil
}
