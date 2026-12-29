import { z } from "zod";

export const assets = ["USDC", "USDT"] as const;
export const networks = ["ethereum", "solana", "tron"] as const;
export const assetSchema = z.enum(assets);
export const networkSchema = z.enum(networks);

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
  asset: assetSchema,
  network: networkSchema,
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
}

export interface Conversion {
  id: string;
  quoteId: string;
  status: string;
  destinationAddress: string;
  providerReference: string;
  settlementReference: string;
  providerMode: string;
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
  depositAddress: string;
  status: "open" | "settled" | "expired" | "cancelled";
  providerReference: string;
  expiresAt: string;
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
  status: "queued" | "broadcast" | "confirmed" | "failed";
  confirmations: number;
  providerReference: string;
  createdAt: string;
}

export const broadcastInputSchema = z.object({
  walletId: z.string().uuid(),
  signedPayload: z.string().trim().min(16).max(1_000_000),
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
