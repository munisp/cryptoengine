import { useState } from "react";
import { Pressable, Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import type { Conversion, Quote } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Message, money, Screen } from "./components";
import { colors, styles } from "./theme";

function toMinor(value: string) {
  if (!/^\d+(\.\d{1,2})?$/.test(value)) throw new Error("Enter a positive USD amount with at most two decimals");
  const [whole = "0", fraction = ""] = value.split(".");
  const result = Number(whole) * 100 + Number((fraction + "00").slice(0, 2));
  if (result <= 0 || result > 1_000_000_000) throw new Error("Amount is outside the permitted range");
  return String(result);
}

function receiptCopy(conversion: Conversion) {
  if (conversion.status === "pending") return {
    label: "PROVIDER EXECUTION PENDING",
    title: "Funds reserved. Awaiting settlement.",
    description: "Execution has started. No settlement is claimed until a signed provider callback confirms the outcome.",
  };
  if (conversion.status === "failed") return {
    label: "CONVERSION FAILED",
    title: "The reservation was released.",
    description: "Append-only offset entries restored the reserved cash without changing ledger history.",
  };
  return {
    label: conversion.providerMode === "simulator" ? "SIMULATED SETTLEMENT COMPLETE" : "SETTLEMENT COMPLETE",
    title: "Conversion posted once.",
    description: "Ledger entries and outbox events committed atomically.",
  };
}

export function ConvertScreen() {
  const { token } = useAuth();
  const [amount, setAmount] = useState("100.00");
  const [asset, setAsset] = useState("USDC");
  const [network, setNetwork] = useState("ethereum");
  const [destination, setDestination] = useState("0x1111111111111111111111111111111111111111");
  const [quote, setQuote] = useState<Quote | null>(null);
  const [conversion, setConversion] = useState<Conversion | null>(null);
  const [idempotencyKey, setIdempotencyKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const createQuote = async () => {
    if (!token) return; setBusy(true); setError(""); setConversion(null);
    try {
      const result = await api.createQuote(token, { asset, network, fundingAmountMinor: toMinor(amount) });
      setQuote(result); setIdempotencyKey(Crypto.randomUUID());
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Quote failed"); } finally { setBusy(false); }
  };
  const confirm = async () => {
    if (!token || !quote) return; setBusy(true); setError("");
    try { setConversion(await api.convert(token, { quoteId: quote.id, destinationAddress: destination, idempotencyKey })); } catch (cause) { setError(cause instanceof Error ? cause.message : "Conversion failed"); } finally { setBusy(false); }
  };
  const receipt = conversion ? receiptCopy(conversion) : null;
  return <Screen title="Convert" description="Review exact fees before a risk-checked, idempotent conversion.">
    {error && <Message>{error}</Message>}
    {conversion && receipt ? <View style={styles.panel}><Text style={styles.label}>{receipt.label}</Text><Text style={styles.sectionTitle}>{receipt.title}</Text><Text style={styles.muted}>{receipt.description}</Text><View style={styles.divider} /><Text style={styles.code}>{conversion.id}</Text><Text style={[styles.muted, { marginTop: 10 }]}>Status: {conversion.status}</Text><Text style={styles.muted}>Provider: {conversion.provider} · {conversion.providerMode}</Text><Text style={styles.muted}>Route: {conversion.routingStrategy}{quote ? ` · ${quote.candidateCount} candidate${quote.candidateCount === 1 ? "" : "s"}` : ""}</Text><Text style={styles.code}>Provider reference: {conversion.providerReference}</Text><Text style={styles.code}>Settlement: {conversion.settlementReference || (conversion.status === "pending" ? "Awaiting signed provider callback" : "Not available")}</Text><View style={{ height: 16 }} /><Button title="New conversion" onPress={() => { setQuote(null); setConversion(null); }} /></View> : <>
      <View style={styles.panel}><Text style={styles.inputLabel}>Funding amount in USD</Text><TextInput style={[styles.input, { fontSize: 28, fontWeight: "800" }]} value={amount} onChangeText={setAmount} keyboardType="decimal-pad" />
        <Text style={styles.inputLabel}>Asset</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 16 }]}>{["USDC", "USDT"].map((value) => <Choice key={value} value={value} selected={asset} onSelect={setAsset} />)}</View>
        <Text style={styles.inputLabel}>Network</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap", marginBottom: 16 }]}>{["ethereum", "solana", "tron"].map((value) => <Choice key={value} value={value} selected={network} onSelect={(next) => { setNetwork(next); setDestination(next === "ethereum" ? "0x1111111111111111111111111111111111111111" : ""); }} />)}</View>
        <Button title={busy ? "Calculating exact fees…" : "Get all-in quote"} onPress={createQuote} disabled={busy} />
      </View>
      {quote && <View style={styles.panel}><Text style={styles.sectionTitle}>Review the full cost</Text>{[["Funding", money(quote.fundingAmountMinor)], ["Vendor fee", money(quote.vendorFeeMinor)], ["Platform fee", money(quote.platformFeeMinor)], ["Network fee", money(quote.networkFeeMinor)], ["Total fees", money(quote.totalFeeMinor)]].map(([label, value]) => <View key={label} style={[styles.row, { paddingVertical: 7 }]}><Text style={styles.muted}>{label}</Text><Text style={{ fontWeight: "700" }}>{value}</Text></View>)}<View style={styles.divider} /><Text style={{ color: colors.royal, fontSize: 20, fontWeight: "800" }}>{money(quote.payoutAmountMinor)} {quote.asset}</Text><Text style={styles.muted}>Estimated payout on {quote.network}</Text><View style={{ height: 16 }} />
        <Text style={styles.inputLabel}>Destination address</Text><TextInput style={styles.input} value={destination} onChangeText={setDestination} autoCapitalize="none" autoCorrect={false} />
        <Text style={styles.note}>Route: {quote.provider} · best total fee · {quote.candidateCount} candidate{quote.candidateCount === 1 ? "" : "s"}. Rust validates address syntax and Python scores the conversion. {quote.providerMode === "simulator" ? "Sandbox mode never submits a blockchain transaction." : "Live execution remains pending until a signed provider callback confirms settlement."}</Text><Button title={busy ? (quote.providerMode === "simulator" ? "Posting conversion…" : "Starting provider execution…") : quote.providerMode === "simulator" ? "Confirm sandbox conversion" : "Confirm conversion"} onPress={confirm} disabled={busy || destination.length < 8} />
      </View>}
    </>}
  </Screen>;
}

function Choice({ value, selected, onSelect }: { value: string; selected: string; onSelect: (value: string) => void }) {
  const active = value === selected;
  return <Pressable onPress={() => onSelect(value)} style={{ minHeight: 44, paddingHorizontal: 14, justifyContent: "center", borderRadius: 22, backgroundColor: active ? colors.royal : colors.tint }}><Text style={{ color: active ? colors.light : colors.royal, fontWeight: "700", fontSize: 12 }}>{value}</Text></Pressable>;
}
