package domain

import "time"

type User struct {
	ID        string   `json:"id"`
	FullName  string   `json:"fullName"`
	Email     string   `json:"email"`
	KYCStatus string   `json:"kycStatus"`
	Roles     []string `json:"roles"`
	StepUp    bool     `json:"-"`
}

func (u User) HasRole(role string) bool {
	for _, candidate := range u.Roles {
		if candidate == role || candidate == "ops_admin" {
			return true
		}
	}
	return false
}

type AuthSession struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type Account struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Currency      string `json:"currency"`
	BalanceMinor  string `json:"balanceMinor"`
	NormalBalance string `json:"normalBalance"`
}

type Wallet struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Asset         string `json:"asset"`
	Network       string `json:"network"`
	Address       string `json:"address"`
	BalanceAtomic string `json:"balanceAtomic"`
	WatchOnly     bool   `json:"watchOnly"`
}

type ActivityItem struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Reference    string `json:"reference"`
	Status       string `json:"status"`
	AmountMinor  string `json:"amountMinor"`
	Currency     string `json:"currency"`
	Description  string `json:"description"`
	CreatedAt    string `json:"createdAt"`
	ProviderMode string `json:"providerMode,omitempty"`
}

type Reconciliation struct {
	LedgerBalanced     bool   `json:"ledgerBalanced"`
	UnreconciledBreaks int    `json:"unreconciledBreaks"`
	LastCheckedAt      string `json:"lastCheckedAt"`
	PendingOutbox      int    `json:"pendingOutbox"`
}

type Dashboard struct {
	User           User           `json:"user"`
	Accounts       []Account      `json:"accounts"`
	Wallets        []Wallet       `json:"wallets"`
	RecentActivity []ActivityItem `json:"recentActivity"`
	Reconciliation Reconciliation `json:"reconciliation"`
	Environment    string         `json:"environment"`
}

type Quote struct {
	ID                     string `json:"id"`
	Asset                  string `json:"asset"`
	Network                string `json:"network"`
	FundingAmountMinor     string `json:"fundingAmountMinor"`
	VendorFeeMinor         string `json:"vendorFeeMinor"`
	PlatformFeeMinor       string `json:"platformFeeMinor"`
	NetworkFeeMinor        string `json:"networkFeeMinor"`
	TotalFeeMinor          string `json:"totalFeeMinor"`
	PayoutAmountMinor      string `json:"payoutAmountMinor"`
	PayoutAtomic           string `json:"payoutAtomic"`
	AssetDecimals          int    `json:"assetDecimals"`
	Status                 string `json:"status"`
	ExpiresAt              string `json:"expiresAt"`
	Provider               string `json:"provider"`
	ProviderMode           string `json:"providerMode"`
	ProviderQuoteReference string `json:"providerQuoteReference"`
	RoutingStrategy        string `json:"routingStrategy"`
	CandidateCount         int    `json:"candidateCount"`
}

type Conversion struct {
	ID                  string `json:"id"`
	QuoteID             string `json:"quoteId"`
	Status              string `json:"status"`
	DestinationAddress  string `json:"destinationAddress"`
	ProviderReference   string `json:"providerReference"`
	SettlementReference string `json:"settlementReference"`
	ProviderMode        string `json:"providerMode"`
	Provider            string `json:"provider"`
	RoutingStrategy     string `json:"routingStrategy"`
	CreatedAt           string `json:"createdAt"`
}

type QuoteRequest struct {
	Asset              string `json:"asset"`
	Network            string `json:"network"`
	FundingAmountMinor uint64 `json:"fundingAmountMinor,string"`
}

type ConversionRequest struct {
	QuoteID            string `json:"quoteId"`
	DestinationAddress string `json:"destinationAddress"`
	IdempotencyKey     string `json:"idempotencyKey"`
}

type WalletRequest struct {
	Label   string `json:"label"`
	Asset   string `json:"asset"`
	Network string `json:"network"`
	Address string `json:"address"`
}

type RiskDecision struct {
	Score        int      `json:"score"`
	Decision     string   `json:"decision"`
	Reasons      []string `json:"reasons"`
	ModelVersion string   `json:"model_version"`
}

var ErrNotFound = &DomainError{Code: "not_found", Message: "Resource not found"}
var ErrConflict = &DomainError{Code: "conflict", Message: "Request conflicts with current state"}

type DomainError struct {
	Code    string
	Message string
}

func (e *DomainError) Error() string { return e.Message }

func NewError(code, message string) error { return &DomainError{Code: code, Message: message} }

func NowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }
