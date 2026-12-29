package domain

type BankAccount struct {
	ID                 string `json:"id"`
	Provider           string `json:"provider"`
	ProviderAccountID  string `json:"providerAccountId"`
	AccountNumberLast4 string `json:"accountNumberLast4"`
	RoutingNumber      string `json:"routingNumber"`
	Currency           string `json:"currency"`
	Status             string `json:"status"`
	ProviderMode       string `json:"providerMode"`
	CreatedAt          string `json:"createdAt"`
}

type BankTransfer struct {
	ID                string `json:"id"`
	BankAccountID     string `json:"bankAccountId"`
	Rail              string `json:"rail"`
	Direction         string `json:"direction"`
	CounterpartyName  string `json:"counterpartyName"`
	AmountMinor       string `json:"amountMinor"`
	Status            string `json:"status"`
	ProviderReference string `json:"providerReference"`
	FailureCode       string `json:"failureCode,omitempty"`
	EarlyAvailable    bool   `json:"earlyAvailable"`
	ProviderMode      string `json:"providerMode"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type BankTransferRequest struct {
	BankAccountID          string `json:"bankAccountId"`
	Rail                   string `json:"rail"`
	Direction              string `json:"direction"`
	CounterpartyName       string `json:"counterpartyName"`
	CounterpartyAccountRef string `json:"counterpartyAccountRef"`
	AmountMinor            uint64 `json:"amountMinor,string"`
	IdempotencyKey         string `json:"idempotencyKey"`
	EarlyAvailable         bool   `json:"earlyAvailable"`
}

type Card struct {
	ID                   string `json:"id"`
	Kind                 string `json:"kind"`
	Network              string `json:"network"`
	Status               string `json:"status"`
	Last4                string `json:"last4"`
	SpendLimitMinor      string `json:"spendLimitMinor"`
	DailyLimitMinor      string `json:"dailyLimitMinor"`
	ATMEnabled           bool   `json:"atmEnabled"`
	OnlineEnabled        bool   `json:"onlineEnabled"`
	InternationalEnabled bool   `json:"internationalEnabled"`
	ProviderReference    string `json:"providerReference"`
	ProviderMode         string `json:"providerMode"`
	CreatedAt            string `json:"createdAt"`
}

type CardRequest struct {
	Kind            string `json:"kind"`
	Network         string `json:"network"`
	SpendLimitMinor uint64 `json:"spendLimitMinor,string"`
	DailyLimitMinor uint64 `json:"dailyLimitMinor,string"`
	IdempotencyKey  string `json:"idempotencyKey"`
}

type CardControls struct {
	Status               string `json:"status"`
	SpendLimitMinor      uint64 `json:"spendLimitMinor,string"`
	DailyLimitMinor      uint64 `json:"dailyLimitMinor,string"`
	ATMEnabled           bool   `json:"atmEnabled"`
	OnlineEnabled        bool   `json:"onlineEnabled"`
	InternationalEnabled bool   `json:"internationalEnabled"`
}

type CardAuthorization struct {
	ID                string `json:"id"`
	CardID            string `json:"cardId"`
	MerchantName      string `json:"merchantName"`
	MerchantCategory  string `json:"merchantCategory"`
	AmountMinor       string `json:"amountMinor"`
	Status            string `json:"status"`
	DeclineReason     string `json:"declineReason,omitempty"`
	ProviderReference string `json:"providerReference"`
	CreatedAt         string `json:"createdAt"`
}

type CardAuthorizationRequest struct {
	MerchantName     string `json:"merchantName"`
	MerchantCategory string `json:"merchantCategory"`
	AmountMinor      uint64 `json:"amountMinor,string"`
	ATM              bool   `json:"atm"`
	Online           bool   `json:"online"`
	International    bool   `json:"international"`
	IdempotencyKey   string `json:"idempotencyKey"`
}

type InvoiceItem struct {
	ID              string `json:"id,omitempty"`
	Description     string `json:"description"`
	Quantity        int    `json:"quantity"`
	UnitAmountMinor uint64 `json:"unitAmountMinor,string"`
	AmountMinor     string `json:"amountMinor"`
}

type Invoice struct {
	ID            string        `json:"id"`
	InvoiceNumber string        `json:"invoiceNumber"`
	CustomerName  string        `json:"customerName"`
	CustomerEmail string        `json:"customerEmail"`
	Currency      string        `json:"currency"`
	SubtotalMinor string        `json:"subtotalMinor"`
	TaxMinor      string        `json:"taxMinor"`
	TotalMinor    string        `json:"totalMinor"`
	Status        string        `json:"status"`
	Recurrence    string        `json:"recurrence"`
	DueAt         string        `json:"dueAt"`
	NextIssueAt   string        `json:"nextIssueAt,omitempty"`
	PublicToken   string        `json:"publicToken"`
	Items         []InvoiceItem `json:"items"`
	CreatedAt     string        `json:"createdAt"`
}

type InvoiceRequest struct {
	CustomerName  string        `json:"customerName"`
	CustomerEmail string        `json:"customerEmail"`
	Items         []InvoiceItem `json:"items"`
	TaxMinor      uint64        `json:"taxMinor,string"`
	Recurrence    string        `json:"recurrence"`
	DueAt         string        `json:"dueAt"`
	Publish       bool          `json:"publish"`
}

type Expense struct {
	ID           string `json:"id"`
	MerchantName string `json:"merchantName"`
	Category     string `json:"category"`
	AmountMinor  string `json:"amountMinor"`
	TaxMinor     string `json:"taxMinor"`
	Currency     string `json:"currency"`
	Notes        string `json:"notes"`
	IncurredAt   string `json:"incurredAt"`
}

type ExpenseRequest struct {
	MerchantName string `json:"merchantName"`
	Category     string `json:"category"`
	AmountMinor  uint64 `json:"amountMinor,string"`
	TaxMinor     uint64 `json:"taxMinor,string"`
	Notes        string `json:"notes"`
	IncurredAt   string `json:"incurredAt"`
}

type ExpenseReport struct {
	TotalMinor string            `json:"totalMinor"`
	TaxMinor   string            `json:"taxMinor"`
	ByCategory map[string]string `json:"byCategory"`
	Items      []Expense         `json:"items"`
}

type MerchantCheckout struct {
	ID                  string `json:"id"`
	Asset               string `json:"asset"`
	Network             string `json:"network"`
	AmountMinor         string `json:"amountMinor"`
	FeeMinor            string `json:"feeMinor"`
	NetMinor            string `json:"netMinor"`
	RefundedAmountMinor string `json:"refundedAmountMinor"`
	DepositAddress      string `json:"depositAddress"`
	Status              string `json:"status"`
	ProviderReference   string `json:"providerReference"`
	ExpiresAt           string `json:"expiresAt"`
	CreatedAt           string `json:"createdAt"`
}

type CheckoutRequest struct {
	Asset          string `json:"asset"`
	Network        string `json:"network"`
	AmountMinor    uint64 `json:"amountMinor,string"`
	DepositAddress string `json:"depositAddress"`
}

type MerchantRefund struct {
	ID                  string `json:"id"`
	CheckoutID          string `json:"checkoutId"`
	AmountMinor         string `json:"amountMinor"`
	FeeRebateMinor      string `json:"feeRebateMinor"`
	NetMinor            string `json:"netMinor"`
	Reason              string `json:"reason"`
	Status              string `json:"status"`
	Provider            string `json:"provider"`
	ProviderMode        string `json:"providerMode"`
	ProviderReference   string `json:"providerReference"`
	SettlementReference string `json:"settlementReference"`
	CreatedAt           string `json:"createdAt"`
}

type RefundRequest struct {
	CheckoutID     string `json:"checkoutId"`
	AmountMinor    uint64 `json:"amountMinor,string"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type CardDispute struct {
	ID                string `json:"id"`
	AuthorizationID   string `json:"authorizationId"`
	AmountMinor       string `json:"amountMinor"`
	Reason            string `json:"reason"`
	Status            string `json:"status"`
	ProvisionalCredit bool   `json:"provisionalCredit"`
	CreatedAt         string `json:"createdAt"`
	ResolvedAt        string `json:"resolvedAt,omitempty"`
}

type DisputeRequest struct {
	AuthorizationID   string `json:"authorizationId"`
	AmountMinor       uint64 `json:"amountMinor,string"`
	Reason            string `json:"reason"`
	ProvisionalCredit bool   `json:"provisionalCredit"`
	IdempotencyKey    string `json:"idempotencyKey"`
}

type PayoutRequest struct {
	BankAccountID          string `json:"bankAccountId"`
	Rail                   string `json:"rail"`
	CounterpartyName       string `json:"counterpartyName"`
	CounterpartyAccountRef string `json:"counterpartyAccountRef"`
	AmountMinor            uint64 `json:"amountMinor,string"`
	IdempotencyKey         string `json:"idempotencyKey"`
}

type Branch struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Latitude  string `json:"latitude"`
	Longitude string `json:"longitude"`
	Status    string `json:"status"`
}

