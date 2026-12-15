package config

import "os"

func getEnv(key string) string {
	if os.Getenv(key) == "" {
		_, _ = LoadEnvFile()
	}
	return os.Getenv(key)
}

var (
	GoogleClientID     = getEnv("GOOGLE_CLIENT_ID")
	GoogleClientSecret = getEnv("GOOGLE_CLIENT_SECRET")
	GoogleRedirectURL  = getEnv("GOOGLE_REDIRECT_URL")
)

var (
	GitHubClientID     = getEnv("GITHUB_CLIENT_ID")
	GitHubClientSecret = getEnv("GITHUB_CLIENT_SECRET")
	GitHubRedirectURL  = getEnv("GITHUB_REDIRECT_URL")
)
