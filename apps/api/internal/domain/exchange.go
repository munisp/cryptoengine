package domain

type Market struct {
	ID           string `json:"id"`
	BaseAsset    string `json:"baseAsset"`
	QuoteAsset   string `json:"quoteAsset"`
	PriceTicks   string `json:"priceTicks"`
	BestBidTicks string `json:"bestBidTicks"`
	BestAskTicks string `json:"bestAskTicks"`
	Source       string `json:"source"`
	ProviderMode string `json:"providerMode"`
	Sequence     int64  `json:"sequence"`
	ObservedAt   string `json:"observedAt"`
}

type OrderRequest struct {
	Market              string `json:"market"`
	Side                string `json:"side"`
	OrderType           string `json:"orderType"`
	QuantityAtomic      uint64 `json:"quantityAtomic,string"`
	LimitPriceTicks     uint64 `json:"limitPriceTicks,string"`
	StopPriceTicks      uint64 `json:"stopPriceTicks,string"`
	TakeProfitTicks     uint64 `json:"takeProfitTicks,string"`
	TimeInForce         string `json:"timeInForce"`
	TWAPSlices          int    `json:"twapSlices"`
	TWAPIntervalSeconds int    `json:"twapIntervalSeconds"`
	ParticipationBPS    int    `json:"participationBps"`
	MaxSlippageBPS      int    `json:"maxSlippageBps"`
	BasisOffsetTicks    int64  `json:"basisOffsetTicks,string"`
	ClientOrderID       string `json:"clientOrderId"`
}

type ExchangeOrder struct {
	ID               string `json:"id"`
	Market           string `json:"market"`
	Side             string `json:"side"`
	OrderType        string `json:"orderType"`
	Status           string `json:"status"`
	QuantityAtomic   string `json:"quantityAtomic"`
	RemainingAtomic  string `json:"remainingAtomic"`
	LimitPriceTicks  string `json:"limitPriceTicks"`
	StopPriceTicks   string `json:"stopPriceTicks"`
	TakeProfitTicks  string `json:"takeProfitTicks"`
	TimeInForce      string `json:"timeInForce"`
	FilledQuoteMinor string `json:"filledQuoteMinor"`
	ClientOrderID    string `json:"clientOrderId"`
	ParentOrderID    string `json:"parentOrderId,omitempty"`
	NextRunAt        string `json:"nextRunAt,omitempty"`
	ProviderMode     string `json:"providerMode"`
	ParticipationBPS int    `json:"participationBps"`
	MaxSlippageBPS   int    `json:"maxSlippageBps"`
	BasisOffsetTicks string `json:"basisOffsetTicks"`
	CreatedAt        string `json:"createdAt"`
}

type Trade struct {
	ID             string `json:"id"`
	Market         string `json:"market"`
	BuyOrderID     string `json:"buyOrderId"`
	SellOrderID    string `json:"sellOrderId"`
	PriceTicks     string `json:"priceTicks"`
	QuantityAtomic string `json:"quantityAtomic"`
	QuoteMinor     string `json:"quoteMinor"`
	BuyerFeeMinor  string `json:"buyerFeeMinor"`
	SellerFeeMinor string `json:"sellerFeeMinor"`
	ProviderMode   string `json:"providerMode"`
	CreatedAt      string `json:"createdAt"`
}

type OrderBookLevel struct {
	PriceTicks     string `json:"priceTicks"`
	QuantityAtomic string `json:"quantityAtomic"`
	OrderCount     int    `json:"orderCount"`
}

type OrderBook struct {
	Market     string           `json:"market"`
	Bids       []OrderBookLevel `json:"bids"`
	Asks       []OrderBookLevel `json:"asks"`
	Sequence   int64            `json:"sequence"`
	ObservedAt string           `json:"observedAt"`
}

type MarketStreamSnapshot struct {
	Type     string    `json:"type"`
	MarketID string    `json:"marketId"`
	Sequence int64     `json:"sequence"`
	Market   Market    `json:"market"`
	Book     OrderBook `json:"book"`
	Trades   []Trade   `json:"trades"`
}

type RecurringBuyRequest struct {
	Market      string `json:"market"`
	AmountMinor uint64 `json:"amountMinor,string"`
	Cadence     string `json:"cadence"`
}

type RecurringBuy struct {
	ID          string `json:"id"`
	Market      string `json:"market"`
	AmountMinor string `json:"amountMinor"`
	Cadence     string `json:"cadence"`
	Status      string `json:"status"`
	NextRunAt   string `json:"nextRunAt"`
}

type DerivativeRequest struct {
	Market         string `json:"market"`
	Side           string `json:"side"`
	QuantityAtomic uint64 `json:"quantityAtomic,string"`
	Leverage       int    `json:"leverage"`
	InstrumentType string `json:"instrumentType"`
	ExpiryAt       string `json:"expiryAt"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type DerivativePosition struct {
	ID                    string `json:"id"`
	Market                string `json:"market"`
	Side                  string `json:"side"`
	Leverage              int    `json:"leverage"`
	QuantityAtomic        string `json:"quantityAtomic"`
	EntryPriceTicks       string `json:"entryPriceTicks"`
	MarkPriceTicks        string `json:"markPriceTicks"`
	MarginMinor           string `json:"marginMinor"`
	MaintenanceMinor      string `json:"maintenanceMinor"`
	LiquidationPriceTicks string `json:"liquidationPriceTicks"`
	UnrealizedPnlMinor    string `json:"unrealizedPnlMinor"`
	Status                string `json:"status"`
	InstrumentType        string `json:"instrumentType"`
	ExpiryAt              string `json:"expiryAt,omitempty"`
	OpenedAt              string `json:"openedAt"`
}

type LoanRequest struct {
	CollateralAsset  string `json:"collateralAsset"`
	CollateralAtomic uint64 `json:"collateralAtomic,string"`
	PrincipalMinor   uint64 `json:"principalMinor,string"`
	AnnualRateBPS    int    `json:"annualRateBps"`
	IdempotencyKey   string `json:"idempotencyKey"`
}

type MarginLoan struct {
	ID                string `json:"id"`
	CollateralAsset   string `json:"collateralAsset"`
	CollateralAtomic  string `json:"collateralAtomic"`
	PrincipalMinor    string `json:"principalMinor"`
	InterestMinor     string `json:"interestMinor"`
	AnnualRateBPS     int    `json:"annualRateBps"`
	CurrentLTVBPS     int    `json:"currentLtvBps"`
	LiquidationLTVBPS int    `json:"liquidationLtvBps"`
	Status            string `json:"status"`
	OpenedAt          string `json:"openedAt"`
}

type YieldRequest struct {
	Asset          string `json:"asset"`
	Protocol       string `json:"protocol"`
	AmountAtomic   uint64 `json:"amountAtomic,string"`
	AnnualRateBPS  int    `json:"annualRateBps"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type YieldPosition struct {
	ID            string `json:"id"`
	Asset         string `json:"asset"`
	Protocol      string `json:"protocol"`
	AmountAtomic  string `json:"amountAtomic"`
	RewardAtomic  string `json:"rewardAtomic"`
	AnnualRateBPS int    `json:"annualRateBps"`
	Status        string `json:"status"`
	StartedAt     string `json:"startedAt"`
}