type OTCOrder struct {
	ID                 string `json:"id"`
	BranchID           string `json:"branchId"`
	UserID             string `json:"userId"`
	Side               string `json:"side"`
	Asset              string `json:"asset"`
	Network            string `json:"network"`
	CashAmountMinor    string `json:"cashAmountMinor"`
	PayoutAtomic       string `json:"payoutAtomic"`
	DestinationAddress string `json:"destinationAddress"`
	Status             string `json:"status"`
	ProviderReference  string `json:"providerReference"`
	ProviderMode       string `json:"providerMode"`
	CreatedAt          string `json:"createdAt"`
}

type OTCRequest struct {
	BranchID           string `json:"branchId"`
	CustomerUserID     string `json:"customerUserId"`
	Side               string `json:"side"`
	Asset              string `json:"asset"`
	Network            string `json:"network"`
	CashAmountMinor    uint64 `json:"cashAmountMinor,string"`
	DestinationAddress string `json:"destinationAddress"`
	IdempotencyKey     string `json:"idempotencyKey"`
}

type ComplianceCase struct {
	ID              string `json:"id"`
	UserID          string `json:"userId,omitempty"`
	Kind            string `json:"kind"`
	Status          string `json:"status"`
	Severity        string `json:"severity"`
	DueAt           string `json:"dueAt"`
	AssigneeID      string `json:"assigneeId,omitempty"`
	DecisionReason  string `json:"decisionReason,omitempty"`
	FilingReference string `json:"filingReference,omitempty"`
	Payload         any    `json:"payload"`
	Version         int    `json:"version"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

type CaseRequest struct {
	UserID   string         `json:"userId"`
	Kind     string         `json:"kind"`
	Severity string         `json:"severity"`
	Payload  map[string]any `json:"payload"`
}

type CaseReviewRequest struct {
	Status          string `json:"status"`
	DecisionReason  string `json:"decisionReason"`
	FilingReference string `json:"filingReference"`
	Version         int    `json:"version"`
}

type WalletBroadcast struct {
	ID                    string         `json:"id"`
	WalletID              string         `json:"walletId"`
	PayloadHash           string         `json:"payloadHash"`
	TransactionHash       string         `json:"transactionHash,omitempty"`
	Status                string         `json:"status"`
	Confirmations         int            `json:"confirmations"`
	ProviderReference     string         `json:"providerReference"`
	FailureReason         string         `json:"failureReason,omitempty"`
	RequiredConfirmations int            `json:"requiredConfirmations"`
	NetworkFeeAtomic      string         `json:"networkFeeAtomic"`
	Nonce                 string         `json:"nonce"`
	ResourceBudget        map[string]any `json:"resourceBudget"`
	ReplacementHash       string         `json:"replacementHash,omitempty"`
	ProviderObservedAt    string         `json:"providerObservedAt,omitempty"`
	Version               int            `json:"version"`
	CreatedAt             string         `json:"createdAt"`
}

type BroadcastRequest struct {
	WalletID         string         `json:"walletId"`
	SignedPayload    string         `json:"signedPayload"`
	NetworkFeeAtomic uint64         `json:"networkFeeAtomic,string"`
	Nonce            uint64         `json:"nonce,string"`
	ResourceBudget   map[string]any `json:"resourceBudget"`
}

type WalletBroadcastEvent struct {
	ID              int64          `json:"id"`
	FromStatus      string         `json:"fromStatus,omitempty"`
	ToStatus        string         `json:"toStatus"`
	Confirmations   int            `json:"confirmations"`
	TransactionHash string         `json:"transactionHash,omitempty"`
	Detail          map[string]any `json:"detail"`
	CreatedAt       string         `json:"createdAt"`
}

type ReconciliationRun struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	Cadence       string `json:"cadence"`
	ExpectedMinor string `json:"expectedMinor"`
	ObservedMinor string `json:"observedMinor"`
	VarianceMinor string `json:"varianceMinor"`
	Status        string `json:"status"`
	Severity      string `json:"severity,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

type ReconciliationBreak struct {
	ID            string `json:"id"`
	RunID         string `json:"runId"`
	Provider      string `json:"provider"`
	ExpectedMinor string `json:"expectedMinor"`
	ObservedMinor string `json:"observedMinor"`
	VarianceMinor string `json:"varianceMinor"`
	Status        string `json:"status"`
	Severity      string `json:"severity"`
	Rail          string `json:"rail,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

type ReconciliationRequest struct {
	Provider      string `json:"provider"`
	Rail          string `json:"rail"`
	ObservedMinor uint64 `json:"observedMinor,string"`
	Cadence       string `json:"cadence"`
}

type Notification struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	ReadAt    string `json:"readAt,omitempty"`
	CreatedAt string `json:"createdAt"`
}

type MojaloopTransferRequest struct {
	PayeeFSPID     string `json:"payeeFspId"`
	PayeePartyID   string `json:"payeePartyId"`
	AmountMinor    uint64 `json:"amountMinor,string"`
	Currency       string `json:"currency"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type MojaloopTransfer struct {
	ID                string `json:"id"`
	PayeeFSPID        string `json:"payeeFspId"`
	PayeePartyID      string `json:"payeePartyId"`
	AmountMinor       string `json:"amountMinor"`
	Currency          string `json:"currency"`
	State             string `json:"state"`
	ProviderReference string `json:"providerReference"`
	ProviderMode      string `json:"providerMode"`
	FailureCode       string `json:"failureCode,omitempty"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type MojaloopCallback struct {
	EventID       string `json:"eventId"`
	TransferID    string `json:"transferId"`
	TransferState string `json:"transferState"`
	ErrorCode     string `json:"errorCode,omitempty"`
}
