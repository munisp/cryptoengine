import { useCallback, useEffect, useState } from "react";
import { Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import { formatUnits, parseUnits } from "ethers";
import type { InstitutionalRFQ, Market, MarketStreamSnapshot, OptionPosition, PortfolioMarginSnapshot } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen, money, signedMoney, toMinor } from "./components";
import { colors, styles } from "./theme";

const atomic = (value: string) => parseUnits(value || "0", 8).toString();
const decimal = (value: string) => formatUnits(value || "0", 8);
const requestID = () => `mobile-${Crypto.randomUUID()}`;
const futureExpiry = () => new Date(Date.now() + 30 * 86_400_000).toISOString();

export function InstitutionalScreen() {
  const { token } = useAuth();
  const [markets, setMarkets] = useState<Market[] | null>(null);
  const [market, setMarket] = useState("BTC-USD");
  const [portfolio, setPortfolio] = useState<PortfolioMarginSnapshot | null>(null);
  const [options, setOptions] = useState<OptionPosition[]>([]);
  const [rfqs, setRFQs] = useState<InstitutionalRFQ[]>([]);
  const [snapshot, setSnapshot] = useState<MarketStreamSnapshot | null>(null);
  const [optionType, setOptionType] = useState<"call" | "put">("call");
  const [quantity, setQuantity] = useState("0.01");
  const [strike, setStrike] = useState("67000");
  const [premium, setPremium] = useState("100");
  const [expiry, setExpiry] = useState(futureExpiry());
  const [rfqSide, setRFQSide] = useState<"buy" | "sell">("buy");
  const [rfqQuantity, setRFQQuantity] = useState("0.1");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [m, p, o, r] = await Promise.all([api.markets(token), api.portfolioMargin(token), api.optionPositions(token), api.rfqs(token)]);
      setMarkets(m.items); setPortfolio(p); setOptions(o.items); setRFQs(r.items); setError("");
    } catch (cause) { setMarkets([]); setError(cause instanceof Error ? cause.message : "Could not load institutional products"); }
  }, [token]);
  const loadDirect = useCallback(async () => {
    try { setSnapshot(await api.directSnapshot(market)); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Direct market snapshot failed"); }
  }, [market]);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => { void loadDirect(); }, [loadDirect]);
  useEffect(() => {
    const selected = markets?.find((item) => item.id === market);
    if (selected) setStrike(decimal(selected.priceTicks));
  }, [markets, market]);

  const run = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true); setError(""); setNotice("");
    try { await action(); setNotice(message); await Promise.all([load(), loadDirect()]); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Institutional request failed"); }
    finally { setBusy(false); }
  };
  const field = (label: string, value: string, update: (next: string) => void, numeric = false) => <View key={label}><Text style={styles.inputLabel}>{label}</Text><TextInput style={styles.input} value={value} onChangeText={update} autoCapitalize="none" autoCorrect={false} keyboardType={numeric ? "decimal-pad" : "default"} /></View>;

  const openOption = () => {
    if (!token) return;
    try {
      if (!Number.isFinite(Date.parse(expiry))) throw new Error("Enter a future RFC3339 expiry");
      void run(() => api.openOption(token, { market, optionType, quantityAtomic: atomic(quantity), strikePriceTicks: atomic(strike), maxPremiumMinor: toMinor(premium), expiryAt: new Date(expiry).toISOString(), idempotencyKey: requestID() }), "European option opened with an exact premium reservation.");
    } catch { setError("Enter a valid option quantity, strike, premium limit, and future expiry"); }
  };
  const createRFQ = () => {
    if (!token) return;
    try { void run(() => api.createRFQ(token, { market, side: rfqSide, quantityAtomic: atomic(rfqQuantity), idempotencyKey: requestID() }), "RFQ candidates ranked by exact executable total."); }
    catch { setError("Enter a valid RFQ quantity"); }
  };

  return <Screen title="Institutional" description="Unified margin, European options, RFQ execution and direct market data. Futures are available in Exchange.">
    <Text style={styles.note}>Sandbox liquidity, option underwriting and RFQ candidates are simulated. Live liquidity, qualified custody and regulatory authorization are not implied.</Text>
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    {!markets ? <Loading /> : <>
      <View style={styles.panel}><Text style={styles.sectionTitle}>Market and direct feed</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap" }]}>{markets.map((item) => <Button key={item.id} title={item.id} secondary={market !== item.id} onPress={() => setMarket(item.id)} />)}</View>{snapshot && <><Text style={{ fontWeight: "800" }}>{decimal(snapshot.market.priceTicks)} · sequence {snapshot.sequence}</Text><Text style={styles.muted}>{snapshot.market.source} · {snapshot.market.providerMode} · {new Date(snapshot.market.observedAt).toLocaleString()}</Text></>}<Button title="Refresh direct snapshot" secondary disabled={busy} onPress={() => void loadDirect()} /></View>

      {portfolio && <View style={styles.panel}><Text style={styles.sectionTitle}>Unified portfolio margin</Text><Text style={{ fontWeight: "800" }}>Equity {signedMoney(portfolio.equityMinor)}</Text><Text style={styles.muted}>Available {money(portfolio.availableMarginMinor)} · initial {money(portfolio.initialRequirementMinor)}</Text><Text style={styles.muted}>Maintenance {money(portfolio.maintenanceRequirementMinor)} · {portfolio.maintenanceHealthy ? "healthy" : "breached"}</Text><Text style={styles.muted}>Unrealized PnL {signedMoney(portfolio.unrealizedPnlMinor)} · hedged offsets {portfolio.enabled ? "active" : "inactive"}</Text><Button title={portfolio.enabled ? "Disable hedged offsets" : "Enable hedged offsets"} secondary={portfolio.enabled} disabled={busy} onPress={() => token && void run(() => api.configurePortfolioMargin(token, !portfolio.enabled), `Portfolio margin ${portfolio.enabled ? "disabled" : "enabled"}.`)} /></View>}

      <View style={styles.panel}><Text style={styles.sectionTitle}>Buy a European option</Text><View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Long call" secondary={optionType !== "call"} onPress={() => setOptionType("call")} /><Button title="Long put" secondary={optionType !== "put"} onPress={() => setOptionType("put")} /></View>{field("Quantity", quantity, setQuantity, true)}{field("Strike price", strike, setStrike, true)}{field("Maximum premium USD", premium, setPremium, true)}{field("Expiry RFC3339", expiry, setExpiry)}<Button title="Open option with step-up" disabled={busy} onPress={openOption} /></View>
      <Text style={styles.sectionTitle}>Option positions</Text>{options.length === 0 ? <Text style={styles.muted}>No option positions yet.</Text> : options.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.market} · {item.optionType} · {decimal(item.quantityAtomic)}</Text><Text style={styles.muted}>Strike {decimal(item.strikePriceTicks)} · mark {decimal(item.markPriceTicks)}</Text><Text style={styles.muted}>Premium {money(item.premiumMinor)} · {item.status === "expired" ? "settled" : "current"} payoff {money(item.status === "expired" ? item.settledPayoffMinor : item.currentPayoffMinor)}</Text><Text style={styles.muted}>{item.status} · expires {new Date(item.expiryAt).toLocaleString()}</Text></View>)}

      <View style={styles.panel}><Text style={styles.sectionTitle}>Request competitive quotes</Text><View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Buy" secondary={rfqSide !== "buy"} onPress={() => setRFQSide("buy")} /><Button title="Sell" secondary={rfqSide !== "sell"} onPress={() => setRFQSide("sell")} /></View>{field("RFQ quantity", rfqQuantity, setRFQQuantity, true)}<Button title="Request 30-second RFQ with step-up" disabled={busy} onPress={createRFQ} /></View>
      <Text style={styles.sectionTitle}>RFQ history</Text>{rfqs.length === 0 ? <Text style={styles.muted}>No RFQs yet.</Text> : rfqs.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.market} · {item.side} · {decimal(item.quantityAtomic)} · {item.status}</Text><Text style={styles.muted}>Winner {item.winningProvider} · expires {new Date(item.expiresAt).toLocaleString()}</Text>{item.candidates.map((candidate) => <View key={candidate.provider} style={{ paddingVertical: 7, borderBottomWidth: 1, borderBottomColor: colors.line }}><Text style={{ fontWeight: "700" }}>{candidate.provider}{candidate.provider === item.winningProvider ? " · selected" : ""}</Text><Text style={styles.muted}>Price {decimal(candidate.priceTicks)} · fee {money(candidate.feeMinor)} · total {money(candidate.totalMinor)}</Text></View>)}{item.status === "open" && <Button title="Accept winning quote" disabled={busy} onPress={() => token && void run(() => api.acceptRFQ(token, item.id), "RFQ accepted and executed through the real order book.")} />}{item.orderId && <Text selectable style={styles.code}>Execution order {item.orderId}</Text>}</View>)}
    </>}
  </Screen>;
}
