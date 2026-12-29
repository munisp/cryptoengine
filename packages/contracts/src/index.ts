import { z } from "zod";

export const assets = ["USDC", "USDT"] as const;
export const networks = ["ethereum", "solana", "tron"] as const;
export const walletAssets = ["BTC", "ETH", "SOL", "LTC", "XRP", "TRX", "USDC", "USDT"] as const;
export const walletNetworks = ["bitcoin", "ethereum", "solana", "litecoin", "xrp", "tron"] as const;
export const assetSchema = z.enum(assets);
export const networkSchema = z.enum(networks);
export const walletAssetSchema = z.enum(walletAssets);
export const walletNetworkSchema = z.enum(walletNetworks);

export const quoteInputSchema = z.object({
  asset: assetSchema,
  network: networkSchema,
  fundingAmountMinor: z.coerce.bigint().positive().max(1_000_000_000n),
});
export type QuoteInput = z.infer<typeof quoteInputSchema>;

export const conversionInputSchema = z.object({
  quoteId: z.string().uuid(),
  destinationAddress: z.string().trim().min(8).max(128),
  idempotencyKey: z.string().trim().min(12).max(128),
});
export type ConversionInput = z.infer<typeof conversionInputSchema>;

export const walletInputSchema = z.object({
  label: z.string().trim().min(2).max(40),
  asset: walletAssetSchema,
  network: walletNetworkSchema,
  address: z.string().trim().min(8).max(128),
});
export type WalletInput = z.infer<typeof walletInputSchema>;

export interface User {
  id: string;
  fullName: string;
  email: string;
  kycStatus: "approved" | "pending" | "review" | "rejected";
  roles: Array<"customer" | "ops_admin" | "compliance_analyst" | "teller" | "treasury" | "sre">;
}

export interface AuthSession {
  token: string;
  user: User;
}

export interface Account {
  id: string;
  kind: string;
  currency: string;
  balanceMinor: string;
  normalBalance: "debit" | "credit";
}

export interface ActivityItem {
  id: string;
  kind: string;
  reference: string;
  status: string;
  amountMinor: string;
  currency: string;
  description: string;
  createdAt: string;
  providerMode?: string;
}

export interface Dashboard {
  user: User;
  accounts: Account[];
  wallets: Wallet[];
  recentActivity: ActivityItem[];
  reconciliation: Reconciliation;
  environment: "sandbox" | "production";
}

export interface Quote {
  id: string;
  asset: string;
  network: string;
  fundingAmountMinor: string;
  vendorFeeMinor: string;
  platformFeeMinor: string;
  networkFeeMinor: string;
  totalFeeMinor: string;
  payoutAmountMinor: string;
  payoutAtomic: string;
  assetDecimals: number;
  status: string;
  expiresAt: string;
  provider: string;
  providerMode: string;
  providerQuoteReference: string;
  routingStrategy: string;
  candidateCount: number;
}

export interface Conversion {
  id: string;
  quoteId: string;
  status: string;
  destinationAddress: string;
  providerReference: string;
  settlementReference: string;
  providerMode: string;
  provider: string;
  routingStrategy: string;
  createdAt: string;
}

export interface Wallet {
  id: string;
  label: string;
  asset: string;
  network: string;
  address: string;
  balanceAtomic: string;
  watchOnly: boolean;
}

export interface Reconciliation {
  ledgerBalanced: boolean;
  unreconciledBreaks: number;
  lastCheckedAt: string;
  pendingOutbox: number;
}

export interface WhatsAppReply {
  body: string;
  deliveryStatus: "recorded" | "sent";
}

export interface WhatsAppSimulationResult {
  replies: WhatsAppReply[];
  duplicate: boolean;
}

export const whatsAppSimulationSchema = z.object({
  phoneNumber: z.string().trim().regex(/^\+[1-9][0-9]{7,14}$/),
  message: z.string().trim().min(1).max(1000),
});


export const idempotencyKeySchema = z.string().trim().min(12).max(128);
export const minorUnitSchema = z.coerce.bigint().positive();
export const railSchema = z.enum(["ach", "wire", "rtp"]);
export const transferDirectionSchema = z.enum(["push", "pull"]);

