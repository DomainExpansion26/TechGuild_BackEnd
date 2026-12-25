package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"

	"techguild-backend/utils"
)

func isRegularFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// FindEnvFile locates the backend .env file regardless of which directory
// the process is launched from (backend/, backend/cmd/server/, repo root,
// workspace root, or a compiled binary path).
func FindEnvFile() string {
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 6; i++ {
			for _, candidate := range []string{
				filepath.Join(dir, ".env"),
				filepath.Join(dir, "backend", ".env"),
				filepath.Join(dir, "TechGuild_BackEnd", "backend", ".env"),
			} {
				if isRegularFile(candidate) {
					return candidate
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 4; i++ {
			for _, candidate := range []string{
				filepath.Join(dir, ".env"),
				filepath.Join(dir, "backend", ".env"),
			} {
				if isRegularFile(candidate) {
					return candidate
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	if _, file, _, ok := runtime.Caller(0); ok {
		candidate := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".env"))
		if isRegularFile(candidate) {
			return candidate
		}
	}

	return ""
}

// LoadEnvFile finds and loads the backend .env file into the process
// environment without overriding variables that are already set.
func LoadEnvFile() (string, error) {
	path := FindEnvFile()
	if path == "" {
		return "", os.ErrNotExist
	}
	if err := godotenv.Load(path); err != nil {
		return path, err
	}
	return path, nil
}

func LoadConfig() (*Config, error) {

	// Defaults MUST be registered before reading .env so a partial .env still
	// yields safe values. KYC_SHADOW_MODE defaults to TRUE, matching the
	// Python worker's SHADOW_MODE default. If one side is flipped without the
	// other the router overrides Python's decision incorrectly —
	// LogKYCShadowModeAssertion warns about that at startup.
	viper.SetDefault("KYC_SHADOW_MODE", true)
	viper.SetDefault("KYC_ROLLOUT_COHORT_PCT", 0)
	viper.SetDefault("KYC_POLICY_VERSION", "phase3-v1")
	viper.SetDefault("KYC_ROUTER_INTERVAL_SECONDS", 60)
	// DPDP Act: KYC document images are deleted 30 days after the record
	// reaches a terminal state. A non-positive value disables the job.
	viper.SetDefault("KYC_DOC_RETENTION_DAYS", 30)

	viper.SetDefault("THRESHOLD_FACE_AUTO_PASS", 0.363)
	viper.SetDefault("THRESHOLD_FACE_REVIEW", 0.300)
	viper.SetDefault("THRESHOLD_FACE_REJECT", 0.240)
	viper.SetDefault("THRESHOLD_LIVE_PASS", 0.90)
	viper.SetDefault("THRESHOLD_LIVE_REJECT", 0.50)
	viper.SetDefault("THRESHOLD_OCR_PASS", 0.80)
	viper.SetDefault("THRESHOLD_AADHAAR_FLOOR", 0.35)

	// Phase B document-in-selfie gate. Registered here for the same reason as
	// the thresholds above: a partial .env must still yield safe values.
	// DOC_IN_SELFIE_REJECT_ON_MISMATCH and THRESHOLD_REQUIRE_QR default TRUE,
	// the strict behaviour; THRESHOLD_REQUIRE_QR=false is an explicit operator
	// opt-out for QR-certificate outages.
	viper.SetDefault("DOC_IN_SELFIE_APPROVE_THRESHOLD", 75)
	viper.SetDefault("DOC_IN_SELFIE_MANUAL_THRESHOLD", 25)
	viper.SetDefault("DOC_IN_SELFIE_REJECT_ON_MISMATCH", true)
	viper.SetDefault("THRESHOLD_REQUIRE_QR", true)

	// PostgreSQL connection pool defaults
	viper.SetDefault("DB_MAX_OPEN_CONNS", 25)
	viper.SetDefault("DB_MAX_IDLE_CONNS", 10)
	viper.SetDefault("DB_CONN_MAX_LIFETIME", "30m")
	viper.SetDefault("DB_CONN_MAX_IDLE_TIME", "5m")

	if envPath := FindEnvFile(); envPath != "" {
		viper.SetConfigFile(envPath)
		_ = viper.ReadInConfig()
		// SEC-001: export .env into the process environment (without overriding
		// real environment variables) BEFORE any secret is read via os.Getenv.
		// viper.ReadInConfig only exposes .env keys through viper, not the
		// environment, and package-level secret initialization was removed —
		// lazy secret loading relies on this export having happened.
		_ = godotenv.Load(envPath)
	}
	viper.AutomaticEnv()

	cfg := &Config{
		AppName: viper.GetString("APP_NAME"),
		AppEnv:  viper.GetString("APP_ENV"),
		Port:    viper.GetString("PORT"),

		DBHost:     viper.GetString("DB_HOST"),
		DBPort:     viper.GetString("DB_PORT"),
		DBName:     viper.GetString("DB_NAME"),
		DBUser:     viper.GetString("DB_USER"),
		DBPassword: viper.GetString("DB_PASSWORD"),
		DBSSLMode:  viper.GetString("DB_SSLMODE"),

		// PostgresSQL connection pool configuration
		DBMaxOpenConns:    viper.GetInt("DB_MAX_OPEN_CONNS"),
		DBMaxIdleConns:    viper.GetInt("DB_MAX_IDLE_CONNS"),
		DBConnMaxLifetime: viper.GetDuration("DB_CONN_MAX_LIFETIME"),
		DBConnMaxIdleTime: viper.GetDuration("DB_CONN_MAX_IDLE_TIME"),

		RedisHost:     viper.GetString("REDIS_HOST"),
		RedisPort:     viper.GetString("REDIS_PORT"),
		RedisUsername: viper.GetString("REDIS_USERNAME"),
		RedisPassword: viper.GetString("REDIS_PASSWORD"),

		FrontendURL:      viper.GetString("FRONTEND_URL"),
		ZudokuURL:        viper.GetString("ZUDOKU_URL"),
		GeoNamesUsername: viper.GetString("GEONAMES_USERNAME"),

		SMTPHost:     viper.GetString("SMTP_HOST"),
		SMTPPort:     viper.GetString("SMTP_PORT"),
		SMTPEmail:    viper.GetString("SMTP_EMAIL"),
		SMTPPassword: viper.GetString("SMTP_PASSWORD"),

		PaymentProvider:       viper.GetString("PAYMENT_PROVIDER"),
		RazorpayKeyID:         viper.GetString("RAZORPAY_KEY_ID"),
		RazorpayKeySecret:     viper.GetString("RAZORPAY_KEY_SECRET"),
		RazorpayWebhookSecret: viper.GetString("RAZORPAY_WEBHOOK_SECRET"),

		RazorpayXKeyID:         viper.GetString("RAZORPAYX_KEY_ID"),
		RazorpayXKeySecret:     viper.GetString("RAZORPAYX_KEY_SECRET"),
		RazorpayXAccountNumber: viper.GetString("RAZORPAYX_ACCOUNT_NUMBER"),

		ClientProcessingFeeBps:     optionalInt64("CLIENT_PROCESSING_FEE_BPS"),
		FreelancerProcessingFeeBps: optionalInt64("FREELANCER_PROCESSING_FEE_BPS"),

		KYCPolicy: KYCPolicy{
			ShadowMode:       viper.GetBool("KYC_SHADOW_MODE"),
			RolloutCohortPct: viper.GetInt("KYC_ROLLOUT_COHORT_PCT"),
			PolicyVersion:    viper.GetString("KYC_POLICY_VERSION"),
			FaceAutoPass:     viper.GetFloat64("THRESHOLD_FACE_AUTO_PASS"),
			FaceReview:       viper.GetFloat64("THRESHOLD_FACE_REVIEW"),
			FaceReject:       viper.GetFloat64("THRESHOLD_FACE_REJECT"),
			LivenessPass:     viper.GetFloat64("THRESHOLD_LIVE_PASS"),
			LivenessReject:   viper.GetFloat64("THRESHOLD_LIVE_REJECT"),
			OCRPass:          viper.GetFloat64("THRESHOLD_OCR_PASS"),
			AadhaarFloor:     viper.GetFloat64("THRESHOLD_AADHAAR_FLOOR"),

			DocInSelfieApproveThreshold: getIntWithDefault("DOC_IN_SELFIE_APPROVE_THRESHOLD", 75),
			DocInSelfieManualThreshold:  getIntWithDefault("DOC_IN_SELFIE_MANUAL_THRESHOLD", 25),
			DocInSelfieRejectOnMismatch: viper.GetBool("DOC_IN_SELFIE_REJECT_ON_MISMATCH"),
			RequireQRVerified:           viper.GetBool("THRESHOLD_REQUIRE_QR"),
		},
		RouterIntervalSeconds: viper.GetInt("KYC_ROUTER_INTERVAL_SECONDS"),

		// getIntWithDefault, not GetInt: an unset value must not collapse to 0
		// and busy-loop the reconciliation job.
		ReconciliationIntervalSeconds: getIntWithDefault("RECONCILIATION_INTERVAL_SECONDS", 180),

		KYCIPPepper:    os.Getenv("KYC_IP_HASH_PEPPER"),
		TrustedProxies: os.Getenv("KYC_TRUSTED_PROXY_CIDRS"),

		RateLimitIPPepper: os.Getenv("RATE_LIMIT_IP_PEPPER"),

		AccountLockoutPepper: os.Getenv("ACCOUNT_LOCKOUT_PEPPER"),

		// DPDP Act retention window. getIntWithDefault matters here: an
		// unset KYC_DOC_RETENTION_DAYS must NOT collapse to 0, which would
		// silently disable the cleanup job. A declared 0 still disables it
		// deliberately (see kycjobs.StartKYCDocumentCleanup).
		KYCDocRetentionDays: getIntWithDefault("KYC_DOC_RETENTION_DAYS", 30),
	}

	// Phase 4: fail closed in production when the IP-hash pepper is absent.
	// Development (and test) processes may run without it.
	if cfg.KYCIPPepper == "" && isProductionEnv() {
		log.Fatal(
			"[config] KYC_IP_HASH_PEPPER must be set in production " +
				"(generate with: openssl rand -hex 32)",
		)
	}

	// SEC-001: fail closed in production when required secrets are missing,
	// empty, or malformed. Tests inject explicit test values.
	if err := validateProductionSecrets(); err != nil {
		return nil, err
	}

	LogKYCShadowModeAssertion(cfg.KYCPolicy)

	return cfg, nil
}

// validateProductionSecrets fails closed in production when any required secret
// is missing or empty, still holds a .env.example placeholder, or is too weak to
// be usable: JWT_* secrets must be at least 32 bytes, BANK_DETAILS_ENCRYPTION_KEY
// exactly 32 bytes, and TWO_FACTOR_ENCRYPTION_KEY valid base64 decoding to 32
// bytes. Non-production processes (development, tests) are not blocked; tests
// inject their own values and there is no fallback in the production code paths.
func validateProductionSecrets() error {
	if !isProductionEnv() {
		return nil
	}

	required := []string{
		"JWT_ACCESS_SECRET",
		"JWT_REFRESH_SECRET",
		"PASSWORD_RESET_SECRET",
		"TWO_FACTOR_ENCRYPTION_KEY",
		"TWO_FACTOR_TEMP_TOKEN_SECRET",
		"HASH_SALT",
		"BANK_DETAILS_ENCRYPTION_KEY",
	}

	var missing []string
	for _, key := range required {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			missing = append(missing, key)
			continue
		}
		if strings.HasPrefix(v, "CHANGE_ME") {
			return fmt.Errorf(
				"[config] %s still holds the .env.example placeholder value; set a real secret",
				key,
			)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf(
			"[config] missing required secrets in production: %s must be set (see .env.production.example)",
			strings.Join(missing, ", "),
		)
	}

	for _, key := range []string{"JWT_ACCESS_SECRET", "JWT_REFRESH_SECRET", "PASSWORD_RESET_SECRET"} {
		if len(strings.TrimSpace(os.Getenv(key))) < 32 {
			return fmt.Errorf(
				"[config] %s must be at least 32 bytes in production (generate with: openssl rand -hex 48)",
				key,
			)
		}
	}

	if len(os.Getenv("BANK_DETAILS_ENCRYPTION_KEY")) != 32 {
		return fmt.Errorf(
			"[config] BANK_DETAILS_ENCRYPTION_KEY must be exactly 32 bytes in production (generate with: openssl rand -base64 24)",
		)
	}

	if _, err := utils.DecodeTwoFAEncryptionKey(os.Getenv("TWO_FACTOR_ENCRYPTION_KEY")); err != nil {
		return err
	}
	return nil
}

// isProductionEnv reports whether the process is running in production.
// Production is signalled by APP_ENV=production (see .env.production.example)
// or GIN_MODE=release.
func isProductionEnv() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("GIN_MODE")), "release")
}

// this function reports whether the application is running in production
func IsProductionEnv() bool {
	return isProductionEnv()
}

// getIntWithDefault reads an int key, falling back to the registered default
// when the key is absent from BOTH the environment and the .env file.
//
// viper.IsSet() reports true only for keys supplied by a config file or the
// environment; a value that exists solely as a viper.SetDefault is NOT "set".
// So an operator who never declares DOC_IN_SELFIE_APPROVE_THRESHOLD gets the
// explicit fallback (75) rather than GetInt's zero — a zero threshold would
// silently reduce the approval bar to "score > 0". A declared 0 is honoured.
func getIntWithDefault(key string, fallback int) int {
	if !viper.IsSet(key) {
		return fallback
	}
	return viper.GetInt(key)
}

// optionalInt64 returns nil when the key is absent from BOTH the environment
// and the .env file, and a pointer to the declared value otherwise. It lets a
// deliberate 0 be told apart from "not configured" (PAY-103), following the same
// IsSet-vs-SetDefault rule getIntWithDefault documents: an operator-set 0 is
// honoured, an unset key stays nil so the fee path can apply its own default.
func optionalInt64(key string) *int64 {
	if !viper.IsSet(key) {
		return nil
	}
	v := viper.GetInt64(key)
	return &v
}

// LogKYCShadowModeAssertion prints the Go shadow-mode value next to the Python
// worker's SHADOW_MODE whenever the backend process carries it (shared-env
// deployments). The two .env files live in separate directories, so this only
// catches mismatches that are visible to this process — operators must still
// keep backend/.env and kyc-ml-service/.env in sync by hand.
func LogKYCShadowModeAssertion(p KYCPolicy) {
	log.Printf(
		"[KYC Router] policy shadow_mode=%v rollout_cohort_pct=%d policy_version=%s thresholds(face_auto_pass=%.3f live_pass=%.2f live_reject=%.2f ocr_pass=%.2f aadhaar_floor=%.2f)",
		p.ShadowMode, p.RolloutCohortPct, p.PolicyVersion,
		p.FaceAutoPass, p.LivenessPass, p.LivenessReject, p.OCRPass, p.AadhaarFloor,
	)

	if raw, ok := os.LookupEnv("SHADOW_MODE"); ok {
		pyTrue := raw == "1" || strings.EqualFold(strings.TrimSpace(raw), "true") ||
			strings.EqualFold(strings.TrimSpace(raw), "yes") ||
			strings.EqualFold(strings.TrimSpace(raw), "on")
		if pyTrue != p.ShadowMode {
			log.Printf(
				"[KYC Router] SHADOW MODE MISMATCH: go KYC_SHADOW_MODE=%v vs python SHADOW_MODE=%s — fix before enabling rollout, the router would override Python's routing",
				p.ShadowMode, raw,
			)
		}
	}

	if !p.ShadowMode {
		log.Printf(
			"[KYC Router] WARNING: shadow mode is OFF — the router will approve/reject records for rollout cohort %d%%; ensure kyc-ml-service SHADOW_MODE is set to the same value",
			p.RolloutCohortPct,
		)
	}
}
