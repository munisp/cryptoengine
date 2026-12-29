package domain

type PortfolioMarginSnapshot struct {
	Enabled                     bool   `json:"enabled"`
	EquityMinor                 string `json:"equityMinor"`
	AvailableCashMinor          string `json:"availableCashMinor"`
	PositionMarginMinor         string `json:"positionMarginMinor"`
	UnrealizedPnlMinor          string `json:"unrealizedPnlMinor"`
	SpotCollateralMinor         string `json:"spotCollateralMinor"`
	LoanCollateralMinor         string `json:"loanCollateralMinor"`
	LoanDebtMinor               string `json:"loanDebtMinor"`
	InitialRequirementMinor     string `json:"initialRequirementMinor"`
	MaintenanceRequirementMinor string `json:"maintenanceRequirementMinor"`
	AvailableMarginMinor        string `json:"availableMarginMinor"`
	MaintenanceHealthy          bool   `json:"maintenanceHealthy"`
	CollateralHaircutBPS        int    `json:"collateralHaircutBps"`
	LoanCollateralHaircutBPS    int    `json:"loanCollateralHaircutBps"`
}

type OptionRequest struct {
	Market           string `json:"market"`
	OptionType       string `json:"optionType"`
	QuantityAtomic   uint64 `json:"quantityAtomic,string"`
	StrikePriceTicks uint64 `json:"strikePriceTicks,string"`
	MaxPremiumMinor  uint64 `json:"maxPremiumMinor,string"`
	ExpiryAt         string `json:"expiryAt"`
	IdempotencyKey   string `json:"idempotencyKey"`
}

type OptionPosition struct {
	ID                 string `json:"id"`
	Market             string `json:"market"`
	OptionType         string `json:"optionType"`
	QuantityAtomic     string `json:"quantityAtomic"`
	StrikePriceTicks   string `json:"strikePriceTicks"`
	MarkPriceTicks     string `json:"markPriceTicks"`
	PremiumMinor       string `json:"premiumMinor"`
	CurrentPayoffMinor string `json:"currentPayoffMinor"`
	SettledPayoffMinor string `json:"settledPayoffMinor"`
	ExpiryAt           string `json:"expiryAt"`
	Status             string `json:"status"`
	OpenedAt           string `json:"openedAt"`
}

type RFQRequest struct {
	Market         string `json:"market"`
	Side           string `json:"side"`
	QuantityAtomic uint64 `json:"quantityAtomic,string"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type RFQCandidate struct {
	Provider   string `json:"provider"`
	PriceTicks string `json:"priceTicks"`
	QuoteMinor string `json:"quoteMinor"`
	FeeMinor   string `json:"feeMinor"`
	TotalMinor string `json:"totalMinor"`
}

type InstitutionalRFQ struct {
	ID              string         `json:"id"`
	Market          string         `json:"market"`
	Side            string         `json:"side"`
	QuantityAtomic  string         `json:"quantityAtomic"`
	WinningProvider string         `json:"winningProvider"`
	PriceTicks      string         `json:"priceTicks"`
	QuoteMinor      string         `json:"quoteMinor"`
	FeeMinor        string         `json:"feeMinor"`
	Candidates      []RFQCandidate `json:"candidates"`
	Status          string         `json:"status"`
	OrderID         string         `json:"orderId,omitempty"`
	ProviderMode    string         `json:"providerMode"`
	ExpiresAt       string         `json:"expiresAt"`
	CreatedAt       string         `json:"createdAt"`
}