export const bankTransferInputSchema = z.object({
  bankAccountId: z.string().uuid(),
  rail: railSchema,
  direction: transferDirectionSchema,
  counterpartyName: z.string().trim().min(2).max(100),
  counterpartyAccountRef: z.string().trim().min(1).max(128),
  amountMinor: minorUnitSchema,
  idempotencyKey: idempotencyKeySchema,
  earlyAvailable: z.boolean().default(false),
}).superRefine((value, context) => {
  if (value.direction === "pull" && value.rail !== "ach") {
    context.addIssue({ code: "custom", message: "Pull transfers are supported only for ACH", path: ["rail"] });
  }
  if (value.earlyAvailable && (value.direction !== "pull" || value.rail !== "ach")) {
    context.addIssue({ code: "custom", message: "Early availability applies only to ACH pulls", path: ["earlyAvailable"] });
  }
});
export type BankTransferInput = z.infer<typeof bankTransferInputSchema>;

export const payoutInputSchema = z.object({
  bankAccountId: z.string().uuid(),
  rail: railSchema,
  counterpartyName: z.string().trim().min(2).max(100),
  counterpartyAccountRef: z.string().trim().min(1).max(128),
  amountMinor: minorUnitSchema,
  idempotencyKey: idempotencyKeySchema,
});
export type PayoutInput = z.infer<typeof payoutInputSchema>;

export interface BankAccount {
  id: string;
  provider: string;
  providerAccountId: string;
  accountNumberLast4: string;
  routingNumber: string;
  currency: string;
  status: "pending" | "active" | "frozen" | "closed";
  providerMode: string;
  createdAt: string;
}

export interface BankTransfer {
  id: string;
  bankAccountId: string;
  rail: "ach" | "wire" | "rtp";
  direction: "push" | "pull";
  counterpartyName: string;
  amountMinor: string;
  status: "pending" | "initiated" | "settled" | "returned" | "failed" | "cancelled";
  providerReference: string;
  failureCode?: string;
  earlyAvailable: boolean;
  providerMode: string;
  createdAt: string;
  updatedAt: string;
}

export const cardInputSchema = z.object({
  kind: z.enum(["virtual", "physical"]),
  network: z.enum(["mastercard", "visa"]),
  spendLimitMinor: z.coerce.bigint().min(100n).max(1_000_000n),
  dailyLimitMinor: z.coerce.bigint().min(100n).max(5_000_000n),
  idempotencyKey: idempotencyKeySchema,
}).refine((value) => value.dailyLimitMinor >= value.spendLimitMinor, {
  message: "Daily limit cannot be below the transaction limit", path: ["dailyLimitMinor"],
});
export type CardInput = z.infer<typeof cardInputSchema>;

export interface Card {
  id: string;
  kind: "virtual" | "physical";
  network: "mastercard" | "visa";
  status: "ordered" | "active" | "frozen" | "cancelled";
  last4: string;
  spendLimitMinor: string;
  dailyLimitMinor: string;
  atmEnabled: boolean;
  onlineEnabled: boolean;
  internationalEnabled: boolean;
  providerReference: string;
  providerMode: string;
  createdAt: string;
}

export interface CardControls {
  status: "active" | "frozen" | "cancelled";
  spendLimitMinor: string;
  dailyLimitMinor: string;
  atmEnabled: boolean;
  onlineEnabled: boolean;
  internationalEnabled: boolean;
}

export const cardAuthorizationInputSchema = z.object({
  merchantName: z.string().trim().min(1).max(120),
  merchantCategory: z.string().regex(/^[0-9]{4}$/),
  amountMinor: minorUnitSchema.max(5_000_000n),
  atm: z.boolean().default(false),
  online: z.boolean().default(false),
  international: z.boolean().default(false),
  idempotencyKey: idempotencyKeySchema,
});
export type CardAuthorizationInput = z.infer<typeof cardAuthorizationInputSchema>;

export interface CardAuthorization {
  id: string;
  cardId: string;
  merchantName: string;
  merchantCategory: string;
  amountMinor: string;
  status: "approved" | "declined" | "cleared" | "reversed" | "expired";
  declineReason?: string;
  providerReference: string;
  createdAt: string;
}

export const disputeInputSchema = z.object({
  authorizationId: z.string().uuid(),
  amountMinor: minorUnitSchema.max(5_000_000n),
  reason: z.string().trim().min(3).max(500),
  provisionalCredit: z.boolean().default(false),
  idempotencyKey: idempotencyKeySchema,
});
export type DisputeInput = z.infer<typeof disputeInputSchema>;

export interface CardDispute {
  id: string;
  authorizationId: string;
  amountMinor: string;
  reason: string;
  status: "open" | "won" | "lost" | "withdrawn";
  provisionalCredit: boolean;
  createdAt: string;
  resolvedAt?: string;
}

export interface InvoiceItem {
  id?: string;
  description: string;
  quantity: number;
  unitAmountMinor: string;
  amountMinor: string;
}

