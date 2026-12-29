package platform

import (
	"os"
	"strconv"
)

type Config struct {
	Port                  int
	DatabaseURL           string
	DataDir               string
	Environment           string
	AllowDemoAuth         bool
	JWTSecret             string
	RiskServiceURL        string
	WhatsAppVerifyToken   string
	WhatsAppAppSecret     string
	WhatsAppAccessToken   string
	WhatsAppPhoneNumberID string
	WhatsAppGraphVersion  string
}

func LoadConfig() Config {
	environment := getenv("APP_ENV", "sandbox")
	secret := os.Getenv("AUTH_JWT_SECRET")
	if secret == "" {
		secret = "local-sandbox-only-change-me"
	}
	return Config{
		Port:                  intEnv("PORT", 4000),
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		DataDir:               getenv("DATA_DIR", ".data/anytime"),
		Environment:           environment,
		AllowDemoAuth:         environment == "sandbox" && getenv("ALLOW_DEMO_AUTH", "true") == "true",
		JWTSecret:             secret,
		RiskServiceURL:        getenv("RISK_SERVICE_URL", "http://127.0.0.1:4100"),
		WhatsAppVerifyToken:   os.Getenv("WHATSAPP_VERIFY_TOKEN"),
		WhatsAppAppSecret:     os.Getenv("WHATSAPP_APP_SECRET"),
		WhatsAppAccessToken:   os.Getenv("WHATSAPP_ACCESS_TOKEN"),
		WhatsAppPhoneNumberID: os.Getenv("WHATSAPP_PHONE_NUMBER_ID"),
		WhatsAppGraphVersion:  getenv("WHATSAPP_GRAPH_VERSION", "v24.0"),
	}
}

func (c Config) WhatsAppLive() bool {
	return c.WhatsAppAccessToken != "" && c.WhatsAppPhoneNumberID != ""
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func intEnv(key string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(key)); err == nil && value > 0 {
		return value
	}
	return fallback
}
