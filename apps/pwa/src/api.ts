import type {
  AuthSession,
  Conversion,
  Dashboard,
  Quote,
  User,
  Wallet,
  WhatsAppSimulationResult
} from "@anytime/contracts";
import type * as C from "@anytime/contracts";

const API_BASE = (import.meta.env.VITE_API_URL as string | undefined)?.replace(/\/$/, "") ?? "";

export class ApiError extends Error {
  constructor(
    message: string,
    public readonly status: number,
    public readonly code: string
  ) {
    super(message);
  }
}

function exchangeStreamURL(market: string, ticket: string): string {
  const url = new URL(`${API_BASE}/v1/exchange/ws`, window.location.origin);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  url.searchParams.set("market", market);
  url.searchParams.set("ticket", ticket);
  return url.toString();
}

async function request<T>(path: string, token?: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Content-Type", "application/json");
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const response = await fetch(`${API_BASE}${path}`, { ...init, headers });
  const payload = (await response.json()) as T & { error?: { code: string; message: string } };
  if (!response.ok) {
    throw new ApiError(payload.error?.message ?? "Request failed", response.status, payload.error?.code ?? "request_failed");
  }
  return payload;
}

export const api = {
  demoLogin: () => request<AuthSession>("/v1/auth/demo", undefined, { method: "POST", body: "{}" }),
  beginPasskeyLogin: (email: string) => request<{ challengeId: string; userId: string; options: unknown }>("/v1/auth/passkeys/login/begin", undefined, { method: "POST", body: JSON.stringify({ email }) }),
  finishPasskeyLogin: (input: { challengeId: string; userId: string; credential: unknown }) => request<AuthSession>("/v1/auth/passkeys/login/finish", undefined, { method: "POST", body: JSON.stringify(input) }),
  passkeys: (token: string) => request<{ items: Array<{ id: string; credentialId: string; name: string; createdAt: string; lastUsedAt?: string }> }>("/v1/auth/passkeys", token),
  beginPasskeyRegistration: (token: string) => request<{ challengeId: string; options: unknown }>("/v1/auth/passkeys/register/begin", token, { method: "POST", body: "{}" }),
  finishPasskeyRegistration: (token: string, input: { challengeId: string; name: string; credential: unknown }) => request<unknown>("/v1/auth/passkeys/register/finish", token, { method: "POST", body: JSON.stringify(input) }),
  revokePasskey: (token: string, id: string) => request<{ revoked: boolean }>(`/v1/auth/passkeys/${id}`, token, { method: "DELETE", headers: { "X-Step-Up-Verified": "true" } }),
  me: (token: string) => request<User>("/v1/me", token),
  dashboard: (token: string) => request<Dashboard>("/v1/dashboard", token),
  activity: (token: string) => request<{ items: import("@anytime/contracts").ActivityItem[] }>("/v1/activity", token),
  createQuote: (token: string, input: { asset: string; network: string; fundingAmountMinor: string }) =>
    request<Quote>("/v1/quotes", token, { method: "POST", body: JSON.stringify(input) }),
  convert: (token: string, input: { quoteId: string; destinationAddress: string; idempotencyKey: string }) =>
    request<Conversion>("/v1/conversions", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Client-Platform": "pwa" } }),
  wallets: (token: string) => request<{ items: Wallet[] }>("/v1/wallets", token),
  createWallet: (token: string, input: { label: string; asset: string; network: string; address: string }) =>
    request<Wallet>("/v1/wallets", token, { method: "POST", body: JSON.stringify(input) }),
  linkCode: (token: string) => request<{ code: string; expiresAt: string }>("/v1/channels/whatsapp/link-code", token, { method: "POST", body: "{}" }),
  whatsAppStatus: (token: string) => request<{ liveConfigured: boolean; environment: string; webhookPath: string; graphVersion: string }>("/v1/channels/whatsapp/status", token),
  simulateWhatsApp: (token: string, input: { phoneNumber: string; message: string }) =>
    request<WhatsAppSimulationResult>("/v1/channels/whatsapp/simulate", token, { method: "POST", body: JSON.stringify(input) }),
  bankAccounts: (token: string) => request<{ items: C.BankAccount[] }>("/v1/bank/accounts", token),
  openBankAccount: (token: string) => request<C.BankAccount>("/v1/bank/accounts", token, { method: "POST", body: "{}" }),
  bankTransfers: (token: string) => request<{ items: C.BankTransfer[] }>("/v1/bank/transfers", token),
  createBankTransfer: (token: string, input: Record<string, unknown>) => request<C.BankTransfer>("/v1/bank/transfers", token, { method: "POST", body: JSON.stringify(input) }),
  payouts: (token: string) => request<{ items: C.BankTransfer[] }>("/v1/payouts", token),
  createPayout: (token: string, input: Record<string, unknown>) => request<C.BankTransfer>("/v1/payouts", token, { method: "POST", body: JSON.stringify(input) }),
  sandboxBankResult: (token: string, id: string, outcome: string) => request<C.BankTransfer>(`/v1/bank/transfers/${id}/sandbox-result`, token, { method: "POST", body: JSON.stringify({ outcome }) }),
  mojaloopTransfers: (token: string) => request<{ items: C.MojaloopTransfer[] }>("/v1/mojaloop/transfers", token),
  createMojaloopTransfer: (token: string, input: Record<string, unknown>) => request<C.MojaloopTransfer>("/v1/mojaloop/transfers", token, { method: "POST", body: JSON.stringify(input) }),
  cards: (token: string) => request<{ items: C.Card[] }>("/v1/cards", token),
  issueCard: (token: string, input: Record<string, unknown>) => request<C.Card>("/v1/cards", token, { method: "POST", body: JSON.stringify(input) }),
  updateCardControls: (token: string, id: string, input: Record<string, unknown>) => request<C.Card>(`/v1/cards/${id}/controls`, token, { method: "PATCH", body: JSON.stringify(input) }),
  cardAuthorizations: (token: string) => request<{ items: C.CardAuthorization[] }>("/v1/card-authorizations", token),
  authorizeCard: (token: string, id: string, input: Record<string, unknown>) => request<C.CardAuthorization>(`/v1/cards/${id}/authorizations`, token, { method: "POST", body: JSON.stringify(input) }),
  finalizeCardAuthorization: (token: string, id: string, outcome: string) => request<{ completed: boolean }>(`/v1/ops/cards/authorizations/${id}/finalize`, token, { method: "POST", body: JSON.stringify({ outcome }), headers: { "X-Step-Up-Verified": "true" } }),
  cardDisputes: (token: string) => request<{ items: C.CardDispute[] }>("/v1/card-disputes", token),
  createCardDispute: (token: string, input: Record<string, unknown>) => request<C.CardDispute>("/v1/card-disputes", token, { method: "POST", body: JSON.stringify(input) }),
  resolveCardDispute: (token: string, id: string, outcome: "won" | "lost" | "withdrawn") => request<C.CardDispute>(`/v1/ops/cards/disputes/${id}/resolve`, token, { method: "POST", body: JSON.stringify({ outcome }), headers: { "X-Step-Up-Verified": "true" } }),
  publicInvoice: (publicToken: string) => request<C.Invoice>(`/v1/public/invoices/${publicToken}`),
  invoices: (token: string) => request<{ items: C.Invoice[] }>("/v1/invoices", token),
  createInvoice: (token: string, input: Record<string, unknown>) => request<C.Invoice>("/v1/invoices", token, { method: "POST", body: JSON.stringify(input) }),
  payInvoice: (token: string, id: string) => request<C.Invoice>(`/v1/invoices/${id}/sandbox-pay`, token, { method: "POST", body: "{}" }),
  expenses: (token: string) => request<C.ExpenseReport>("/v1/expenses/report", token),
  createExpense: (token: string, input: Record<string, unknown>) => request<C.Expense>("/v1/expenses", token, { method: "POST", body: JSON.stringify(input) }),
  checkouts: (token: string) => request<{ items: C.MerchantCheckout[] }>("/v1/checkouts", token),
  createCheckout: (token: string, input: Record<string, unknown>) => request<C.MerchantCheckout>("/v1/checkouts", token, { method: "POST", body: JSON.stringify(input) }),
  settleCheckout: (token: string, id: string) => request<C.MerchantCheckout>(`/v1/checkouts/${id}/sandbox-settle`, token, { method: "POST", body: "{}" }),
  refunds: (token: string) => request<{ items: C.MerchantRefund[] }>("/v1/refunds", token),
  createRefund: (token: string, input: Record<string, unknown>) => request<C.MerchantRefund>("/v1/refunds", token, { method: "POST", body: JSON.stringify(input) }),
  branches: (token: string) => request<{ items: C.Branch[] }>("/v1/branches", token),
  branchOrders: (token: string) => request<{ items: C.OTCOrder[] }>("/v1/ops/branch/orders", token),
  createBranchOrder: (token: string, input: Record<string, unknown>) => request<C.OTCOrder>("/v1/ops/branch/orders", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  complianceCases: (token: string) => request<{ items: C.ComplianceCase[] }>("/v1/ops/compliance/cases", token),
  createComplianceCase: (token: string, input: Record<string, unknown>) => request<C.ComplianceCase>("/v1/ops/compliance/cases", token, { method: "POST", body: JSON.stringify(input) }),
  reviewComplianceCase: (token: string, id: string, input: Record<string, unknown>) => request<C.ComplianceCase>(`/v1/ops/compliance/cases/${id}`, token, { method: "PATCH", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  reconciliationRuns: (token: string) => request<{ items: C.ReconciliationRun[]; expectedMinor: string }>("/v1/ops/reconciliation/runs", token),
  runReconciliation: (token: string, input: Record<string, unknown>) => request<C.ReconciliationRun>("/v1/ops/reconciliation/runs", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  reconciliationBreaks: (token: string) => request<{ items: C.ReconciliationBreak[] }>("/v1/ops/reconciliation/breaks", token),
  resolveReconciliationBreak: (token: string, id: string, reason: string) => request<{ resolved: boolean }>(`/v1/ops/reconciliation/breaks/${id}/resolve`, token, { method: "POST", body: JSON.stringify({ reason }), headers: { "X-Step-Up-Verified": "true" } }),
  notifications: (token: string) => request<{ items: C.Notification[] }>("/v1/notifications", token),
  readNotification: (token: string, id: string) => request<{ read: boolean }>(`/v1/notifications/${id}/read`, token, { method: "POST", body: "{}" }),
  featureFlags: (token: string) => request<{ items: C.FeatureFlag[] }>("/v1/ops/feature-flags", token),
  updateFeatureFlag: (token: string, key: string, enabled: boolean) => request<{ updated: boolean }>(`/v1/ops/feature-flags/${key}`, token, { method: "PATCH", body: JSON.stringify({ enabled }), headers: { "X-Step-Up-Verified": "true" } }),
  auditRecords: (token: string) => request<{ items: C.AuditRecord[] }>("/v1/ops/audit", token),
  walletBroadcasts: (token: string) => request<{ items: C.WalletBroadcast[] }>("/v1/wallet-broadcasts", token),
  broadcastSigned: (token: string, input: C.BroadcastInput) => request<C.WalletBroadcast>("/v1/wallet-broadcasts", token, { method: "POST", body: JSON.stringify(input) }),
  refreshBroadcast: (token: string, id: string) => request<C.WalletBroadcast>(`/v1/wallet-broadcasts/${id}/refresh`, token, { method: "POST", body: "{}" }),
  retryBroadcast: (token: string, id: string) => request<C.WalletBroadcast>(`/v1/wallet-broadcasts/${id}/retry`, token, { method: "POST", body: "{}" }),
  reconcileBroadcasts: (token: string) => request<C.WalletReconciliationSummary>("/v1/wallet-broadcasts/reconcile", token, { method: "POST", body: "{}" }),
  broadcastEvents: (token: string, id: string) => request<{ items: C.WalletBroadcastEvent[] }>(`/v1/wallet-broadcasts/${id}/events`, token),
  markets: (token: string) => request<{ items: C.Market[] }>("/v1/exchange/markets", token),
  orderBook: (token: string, market: string) => request<C.OrderBook>(`/v1/exchange/markets/${encodeURIComponent(market)}/book`, token),
  exchangeStreamTicket: (token: string, market: string) => request<{ ticket: string; expiresAt: string }>("/v1/exchange/stream-tickets", token, { method: "POST", body: JSON.stringify({ market }) }),
  directSnapshot: (market: string) => request<C.MarketStreamSnapshot>(`/v1/exchange/direct/${encodeURIComponent(market)}/snapshot`),
  exchangeStreamURL,
  exchangeOrders: (token: string) => request<{ items: C.ExchangeOrder[] }>("/v1/exchange/orders", token),
  placeExchangeOrder: (token: string, input: C.OrderRequest) => request<C.ExchangeOrder>("/v1/exchange/orders", token, { method: "POST", body: JSON.stringify(input) }),
  cancelExchangeOrder: (token: string, id: string) => request<C.ExchangeOrder>(`/v1/exchange/orders/${id}/cancel`, token, { method: "POST", body: "{}" }),
  exchangeTrades: (token: string, market = "") => request<{ items: C.Trade[] }>(`/v1/exchange/trades${market ? `?market=${encodeURIComponent(market)}` : ""}`, token),
  recurringBuys: (token: string) => request<{ items: C.RecurringBuy[] }>("/v1/exchange/recurring", token),
  createRecurringBuy: (token: string, input: { market: string; amountMinor: string; cadence: string }) => request<C.RecurringBuy>("/v1/exchange/recurring", token, { method: "POST", body: JSON.stringify(input) }),
  updateRecurringBuy: (token: string, id: string, action: "pause" | "resume" | "cancel") => request<{ updated: boolean }>(`/v1/exchange/recurring/${id}`, token, { method: "PATCH", body: JSON.stringify({ action }) }),
  derivativePositions: (token: string) => request<{ items: C.DerivativePosition[] }>("/v1/derivatives/positions", token),
  openDerivative: (token: string, input: C.DerivativeRequest) => request<C.DerivativePosition>("/v1/derivatives/positions", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  closeDerivative: (token: string, id: string) => request<C.DerivativePosition>(`/v1/derivatives/positions/${id}/close`, token, { method: "POST", body: "{}", headers: { "X-Step-Up-Verified": "true" } }),
  portfolioMargin: (token: string) => request<C.PortfolioMarginSnapshot>("/v1/portfolio-margin", token),
  configurePortfolioMargin: (token: string, enabled: boolean) => request<C.PortfolioMarginSnapshot>("/v1/portfolio-margin", token, { method: "PUT", body: JSON.stringify({ enabled }), headers: { "X-Step-Up-Verified": "true" } }),
  optionPositions: (token: string) => request<{ items: C.OptionPosition[] }>("/v1/options/positions", token),
  openOption: (token: string, input: C.OptionRequest) => request<C.OptionPosition>("/v1/options/positions", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  rfqs: (token: string) => request<{ items: C.InstitutionalRFQ[] }>("/v1/exchange/rfqs", token),
  createRFQ: (token: string, input: C.RFQRequest) => request<C.InstitutionalRFQ>("/v1/exchange/rfqs", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  acceptRFQ: (token: string, id: string) => request<C.InstitutionalRFQ>(`/v1/exchange/rfqs/${id}/accept`, token, { method: "POST", body: "{}", headers: { "X-Step-Up-Verified": "true" } }),
  marginLoans: (token: string) => request<{ items: C.MarginLoan[] }>("/v1/lending/loans", token),
  openLoan: (token: string, input: { collateralAsset: string; collateralAtomic: string; principalMinor: string; annualRateBps: number; idempotencyKey: string }) => request<C.MarginLoan>("/v1/lending/loans", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  repayLoan: (token: string, id: string) => request<C.MarginLoan>(`/v1/lending/loans/${id}/repay`, token, { method: "POST", body: "{}", headers: { "X-Step-Up-Verified": "true" } }),
  yieldPositions: (token: string) => request<{ items: C.YieldPosition[] }>("/v1/yield/positions", token),
  stakeYield: (token: string, input: { asset: string; protocol: string; amountAtomic: string; annualRateBps: number; idempotencyKey: string }) => request<C.YieldPosition>("/v1/yield/positions", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Step-Up-Verified": "true" } }),
  unstakeYield: (token: string, id: string) => request<C.YieldPosition>(`/v1/yield/positions/${id}/unstake`, token, { method: "POST", body: "{}", headers: { "X-Step-Up-Verified": "true" } }),
  startScreening: (token: string) => request<C.ComplianceCase>("/v1/kyc/screening", token, { method: "POST", body: "{}" }),
  accountingExport: async (token: string, from = "", to = "") => {
    const params = new URLSearchParams();
    if (from) params.set("from", from);
    if (to) params.set("to", to);
    const response = await fetch(`${API_BASE}/v1/accounting/export${params.size ? `?${params}` : ""}`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok) throw new ApiError("Accounting export failed", response.status, "export_failed");
    return response.blob();
  },
  privacyExport: async (token: string) => {
    const response = await fetch(`${API_BASE}/v1/privacy/export`, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok) throw new ApiError("Privacy export failed", response.status, "export_failed");
    return response.blob();
  }
};