export const invoiceInputSchema = z.object({
  customerName: z.string().trim().min(2).max(120),
  customerEmail: z.string().trim().email(),
  items: z.array(z.object({
    description: z.string().trim().min(2).max(200),
    quantity: z.number().int().positive().max(10_000),
    unitAmountMinor: z.coerce.bigint().nonnegative(),
    amountMinor: z.string().default("0"),
  })).min(1).max(100),
  taxMinor: z.coerce.bigint().nonnegative(),
  recurrence: z.enum(["none", "weekly", "monthly", "yearly"]),
  dueAt: z.string().datetime(),
  publish: z.boolean(),
});
export type InvoiceInput = z.infer<typeof invoiceInputSchema>;

export interface Invoice {
  id: string;
  invoiceNumber: string;
  customerName: string;
  customerEmail: string;
  currency: string;
  subtotalMinor: string;
  taxMinor: string;
  totalMinor: string;
  status: "draft" | "open" | "paid" | "void" | "overdue";
  recurrence: "none" | "weekly" | "monthly" | "yearly";
  dueAt: string;
  nextIssueAt?: string;
  publicToken: string;
  items: InvoiceItem[];
  createdAt: string;
}

export const expenseInputSchema = z.object({
  merchantName: z.string().trim().min(2).max(120),
  category: z.string().trim().min(2).max(80),
  amountMinor: minorUnitSchema.max(100_000_000n),
  taxMinor: z.coerce.bigint().nonnegative(),
  notes: z.string().trim().max(1000),
  incurredAt: z.string().datetime(),
}).refine((value) => value.taxMinor <= value.amountMinor, { message: "Tax cannot exceed the expense amount", path: ["taxMinor"] });
export type ExpenseInput = z.infer<typeof expenseInputSchema>;

export interface Expense {
  id: string;
  merchantName: string;
  category: string;
  amountMinor: string;
  taxMinor: string;
  currency: string;
  notes: string;
  incurredAt: string;
}

export interface ExpenseReport {
  totalMinor: string;
  taxMinor: string;
  byCategory: Record<string, string>;
  items: Expense[];
}

export const checkoutInputSchema = z.object({
  asset: assetSchema,
  network: networkSchema,
  amountMinor: z.coerce.bigint().min(100n).max(100_000_000n),
  depositAddress: z.string().trim().min(8).max(128),
});
export type CheckoutInput = z.infer<typeof checkoutInputSchema>;

export interface MerchantCheckout {
  id: string;
  asset: string;
  network: string;
  amountMinor: string;
  feeMinor: string;
  netMinor: string;
  refundedAmountMinor: string;
  depositAddress: string;
  status: "open" | "settled" | "partially_refunded" | "refunded" | "expired" | "cancelled";
  providerReference: string;
  expiresAt: string;
  createdAt: string;
}

export const refundInputSchema = z.object({
  checkoutId: z.string().uuid(),
  amountMinor: minorUnitSchema.max(100_000_000n),
  reason: z.string().trim().min(2).max(500),
  idempotencyKey: idempotencyKeySchema,
});
export type RefundInput = z.infer<typeof refundInputSchema>;

export interface MerchantRefund {
  id: string;
  checkoutId: string;
  amountMinor: string;
  feeRebateMinor: string;
  netMinor: string;
  reason: string;
  status: "pending" | "completed" | "failed";
  provider: string;
  providerMode: string;
  providerReference: string;
  settlementReference: string;
  createdAt: string;
}

export interface Branch {
  id: string;
  code: string;
  name: string;
  address: string;
  latitude: string;
  longitude: string;
  status: "active" | "closed";
}

export const otcInputSchema = z.object({
  branchId: z.string().uuid(),
  customerUserId: z.string().uuid(),
  side: z.enum(["buy", "sell"]),
  asset: assetSchema,
  network: networkSchema,
  cashAmountMinor: z.coerce.bigint().min(500n).max(5_000_000n),
  destinationAddress: z.string().trim().min(8).max(128),
  idempotencyKey: idempotencyKeySchema,
});
export type OTCInput = z.infer<typeof otcInputSchema>;

export interface OTCOrder {
  id: string;
  branchId: string;
  userId: string;
  side: "buy" | "sell";
  asset: string;
  network: string;
  cashAmountMinor: string;
  payoutAtomic: string;
  destinationAddress: string;
  status: "pending" | "completed" | "cancelled";
  providerReference: string;
  providerMode: string;
  createdAt: string;
}

export interface ComplianceCase {
  id: string;
  userId?: string;
  kind: "kyc" | "ofac" | "sar" | "ctr" | "reconciliation" | "dsar";
  status: "open" | "in_review" | "approved" | "rejected" | "filed" | "resolved";
  severity: "low" | "medium" | "high" | "critical";
  dueAt: string;
  assigneeId?: string;
  decisionReason?: string;
  filingReference?: string;
  payload: unknown;
  version: number;
  createdAt: string;
  updatedAt: string;
}

