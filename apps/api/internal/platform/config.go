package platform

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port                   int
	DatabaseURL            string
	DataDir                string
	Environment            string
	AllowDemoAuth          bool
	JWTSecret              string
	OIDCIssuer             string
	OIDCAudience           string
	OIDCJWKSURL            string
	WebAuthnRPID           string
	WebAuthnRPDisplayName  string
	CORSOrigins            []string
	FIXListenAddress       string
	FIXTLSCertFile         string
	FIXTLSKeyFile          string
	RiskServiceURL         string
	BankProvider           string
	BankAPIURL             string
	BankAPIToken           string
	BankWebhookSecret      string
	CardProvider           string
	CardAPIURL             string
	CardAPIToken           string
	CardWebhookSecret      string
	RampProvider           string
	RampAPIURL             string
	RampAPIToken           string
	RampWebhookSecret      string
	CheckoutProvider       string
	CheckoutAPIURL         string
	CheckoutAPIToken       string
	CheckoutWebhookSecret  string
	ScreeningAPIURL        string
	ScreeningAPIToken      string
	ChainRelayURL          string
	ChainRelayToken        string
	BTCPayURL              string
	BTCPayStoreID          string
	BTCPayAPIKey           string
	KafkaBrokers           []string
	KafkaTopicPrefix       string
	DaprHTTPEndpoint       string
	DaprPubSub             string
	TemporalAddress        string
	TemporalNamespace      string
	MojaloopAPIURL         string
	MojaloopAPIToken       string
	MojaloopCallbackSecret string
	LedgerBackend          string
	TigerBeetleAddresses   string
	TigerBeetleClusterID   string
	WhatsAppVerifyToken    string
	WhatsAppAppSecret      string
	WhatsAppAccessToken    string
	WhatsAppPhoneNumberID  string
	WhatsAppGraphVersion   string
}

func LoadConfig() Config {
	environment := getenv("APP_ENV", "sandbox")
	secret := os.Getenv("AUTH_JWT_SECRET")
	if secret == "" {
		secret = "local-sandbox-only-change-me"
	}
	return Config{
		Port:                   intEnv("PORT", 4000),
		DatabaseURL:            os.Getenv("DATABASE_URL"),
		DataDir:                getenv("DATA_DIR", ".data/anytime"),
		Environment:            environment,
		AllowDemoAuth:          environment == "sandbox" && getenv("ALLOW_DEMO_AUTH", "true") == "true",
		JWTSecret:              secret,
		OIDCIssuer:             os.Getenv("OIDC_ISSUER"),
		OIDCAudience:           os.Getenv("OIDC_AUDIENCE"),
		OIDCJWKSURL:            os.Getenv("OIDC_JWKS_URL"),
		WebAuthnRPID:           getenv("WEBAUTHN_RP_ID", "localhost"),
		WebAuthnRPDisplayName:  getenv("WEBAUTHN_RP_DISPLAY_NAME", "Anytime"),
		CORSOrigins:            csvEnv("CORS_ORIGINS", "http://localhost:3000,http://127.0.0.1:3000"),
		FIXListenAddress:       os.Getenv("FIX_LISTEN_ADDRESS"),
		FIXTLSCertFile:         os.Getenv("FIX_TLS_CERT_FILE"),
		FIXTLSKeyFile:          os.Getenv("FIX_TLS_KEY_FILE"),
		RiskServiceURL:         getenv("RISK_SERVICE_URL", "http://127.0.0.1:4100"),
		BankProvider:           getenv("BANK_PROVIDER", "sandbox-bank"),
		BankAPIURL:             os.Getenv("BANK_API_URL"),
		BankAPIToken:           os.Getenv("BANK_API_TOKEN"),
		BankWebhookSecret:      os.Getenv("BANK_WEBHOOK_SECRET"),
		CardProvider:           getenv("CARD_PROVIDER", "sandbox-issuer"),
		CardAPIURL:             os.Getenv("CARD_API_URL"),
		CardAPIToken:           os.Getenv("CARD_API_TOKEN"),
		CardWebhookSecret:      os.Getenv("CARD_WEBHOOK_SECRET"),
		RampProvider:           os.Getenv("RAMP_PROVIDER"),
		RampAPIURL:             os.Getenv("RAMP_API_URL"),
		RampAPIToken:           os.Getenv("RAMP_API_TOKEN"),
		RampWebhookSecret:      os.Getenv("RAMP_WEBHOOK_SECRET"),
		CheckoutProvider:       os.Getenv("CHECKOUT_PROVIDER"),
		CheckoutAPIURL:         os.Getenv("CHECKOUT_API_URL"),
		CheckoutAPIToken:       os.Getenv("CHECKOUT_API_TOKEN"),
		CheckoutWebhookSecret:  os.Getenv("CHECKOUT_WEBHOOK_SECRET"),
		ScreeningAPIURL:        os.Getenv("KYC_SCREENING_API_URL"),
		ScreeningAPIToken:      os.Getenv("KYC_SCREENING_API_TOKEN"),
		ChainRelayURL:          os.Getenv("CHAIN_RELAY_URL"),
		ChainRelayToken:        os.Getenv("CHAIN_RELAY_TOKEN"),
		BTCPayURL:              os.Getenv("BTCPAY_URL"),
		BTCPayStoreID:          os.Getenv("BTCPAY_STORE_ID"),
		BTCPayAPIKey:           os.Getenv("BTCPAY_API_KEY"),
		KafkaBrokers:           csvEnv("KAFKA_BROKERS", ""),
		KafkaTopicPrefix:       getenv("KAFKA_TOPIC_PREFIX", "anytime.sandbox"),
		DaprHTTPEndpoint:       os.Getenv("DAPR_HTTP_ENDPOINT"),
		DaprPubSub:             getenv("DAPR_PUBSUB", "anytime-events"),
		TemporalAddress:        os.Getenv("TEMPORAL_ADDRESS"),
		TemporalNamespace:      getenv("TEMPORAL_NAMESPACE", "anytime"),
		MojaloopAPIURL:         os.Getenv("MOJALOOP_API_URL"),
		MojaloopAPIToken:       os.Getenv("MOJALOOP_API_TOKEN"),
		MojaloopCallbackSecret: os.Getenv("MOJALOOP_CALLBACK_SECRET"),
		LedgerBackend:          getenv("LEDGER_BACKEND", "postgres"),
		TigerBeetleAddresses:   os.Getenv("TIGERBEETLE_ADDRESSES"),
		TigerBeetleClusterID:   os.Getenv("TIGERBEETLE_CLUSTER_ID"),
		WhatsAppVerifyToken:    os.Getenv("WHATSAPP_VERIFY_TOKEN"),
		WhatsAppAppSecret:      os.Getenv("WHATSAPP_APP_SECRET"),
		WhatsAppAccessToken:    os.Getenv("WHATSAPP_ACCESS_TOKEN"),
		WhatsAppPhoneNumberID:  os.Getenv("WHATSAPP_PHONE_NUMBER_ID"),
		WhatsAppGraphVersion:   getenv("WHATSAPP_GRAPH_VERSION", "v24.0"),
	}
}

func (c Config) WhatsAppLive() bool {
	return c.WhatsAppAccessToken != "" && c.WhatsAppPhoneNumberID != ""
}

func (c Config) OIDC() OIDCConfig {
	return OIDCConfig{Issuer: c.OIDCIssuer, Audience: c.OIDCAudience, JWKSURL: c.OIDCJWKSURL}
}

func (c Config) Production() bool { return c.Environment == "production" }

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

func csvEnv(key, fallback string) []string {
	value := getenv(key, fallback)
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
