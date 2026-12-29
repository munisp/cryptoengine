import type {
  ActivityItem,
  AuthSession,
  Conversion,
  Dashboard,
  Quote,
  User,
  Wallet,
  WhatsAppSimulationResult,
} from "@anytime/contracts";
import type * as C from "@anytime/contracts";

const API_BASE = (process.env.EXPO_PUBLIC_API_URL ?? "http://127.0.0.1:4000").replace(/\/$/, "");

export class ApiError extends Error {
  constructor(message: string, public readonly status: number, public readonly code: string) {
    super(message);
  }
}

async function request<T>(path: string, token?: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Content-Type", "application/json");
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const response = await fetch(`${API_BASE}${path}`, { ...init, headers });
  const payload = await response.json() as T & { error?: { code: string; message: string } };
  if (!response.ok) throw new ApiError(payload.error?.message ?? `Request failed (${response.status})`, response.status, payload.error?.code ?? "request_failed");
  return payload;
}

const mutation = (body: unknown): RequestInit => ({ method: "POST", body: JSON.stringify(body) });

export interface BankTransferRequest {
  bankAccountId: string;
  rail: "ach" | "wire" | "rtp";
  direction: "push" | "pull";
  counterpartyName: string;
  counterpartyAccountRef: string;
  amountMinor: string;
  idempotencyKey: string;
  earlyAvailable: boolean;
}
export interface CardRequest { kind: "virtual" | "physical"; network: "mastercard" | "visa"; spendLimitMinor: string; dailyLimitMinor: string; idempotencyKey: string }
export interface CardAuthorizationRequest { merchantName: string; merchantCategory: string; amountMinor: string; atm: boolean; online: boolean; international: boolean; idempotencyKey: string }
export interface InvoiceRequest { customerName: string; customerEmail: string; items: Array<{ description: string; quantity: number; unitAmountMinor: string; amountMinor: string }>; taxMinor: string; recurrence: "none" | "weekly" | "monthly" | "yearly"; dueAt: string; publish: boolean }
export interface ExpenseRequest { merchantName: string; category: string; amountMinor: string; taxMinor: string; notes: string; incurredAt: string }
export interface CheckoutRequest { asset: "USDC" | "USDT"; network: "ethereum" | "solana" | "tron"; amountMinor: string; depositAddress: string }
export interface MojaloopTransferRequest { payeeFspId: string; payeePartyId: string; amountMinor: string; currency: "USD"; idempotencyKey: string }