export interface WalletBroadcast {
  id: string;
  walletId: string;
  payloadHash: string;
  transactionHash?: string;
  status: "queued" | "broadcast" | "confirmed" | "failed" | "dropped" | "replaced" | "reorged";
  confirmations: number;
  providerReference: string;
  failureReason?: string;
  requiredConfirmations: number;
  networkFeeAtomic: string;
  nonce: string;
  resourceBudget: Record<string, unknown> | null;
  replacementHash?: string;
  providerObservedAt?: string;
  version: number;
  createdAt: string;
}

export interface WalletBroadcastEvent {
  id: number;
  fromStatus?: string;
  toStatus: string;
  confirmations: number;
  transactionHash?: string;
  detail: Record<string, unknown> | null;
  createdAt: string;
}

export interface WalletReconciliationSummary {
  examined: number;
  updated: number;
  failed: number;
}

export const broadcastInputSchema = z.object({
  walletId: z.string().uuid(),
  signedPayload: z.string().trim().min(16).max(1_000_000),
  networkFeeAtomic: z.string().regex(/^[0-9]+$/),
  nonce: z.string().regex(/^[0-9]+$/),
  resourceBudget: z.record(z.string(), z.unknown()).nullable(),
});
export type BroadcastInput = z.infer<typeof broadcastInputSchema>;

export const reconciliationInputSchema = z.object({
  provider: z.string().trim().min(1).max(80),
  rail: z.enum(["", "ach", "wire", "rtp", "card", "crypto"]),
  observedMinor: z.coerce.bigint().nonnegative(),
  cadence: z.enum(["continuous", "hourly", "nightly", "drill"]),
});
export type ReconciliationInput = z.infer<typeof reconciliationInputSchema>;

export interface ReconciliationRun {
  id: string;
  provider: string;
  cadence: "continuous" | "hourly" | "nightly" | "drill";
  expectedMinor: string;
  observedMinor: string;
  varianceMinor: string;
  status: "balanced" | "break";
  severity?: "sev-0" | "sev-1" | "sev-2" | "sev-3";
  createdAt: string;
}

export interface Notification {
  id: string;
  kind: string;
  title: string;
  body: string;
  readAt?: string;
  createdAt: string;
}

export interface FeatureFlag {
  key: string;
  enabled: boolean;
  rules: unknown;
  updatedAt: string;
}

export interface AuditRecord {
  id: number;
  actorId: string;
  actorSubject: string;
  action: string;
  resourceType: string;
  resourceId: string;
  requestId: string;
  stepUp: boolean;
  ipAddress: string;
  detail: unknown;
  createdAt: string;
}

export interface ReconciliationBreak {
  id: string;
  runId: string;
  provider: string;
  expectedMinor: string;
  observedMinor: string;
  varianceMinor: string;
  status: "open" | "resolved";
  severity: "sev-0" | "sev-1" | "sev-2" | "sev-3";
  rail?: string;
  createdAt: string;
}


export const mojaloopTransferInputSchema = z.object({
  payeeFspId: z.string().trim().min(2).max(64),
  payeePartyId: z.string().trim().min(2).max(128),
  amountMinor: minorUnitSchema.max(100_000_000n),
  currency: z.literal("USD"),
  idempotencyKey: idempotencyKeySchema,
});
export type MojaloopTransferInput = z.infer<typeof mojaloopTransferInputSchema>;

export interface MojaloopTransfer {
  id: string;
  payeeFspId: string;
  payeePartyId: string;
  amountMinor: string;
  currency: string;
  state: "RECEIVED" | "RESERVED" | "COMMITTED" | "ABORTED";
  providerReference: string;
  providerMode: string;
  failureCode?: string;
  createdAt: string;
  updatedAt: string;
}


export interface Market {
  id: string;
  baseAsset: string;
  quoteAsset: string;
  priceTicks: string;
  bestBidTicks: string;
  bestAskTicks: string;
  source: string;
  providerMode: string;
  sequence: number;
  observedAt: string;
}

export interface OrderRequest {
  market: string;
  side: "buy" | "sell";
  orderType: "market" | "limit" | "stop_limit" | "bracket" | "twap" | "vwap" | "pov" | "adaptive" | "basis";
  quantityAtomic: string;
  limitPriceTicks: string;
  stopPriceTicks: string;
  takeProfitTicks: string;
  timeInForce: "GTC" | "IOC" | "FOK" | "GTD";
  twapSlices: number;
  twapIntervalSeconds: number;
  participationBps: number;
  maxSlippageBps: number;
  basisOffsetTicks: string;
  clientOrderId: string;
}

