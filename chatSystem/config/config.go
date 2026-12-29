package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

type Config struct {
	AppName string
	AppEnv  string
	Port    string

	// Database
	DatabaseURL string
	DBHost      string
	DBPort      string
	DBName      string
	DBUser      string
	DBPassword  string
	DBSSLMode   string

	// Redis
	RedisHost     string
	RedisPort     string
	RedisUsername string
	RedisPassword string

	// JWT (Application Auth)
	JWTAccessSecret  string
	JWTRefreshSecret string

	// Centrifugo Config
	CentrifugoAPIURL             string
	CentrifugoAPIKey             string
	CentrifugoTokenHMACSecretKey string
	CentrifugoProxySecret        string
	CentrifugoTokenTTL           time.Duration
	CentrifugoWSURL              string

	// Cloudflare R2 / AWS S3-compatible Storage
	R2AccountID       string
	R2AccessKeyID     string
	R2AccessKeySecret string
	R2BucketName      string
	R2PublicURL       string
	R2Endpoint        string
	R2Region          string

	// File Upload Settings
	MaxFileSizeBytes int64
	ClamAVAddr       string

	// Per-user Rate Limits (requests per minute)
	RateLimitMessagesPerMin int
	RateLimitFilesPerMin    int
	RateLimitSearchPerMin   int

	// Path to the loaded .env file (if found)
	EnvFilePath string
}

