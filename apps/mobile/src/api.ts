import type { AuthSession, Conversion, Dashboard, Quote, User, Wallet, WhatsAppSimulationResult, ActivityItem } from "@anytime/contracts";

const API_BASE = (process.env.EXPO_PUBLIC_API_URL ?? "http://127.0.0.1:4000").replace(/\/$/, "");

async function request<T>(path: string, token?: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Content-Type", "application/json");
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const response = await fetch(`${API_BASE}${path}`, { ...init, headers });
  const payload = await response.json() as T & { error?: { code: string; message: string } };
  if (!response.ok) throw new Error(payload.error?.message ?? `Request failed (${response.status})`);
  return payload;
}

export const api = {
  demoLogin: () => request<AuthSession>("/v1/auth/demo", undefined, { method: "POST", body: "{}" }),
  me: (token: string) => request<User>("/v1/me", token),
  dashboard: (token: string) => request<Dashboard>("/v1/dashboard", token),
  activity: (token: string) => request<{ items: ActivityItem[] }>("/v1/activity", token),
  createQuote: (token: string, input: { asset: string; network: string; fundingAmountMinor: string }) => request<Quote>("/v1/quotes", token, { method: "POST", body: JSON.stringify(input) }),
  convert: (token: string, input: { quoteId: string; destinationAddress: string; idempotencyKey: string }) => request<Conversion>("/v1/conversions", token, { method: "POST", body: JSON.stringify(input), headers: { "X-Client-Platform": "mobile" } }),
  wallets: (token: string) => request<{ items: Wallet[] }>("/v1/wallets", token),
  createWallet: (token: string, input: { label: string; asset: string; network: string; address: string }) => request<Wallet>("/v1/wallets", token, { method: "POST", body: JSON.stringify(input) }),
  linkCode: (token: string) => request<{ code: string; expiresAt: string }>("/v1/channels/whatsapp/link-code", token, { method: "POST", body: "{}" }),
  simulateWhatsApp: (token: string, input: { phoneNumber: string; message: string }) => request<WhatsAppSimulationResult>("/v1/channels/whatsapp/simulate", token, { method: "POST", body: JSON.stringify(input) })
};