export interface ExchangeOrder {
  id: string;
  market: string;
  side: "buy" | "sell";
  orderType: string;
  status: string;
  quantityAtomic: string;
  remainingAtomic: string;
  limitPriceTicks: string;
  stopPriceTicks: string;
  takeProfitTicks: string;
  timeInForce: string;
  filledQuoteMinor: string;
  clientOrderId: string;
  parentOrderId?: string;
  nextRunAt?: string;
  providerMode: string;
  participationBps: number;
  maxSlippageBps: number;
  basisOffsetTicks: string;
  createdAt: string;
}

export interface Trade {
  id: string;
  market: string;
  buyOrderId: string;
  sellOrderId: string;
  priceTicks: string;
  quantityAtomic: string;
  quoteMinor: string;
  buyerFeeMinor: string;
  sellerFeeMinor: string;
  providerMode: string;
  createdAt: string;
}

export interface OrderBookLevel { priceTicks: string; quantityAtomic: string; orderCount: number }
export interface OrderBook { market: string; bids: OrderBookLevel[]; asks: OrderBookLevel[]; sequence: number; observedAt: string }
export interface MarketStreamSnapshot {
  type: "snapshot";
  marketId: string;
  sequence: number;
  market: Market;
  book: OrderBook;
  trades: Trade[];
}
export interface RecurringBuy { id: string; market: string; amountMinor: string; cadence: string; status: string; nextRunAt: string }
export interface DerivativeRequest {
  market: string;
  side: "long" | "short";
  quantityAtomic: string;
  leverage: number;
  instrumentType: "perpetual" | "dated_future";
  expiryAt: string;
  idempotencyKey: string;
}

export interface DerivativePosition {
  id: string;
  market: string;
  side: "long" | "short";
  leverage: number;
  quantityAtomic: string;
  entryPriceTicks: string;
  markPriceTicks: string;
  marginMinor: string;
  maintenanceMinor: string;
  liquidationPriceTicks: string;
  unrealizedPnlMinor: string;
  status: string;
  instrumentType: "perpetual" | "dated_future";
  expiryAt?: string;
  openedAt: string;
}
export interface MarginLoan {
  id: string;
  collateralAsset: string;
  collateralAtomic: string;
  principalMinor: string;
  interestMinor: string;
  annualRateBps: number;
  currentLtvBps: number;
  liquidationLtvBps: number;
  status: string;
  openedAt: string;
}
export interface YieldPosition {
  id: string;
  asset: string;
  protocol: string;
  amountAtomic: string;
  rewardAtomic: string;
  annualRateBps: number;
  status: string;
  startedAt: string;
}

export interface PortfolioMarginSnapshot {
  enabled: boolean;
  equityMinor: string;
  availableCashMinor: string;
  positionMarginMinor: string;
  unrealizedPnlMinor: string;
  spotCollateralMinor: string;
  loanCollateralMinor: string;
  loanDebtMinor: string;
  initialRequirementMinor: string;
  maintenanceRequirementMinor: string;
  availableMarginMinor: string;
  maintenanceHealthy: boolean;
  collateralHaircutBps: number;
  loanCollateralHaircutBps: number;
}

export interface OptionRequest {
  market: string;
  optionType: "call" | "put";
  quantityAtomic: string;
  strikePriceTicks: string;
  maxPremiumMinor: string;
  expiryAt: string;
  idempotencyKey: string;
}

export interface OptionPosition {
  id: string;
  market: string;
  optionType: "call" | "put";
  quantityAtomic: string;
  strikePriceTicks: string;
  markPriceTicks: string;
  premiumMinor: string;
  currentPayoffMinor: string;
  settledPayoffMinor: string;
  expiryAt: string;
  status: string;
  openedAt: string;
}

export interface RFQRequest {
  market: string;
  side: "buy" | "sell";
  quantityAtomic: string;
  idempotencyKey: string;
}

export interface RFQCandidate {
  provider: string;
  priceTicks: string;
  quoteMinor: string;
  feeMinor: string;
  totalMinor: string;
}

export interface InstitutionalRFQ {
  id: string;
  market: string;
  side: "buy" | "sell";
  quantityAtomic: string;
  winningProvider: string;
  priceTicks: string;
  quoteMinor: string;
  feeMinor: string;
  candidates: RFQCandidate[];
  status: string;
  orderId?: string;
  providerMode: string;
  expiresAt: string;
  createdAt: string;
}