export const api = {
  demoLogin: () => request<AuthSession>("/v1/auth/demo", undefined, mutation({})),
  me: (token: string) => request<User>("/v1/me", token),
  dashboard: (token: string) => request<Dashboard>("/v1/dashboard", token),
  activity: (token: string) => request<{ items: ActivityItem[] }>("/v1/activity", token),
  createQuote: (token: string, input: { asset: string; network: string; fundingAmountMinor: string }) => request<Quote>("/v1/quotes", token, mutation(input)),
  convert: (token: string, input: { quoteId: string; destinationAddress: string; idempotencyKey: string }) => request<Conversion>("/v1/conversions", token, { ...mutation(input), headers: { "X-Client-Platform": "mobile" } }),
  wallets: (token: string) => request<{ items: Wallet[] }>("/v1/wallets", token),
  createWallet: (token: string, input: C.WalletInput) => request<Wallet>("/v1/wallets", token, mutation(input)),
  linkCode: (token: string) => request<{ code: string; expiresAt: string }>("/v1/channels/whatsapp/link-code", token, mutation({})),
  whatsAppStatus: (token: string) => request<{ liveConfigured: boolean; environment: string; webhookPath: string; graphVersion: string }>("/v1/channels/whatsapp/status", token),
  simulateWhatsApp: (token: string, input: { phoneNumber: string; message: string }) => request<WhatsAppSimulationResult>("/v1/channels/whatsapp/simulate", token, mutation(input)),
  bankAccounts: (token: string) => request<{ items: C.BankAccount[] }>("/v1/bank/accounts", token),
  openBankAccount: (token: string) => request<C.BankAccount>("/v1/bank/accounts", token, mutation({})),
  bankTransfers: (token: string) => request<{ items: C.BankTransfer[] }>("/v1/bank/transfers", token),
  createBankTransfer: (token: string, input: BankTransferRequest) => request<C.BankTransfer>("/v1/bank/transfers", token, mutation(input)),
  payouts: (token: string) => request<{ items: C.BankTransfer[] }>("/v1/payouts", token),
  createPayout: (token: string, input: Record<string, unknown>) => request<C.BankTransfer>("/v1/payouts", token, mutation(input)),
  sandboxBankResult: (token: string, id: string, outcome: "settled" | "returned") => request<C.BankTransfer>(`/v1/bank/transfers/${id}/sandbox-result`, token, mutation({ outcome })),
  mojaloopTransfers: (token: string) => request<{ items: C.MojaloopTransfer[] }>("/v1/mojaloop/transfers", token),
  createMojaloopTransfer: (token: string, input: MojaloopTransferRequest) => request<C.MojaloopTransfer>(`/v1/mojaloop/transfers`, token, mutation(input)),
  cards: (token: string) => request<{ items: C.Card[] }>("/v1/cards", token),
  issueCard: (token: string, input: CardRequest) => request<C.Card>("/v1/cards", token, mutation(input)),
  updateCardControls: (token: string, id: string, input: C.CardControls) => request<C.Card>(`/v1/cards/${id}/controls`, token, { method: "PATCH", body: JSON.stringify(input) }),
  cardAuthorizations: (token: string) => request<{ items: C.CardAuthorization[] }>("/v1/card-authorizations", token),
  authorizeCard: (token: string, id: string, input: CardAuthorizationRequest) => request<C.CardAuthorization>(`/v1/cards/${id}/authorizations`, token, mutation(input)),
  finalizeCardAuthorization: (token: string, id: string, outcome: string) => request<{ completed: boolean }>(`/v1/ops/cards/authorizations/${id}/finalize`, token, { ...mutation({ outcome }), headers: { "X-Step-Up-Verified": "true" } }),
  cardDisputes: (token: string) => request<{ items: C.CardDispute[] }>("/v1/card-disputes", token),
  createCardDispute: (token: string, input: Record<string, unknown>) => request<C.CardDispute>("/v1/card-disputes", token, mutation(input)),
  resolveCardDispute: (token: string, id: string, outcome: "won" | "lost" | "withdrawn") => request<C.CardDispute>(`/v1/ops/cards/disputes/${id}/resolve`, token, { ...mutation({ outcome }), headers: { "X-Step-Up-Verified": "true" } }),
  invoices: (token: string) => request<{ items: C.Invoice[] }>("/v1/invoices", token),
  createInvoice: (token: string, input: InvoiceRequest) => request<C.Invoice>("/v1/invoices", token, mutation(input)),
  payInvoice: (token: string, id: string) => request<C.Invoice>(`/v1/invoices/${id}/sandbox-pay`, token, mutation({})),
  expenses: (token: string) => request<C.ExpenseReport>("/v1/expenses/report", token),
  createExpense: (token: string, input: ExpenseRequest) => request<C.Expense>("/v1/expenses", token, mutation(input)),
  checkouts: (token: string) => request<{ items: C.MerchantCheckout[] }>("/v1/checkouts", token),
  createCheckout: (token: string, input: CheckoutRequest) => request<C.MerchantCheckout>("/v1/checkouts", token, mutation(input)),
  settleCheckout: (token: string, id: string) => request<C.MerchantCheckout>(`/v1/checkouts/${id}/sandbox-settle`, token, mutation({})),
  refunds: (token: string) => request<{ items: C.MerchantRefund[] }>("/v1/refunds", token),
  createRefund: (token: string, input: Record<string, unknown>) => request<C.MerchantRefund>("/v1/refunds", token, mutation(input)),
  notifications: (token: string) => request<{ items: C.Notification[] }>("/v1/notifications", token),
  readNotification: (token: string, id: string) => request<{ read: boolean }>(`/v1/notifications/${id}/read`, token, mutation({})),
  walletBroadcasts: (token: string) => request<{ items: C.WalletBroadcast[] }>("/v1/wallet-broadcasts", token),
  broadcastSigned: (token: string, input: C.BroadcastInput) => request<C.WalletBroadcast>("/v1/wallet-broadcasts", token, mutation(input)),
  refreshBroadcast: (token: string, id: string) => request<C.WalletBroadcast>(`/v1/wallet-broadcasts/${id}/refresh`, token, mutation({})),
  retryBroadcast: (token: string, id: string) => request<C.WalletBroadcast>(`/v1/wallet-broadcasts/${id}/retry`, token, mutation({})),
  reconcileBroadcasts: (token: string) => request<C.WalletReconciliationSummary>("/v1/wallet-broadcasts/reconcile", token, mutation({})),
  broadcastEvents: (token: string, id: string) => request<{ items: C.WalletBroadcastEvent[] }>(`/v1/wallet-broadcasts/${id}/events`, token),
  markets: (token: string) => request<{ items: C.Market[] }>("/v1/exchange/markets", token),
  orderBook: (token: string, market: string) => request<C.OrderBook>(`/v1/exchange/markets/${encodeURIComponent(market)}/book`, token),
  directSnapshot: (market: string) => request<C.MarketStreamSnapshot>(`/v1/exchange/direct/${encodeURIComponent(market)}/snapshot`),
  exchangeOrders: (token: string) => request<{ items: C.ExchangeOrder[] }>("/v1/exchange/orders", token),
  placeExchangeOrder: (token: string, input: C.OrderRequest) => request<C.ExchangeOrder>("/v1/exchange/orders", token, mutation(input)),
  cancelExchangeOrder: (token: string, id: string) => request<C.ExchangeOrder>(`/v1/exchange/orders/${id}/cancel`, token, mutation({})),
  exchangeTrades: (token: string, market = "") => request<{ items: C.Trade[] }>(`/v1/exchange/trades${market ? `?market=${encodeURIComponent(market)}` : ""}`, token),
  recurringBuys: (token: string) => request<{ items: C.RecurringBuy[] }>("/v1/exchange/recurring", token),
  createRecurringBuy: (token: string, input: { market: string; amountMinor: string; cadence: string }) => request<C.RecurringBuy>("/v1/exchange/recurring", token, mutation(input)),
  updateRecurringBuy: (token: string, id: string, action: "pause" | "resume" | "cancel") => request<{ updated: boolean }>(`/v1/exchange/recurring/${id}`, token, { method: "PATCH", body: JSON.stringify({ action }) }),
  derivativePositions: (token: string) => request<{ items: C.DerivativePosition[] }>("/v1/derivatives/positions", token),
  openDerivative: (token: string, input: C.DerivativeRequest) => request<C.DerivativePosition>("/v1/derivatives/positions", token, { ...mutation(input), headers: { "X-Step-Up-Verified": "true" } }),
  closeDerivative: (token: string, id: string) => request<C.DerivativePosition>(`/v1/derivatives/positions/${id}/close`, token, { ...mutation({}), headers: { "X-Step-Up-Verified": "true" } }),
  portfolioMargin: (token: string) => request<C.PortfolioMarginSnapshot>("/v1/portfolio-margin", token),
  configurePortfolioMargin: (token: string, enabled: boolean) => request<C.PortfolioMarginSnapshot>("/v1/portfolio-margin", token, { method: "PUT", body: JSON.stringify({ enabled }), headers: { "X-Step-Up-Verified": "true" } }),
  optionPositions: (token: string) => request<{ items: C.OptionPosition[] }>("/v1/options/positions", token),
  openOption: (token: string, input: C.OptionRequest) => request<C.OptionPosition>("/v1/options/positions", token, { ...mutation(input), headers: { "X-Step-Up-Verified": "true" } }),
  rfqs: (token: string) => request<{ items: C.InstitutionalRFQ[] }>("/v1/exchange/rfqs", token),
  createRFQ: (token: string, input: C.RFQRequest) => request<C.InstitutionalRFQ>("/v1/exchange/rfqs", token, { ...mutation(input), headers: { "X-Step-Up-Verified": "true" } }),
  acceptRFQ: (token: string, id: string) => request<C.InstitutionalRFQ>(`/v1/exchange/rfqs/${id}/accept`, token, { ...mutation({}), headers: { "X-Step-Up-Verified": "true" } }),
  marginLoans: (token: string) => request<{ items: C.MarginLoan[] }>("/v1/lending/loans", token),
  openLoan: (token: string, input: { collateralAsset: string; collateralAtomic: string; principalMinor: string; annualRateBps: number; idempotencyKey: string }) => request<C.MarginLoan>("/v1/lending/loans", token, { ...mutation(input), headers: { "X-Step-Up-Verified": "true" } }),
  repayLoan: (token: string, id: string) => request<C.MarginLoan>(`/v1/lending/loans/${id}/repay`, token, { ...mutation({}), headers: { "X-Step-Up-Verified": "true" } }),
  yieldPositions: (token: string) => request<{ items: C.YieldPosition[] }>("/v1/yield/positions", token),
  stakeYield: (token: string, input: { asset: string; protocol: string; amountAtomic: string; annualRateBps: number; idempotencyKey: string }) => request<C.YieldPosition>("/v1/yield/positions", token, { ...mutation(input), headers: { "X-Step-Up-Verified": "true" } }),
  unstakeYield: (token: string, id: string) => request<C.YieldPosition>(`/v1/yield/positions/${id}/unstake`, token, { ...mutation({}), headers: { "X-Step-Up-Verified": "true" } }),
  startScreening: (token: string) => request<C.ComplianceCase>("/v1/kyc/screening", token, mutation({})),
  accountingExport: async (token: string) => {
    const response = await fetch(`${API_BASE}/v1/accounting/export`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok) throw new ApiError("Accounting export failed", response.status, "export_failed");
    return response.text();
  },
  privacyExport: async (token: string) => {
    const response = await fetch(`${API_BASE}/v1/privacy/export`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok) throw new ApiError("Privacy export failed", response.status, "export_failed");
    return response.text();
  },
};
