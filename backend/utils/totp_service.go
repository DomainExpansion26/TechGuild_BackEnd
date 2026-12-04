package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/skip2/go-qrcode"
	"golang.org/x/crypto/bcrypt"
)

// requireEnv reads a required secret from the process environment. There is
// deliberately NO fallback: a missing or empty secret panics. Production
// startup is validated earlier by config.LoadConfig; tests inject their own
// values via t.Setenv.
func requireEnv(key string) string {
	val := os.Getenv(key)
	if val == "" {
		panic(fmt.Sprintf("%s must be set (missing or empty secret is not allowed)", key))
	}
	return val
}

// TwoFAEncryptionKey returns the AES-256 key for TOTP secret encryption,
// decoded lazily from TWO_FACTOR_ENCRYPTION_KEY (base64, exactly 32 bytes).
// Lazy loading keeps secret evaluation after config.LoadConfig exports .env
// values into the process environment.
func TwoFAEncryptionKey() []byte {
	return mustDecodeBase64Key(requireEnv("TWO_FACTOR_ENCRYPTION_KEY"))
}

type TOTPService struct {
	issuer        string
	encryptionKey []byte
}

func NewTOTPService(issuer string, encryptionKey []byte) *TOTPService {
	return &TOTPService{issuer: issuer, encryptionKey: encryptionKey}
}

// DecodeTwoFAEncryptionKey validates a base64-encoded AES-256 key and returns
// the decoded bytes. Used by config startup validation (fail closed) and by
// TwoFAEncryptionKey.
func DecodeTwoFAEncryptionKey(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("invalid TWO_FACTOR_ENCRYPTION_KEY: must be valid base64")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid TWO_FACTOR_ENCRYPTION_KEY: must decode to 32 bytes (AES-256), got %d", len(key))
	}
	return key, nil
}

func mustDecodeBase64Key(encoded string) []byte {
	key, err := DecodeTwoFAEncryptionKey(encoded)
	if err != nil {
		panic(err.Error())
	}
	return key
}

func (s *TOTPService) GenerateSecret(userEmail string) (secret string, provisioningURI string, err error) {
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      s.issuer,
		AccountName: userEmail,
		Period:      30,
		Digits:      otp.DigitsSix,
	})
	if err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

func (s *TOTPService) VerifyCode(secret, code string) bool {
	valid, _ := totp.ValidateCustom(code, secret, time.Now(), totp.ValidateOpts{
		Period:    30,
		Skew:      1, // ±30s clock-drift tolerance
		Digits:    otp.DigitsSix,
		Algorithm: otp.AlgorithmSHA1,
	})
	return valid
}

func (s *TOTPService) EncryptSecret(plain string) (string, error) {
	block, err := aes.NewCipher(s.encryptionKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (s *TOTPService) DecryptSecret(encoded string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(s.encryptionKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return "", errors.New("invalid ciphertext")
	}
	nonce, ciphertext := data[:nonceSize], data[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func normalizeRecoveryCode(code string) string {
	code = strings.TrimSpace(code)
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return strings.ToUpper(code)
}

func (s *TOTPService) GenerateRecoveryCodes(n int) (plainCodes []string, hashes []string, err error) {
	for i := 0; i < n; i++ {
		code, err := randomRecoveryCode()
		if err != nil {
			return nil, nil, err
		}
		normalized := normalizeRecoveryCode(code)
		hash, err := bcrypt.GenerateFromPassword([]byte(normalized), bcrypt.DefaultCost)
		if err != nil {
			return nil, nil, err
		}
		plainCodes = append(plainCodes, code)
		hashes = append(hashes, string(hash))
	}
	return plainCodes, hashes, nil
}

func (s *TOTPService) VerifyRecoveryCode(code, hash string) bool {
	normalized := normalizeRecoveryCode(code)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(normalized)) == nil {
		return true
	}
	// Fallback for legacy recovery codes hashed before normalization (mixed-case / with dash)
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(strings.TrimSpace(code))) == nil
}

func randomRecoveryCode() (string, error) {
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])[:8]
	return fmt.Sprintf("%s-%s", code[:4], code[4:]), nil
}

func (s *TOTPService) GenerateQRCodeBase64(provisioningURI string) (string, error) {
	png, err := qrcode.Encode(provisioningURI, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}
