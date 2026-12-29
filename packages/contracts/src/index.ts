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
  kycStatus: "approved" | "pending" | "rejected";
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
