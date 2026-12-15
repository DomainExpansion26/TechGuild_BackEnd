package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// getVerificationSecret reads PASSWORD_RESET_SECRET lazily. SEC-001: no sync.Once cache and
// no log.Fatalf — a missing or empty secret panics, matching utils.requireEnv,
// so the process can never sign or verify reset tokens with an empty key.
func getVerificationSecret() []byte {
	v := os.Getenv("PASSWORD_RESET_SECRET")
	if v == "" {
		panic("PASSWORD_RESET_SECRET must be set (missing or empty secret is not allowed)")
	}
	return []byte(v)
}

func GenerateVerificationToken(userID string) (string, error) {

	bytes := make([]byte, 32)

	_, err := rand.Read(bytes)
	if err != nil {
		return "", err
	}

	return hex.EncodeToString(bytes), nil
}
func ValidateVerificationToken(tokenStr string) (jwt.MapClaims, error) {

	token, err := jwt.ParseWithClaims(tokenStr, jwt.MapClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return getVerificationSecret(), nil
	})

	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid token claims")
	}

	if claims["type"] != "email_verification" {
		return nil, errors.New("invalid verification token")
	}

	return claims, nil
}
func GenerateResetPasswordToken(userID string) (string, error) {

	claims := jwt.MapClaims{
		"user_id": userID,
		"type":    "password_reset",
		"exp":     time.Now().Add(30 * time.Minute).Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	return token.SignedString(getVerificationSecret())
}
func ValidateResetPasswordToken(tokenStr string) (jwt.MapClaims, error) {

	token, err := jwt.ParseWithClaims(tokenStr, jwt.MapClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("Unexpected signing method")
		}
		return getVerificationSecret(), nil
	})

	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid token claims")
	}

	if claims["type"] != "password_reset" {
		return nil, errors.New("invalid reset token")
	}

	return claims, nil
}