// FindAndLoadEnv searches current and parent directories for .env and loads it
func FindAndLoadEnv() string {
	currDir, err := os.Getwd()
	var foundPath string
	if err == nil {
		dir := currDir
		for i := 0; i < 5; i++ {
			candidate := filepath.Join(dir, ".env")
			if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
				if err := godotenv.Load(candidate); err == nil {
					foundPath = candidate
					viper.SetConfigFile(candidate)
					_ = viper.ReadInConfig()
					break
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	if foundPath == "" {
		// Fallback check standard relative paths
		candidates := []string{".env", "../.env", "../../.env", "../../../.env"}
		for _, c := range candidates {
			if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
				if err := godotenv.Load(c); err == nil {
					foundPath = c
					viper.SetConfigFile(c)
					_ = viper.ReadInConfig()
					break
				}
			}
		}
	}

	viper.AutomaticEnv()
	return foundPath
}

// LoadConfig loads configuration from environment variables and .env file
func LoadConfig() (*Config, error) {
	loadedPath := FindAndLoadEnv()
	if loadedPath != "" {
		log.Printf("[ChatSystem Config] Loaded configuration from %s", loadedPath)
	}

	port := getEnv("PORT", "8080")
	if port == "" {
		port = "8080"
	}

	maxFileSizeStr := getEnv("MAX_FILE_SIZE_BYTES", "26214400") // 25 MB default
	maxFileSize, err := strconv.ParseInt(maxFileSizeStr, 10, 64)
	if err != nil {
		maxFileSize = 25 * 1024 * 1024
	}

	ttlSecondsStr := getEnv("CENTRIFUGO_TOKEN_TTL_SECONDS", "3600")
	ttlSeconds, err := strconv.Atoi(ttlSecondsStr)
	if err != nil {
		ttlSeconds = 3600
	}

	centrifugoAPIURL := getEnv("CENTRIFUGO_API_URL", "http://localhost:8000/api")
	centrifugoAPIKey := getEnv("CENTRIFUGO_API_KEY", "")
	centrifugoSecret := getEnv("CENTRIFUGO_TOKEN_HMAC_SECRET_KEY", "")
	centrifugoProxySecret := getEnv("CENTRIFUGO_PROXY_SECRET", "")
	centrifugoWS := getEnv("CENTRIFUGO_WS_URL", "wss://chat.techguild.io/connection/websocket")

	// JWT Access Secret (support JWT_ACCESS_SECRET or JWT_SECRET, no hardcoded fallback)
	jwtAccess := getEnv("JWT_ACCESS_SECRET", "")
	if jwtAccess == "" {
		jwtAccess = getEnv("JWT_SECRET", "")
	}

	jwtRefresh := getEnv("JWT_REFRESH_SECRET", "")

	appName := getEnv("APP_NAME", "techguild-chatsystem")
	appEnv := getEnv("APP_ENV", "development")

	cfg := &Config{
		AppName:                      appName,
		AppEnv:                       appEnv,
		Port:                         port,
		DatabaseURL:                  getEnv("DATABASE_URL", ""),
		DBHost:                       getEnv("DB_HOST", "localhost"),
		DBPort:                       getEnv("DB_PORT", "5432"),
		DBName:                       getEnv("DB_NAME", "techguild"),
		DBUser:                       getEnv("DB_USER", "postgres"),
		DBPassword:                   getEnv("DB_PASSWORD", "postgres"),
		DBSSLMode:                    getEnv("DB_SSLMODE", "disable"),
		RedisHost:                    getEnv("REDIS_HOST", "localhost"),
		RedisPort:                    getEnv("REDIS_PORT", "6379"),
		RedisUsername:                getEnv("REDIS_USERNAME", ""),
		RedisPassword:                getEnv("REDIS_PASSWORD", ""),
		JWTAccessSecret:              jwtAccess,
		JWTRefreshSecret:             jwtRefresh,
		CentrifugoAPIURL:             centrifugoAPIURL,
		CentrifugoAPIKey:             centrifugoAPIKey,
		CentrifugoTokenHMACSecretKey: centrifugoSecret,
		CentrifugoProxySecret:        centrifugoProxySecret,
		CentrifugoTokenTTL:           time.Duration(ttlSeconds) * time.Second,
		CentrifugoWSURL:              centrifugoWS,
		R2AccountID:                  getEnv("R2_ACCOUNT_ID", ""),
		R2AccessKeyID:                getEnv("R2_ACCESS_KEY_ID", ""),
		R2AccessKeySecret:            getEnv("R2_ACCESS_KEY_SECRET", ""),
		R2BucketName:                 getEnv("R2_BUCKET_NAME", ""),
		R2PublicURL:                  getEnv("R2_PUBLIC_URL", ""),
		R2Endpoint:                   getEnv("R2_ENDPOINT", ""),
		R2Region:                     getEnv("R2_REGION", "auto"),
		MaxFileSizeBytes:             maxFileSize,
		ClamAVAddr:                   getEnv("CLAMAV_ADDR", ""),
		RateLimitMessagesPerMin:      getEnvInt("CHAT_RATE_LIMIT_MESSAGES_PER_MIN", 60),
		RateLimitFilesPerMin:         getEnvInt("CHAT_RATE_LIMIT_FILES_PER_MIN", 10),
		RateLimitSearchPerMin:        getEnvInt("CHAT_RATE_LIMIT_SEARCH_PER_MIN", 30),
		EnvFilePath:                  loadedPath,
	}

	if err := validateRequiredSecrets(cfg, getEnv("GIN_MODE", "")); err != nil {
		return nil, err
	}

	return cfg, nil
}

// IsDevelopmentEnv returns true only for local/dev/test environments and always false when GIN_MODE=release.
func IsDevelopmentEnv(appEnv, ginMode string) bool {
	if strings.EqualFold(strings.TrimSpace(ginMode), "release") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(appEnv)) {
	case "", "development", "dev", "test", "testing", "local":
		return true
	default:
		return false
	}
}

func validateRequiredSecrets(cfg *Config, ginMode string) error {
	if IsDevelopmentEnv(cfg.AppEnv, ginMode) {
		return nil
	}
	required := []struct {
		name  string
		value string
	}{
		{"JWT_ACCESS_SECRET", cfg.JWTAccessSecret},
		{"CENTRIFUGO_TOKEN_HMAC_SECRET_KEY", cfg.CentrifugoTokenHMACSecretKey},
		{"CENTRIFUGO_API_KEY", cfg.CentrifugoAPIKey},
		{"CENTRIFUGO_PROXY_SECRET", cfg.CentrifugoProxySecret},
		{"CLAMAV_ADDR", cfg.ClamAVAddr},
		{"R2_ACCESS_KEY_ID", cfg.R2AccessKeyID},
		{"R2_ACCESS_KEY_SECRET", cfg.R2AccessKeySecret},
		{"R2_BUCKET_NAME", cfg.R2BucketName},
		{"R2_PUBLIC_URL", cfg.R2PublicURL},
	}
	var missing []string
	for _, item := range required {
		if strings.TrimSpace(item.value) == "" {
			missing = append(missing, item.name)
		}
	}
	hasStorageEndpoint := strings.TrimSpace(cfg.R2AccountID) != "" ||
		strings.TrimSpace(cfg.R2Endpoint) != "" ||
		(strings.TrimSpace(cfg.R2Region) != "" && !strings.EqualFold(strings.TrimSpace(cfg.R2Region), "auto"))
	if !hasStorageEndpoint {
		missing = append(missing, "R2_ACCOUNT_ID|R2_REGION|R2_ENDPOINT")
	}
	if len(missing) > 0 {
		return fmt.Errorf("[ChatSystem Config] missing required secrets in non-development environment: %s", strings.Join(missing, ", "))
	}
	return nil
}

func getEnvInt(key string, defaultVal int) int {
	raw := strings.TrimSpace(getEnv(key, ""))
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return defaultVal
	}
	return v
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	if val := viper.GetString(key); val != "" {
		return val
	}
	return defaultVal
}
