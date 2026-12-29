import { useCallback, useEffect, useState } from "react";
import { Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import { formatUnits, parseUnits } from "ethers";
import type { DerivativePosition, ExchangeOrder, MarginLoan, Market, OrderBook, OrderRequest, RecurringBuy, YieldPosition } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen } from "./components";
import { styles } from "./theme";

const atomic = (value: string) => parseUnits(value || "0", 8).toString();
const decimal = (value: string) => formatUnits(value || "0", 8);
const money = (value: string) => `$${(Number(value || "0") / 100).toFixed(2)}`;
const requestID = () => `mobile-${Crypto.randomUUID()}`;
const scheduledOrder = (type: OrderRequest["orderType"]) => ["twap", "vwap", "pov", "adaptive", "basis"].includes(type);
const defaultExpiry = () => new Date(Date.now() + 30 * 86_400_000).toISOString();

export function ExchangeScreen() {
  const { token } = useAuth();
  const [tab, setTab] = useState<"spot" | "recurring" | "institutional">("spot");
  const [markets, setMarkets] = useState<Market[] | null>(null);
  const [market, setMarket] = useState("BTC-USD");
  const [book, setBook] = useState<OrderBook | null>(null);
  const [orders, setOrders] = useState<ExchangeOrder[]>([]);
  const [recurring, setRecurring] = useState<RecurringBuy[]>([]);
  const [derivatives, setDerivatives] = useState<DerivativePosition[]>([]);
  const [loans, setLoans] = useState<MarginLoan[]>([]);
  const [positions, setPositions] = useState<YieldPosition[]>([]);
  const [side, setSide] = useState<"buy" | "sell">("buy");
  const [type, setType] = useState<OrderRequest["orderType"]>("market");
  const [quantity, setQuantity] = useState("0.01");
  const [limit, setLimit] = useState("67000");
  const [stop, setStop] = useState("60000");
  const [take, setTake] = useState("72000");
  const [slices, setSlices] = useState("4");
  const [interval, setInterval] = useState("60");
  const [participation, setParticipation] = useState("1000");
  const [slippage, setSlippage] = useState("50");
  const [basis, setBasis] = useState("0");
  const [repeatAmount, setRepeatAmount] = useState("25");
  const [derivativeSide, setDerivativeSide] = useState<"long" | "short">("long");
  const [leverage, setLeverage] = useState("2");
  const [instrument, setInstrument] = useState<"perpetual" | "dated_future">("perpetual");
  const [derivativeExpiry, setDerivativeExpiry] = useState(defaultExpiry());
  const [collateral, setCollateral] = useState("0.02");
  const [principal, setPrincipal] = useState("500");
  const [stakeAmount, setStakeAmount] = useState("0.1");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [m, b, o, r, d, l, y] = await Promise.all([api.markets(token), api.orderBook(token, market), api.exchangeOrders(token), api.recurringBuys(token), api.derivativePositions(token), api.marginLoans(token), api.yieldPositions(token)]);
      setMarkets(m.items); setBook(b); setOrders(o.items); setRecurring(r.items); setDerivatives(d.items); setLoans(l.items); setPositions(y.items); setError("");
    } catch (cause) { setMarkets([]); setError(cause instanceof Error ? cause.message : "Could not load exchange"); }
  }, [token, market]);
  useEffect(() => { void load(); }, [load]);
  const run = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true); setError(""); setNotice("");
    try { await action(); setNotice(message); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Exchange request failed"); }
    finally { setBusy(false); }
  };
  const place = () => {
    if (!token) return;
    try {
      const input: OrderRequest = { market, side, orderType: type, quantityAtomic: atomic(quantity),
        limitPriceTicks: ["limit", "stop_limit", "bracket"].includes(type) ? atomic(limit) : "0",
        stopPriceTicks: ["stop_limit", "bracket"].includes(type) ? atomic(stop) : "0",
        takeProfitTicks: type === "bracket" ? atomic(take) : "0", timeInForce: type === "market" ? "IOC" : "GTC",
        twapSlices: scheduledOrder(type) ? Number(slices) : 0, twapIntervalSeconds: scheduledOrder(type) ? Number(interval) : 0,
        participationBps: type === "pov" ? Number(participation) : 0, maxSlippageBps: type === "adaptive" ? Number(slippage) : 0,
        basisOffsetTicks: type === "basis" ? atomic(basis) : "0", clientOrderId: requestID() };
      void run(() => api.placeExchangeOrder(token, input), "Order accepted with exact reservation and settlement.");
    } catch { setError("Enter valid positive decimal quantities and prices"); }
  };
  const field = (label: string, value: string, update: (next: string) => void, numeric = false) => <View key={label}><Text style={styles.inputLabel}>{label}</Text><TextInput style={styles.input} value={value} onChangeText={update} autoCapitalize="none" autoCorrect={false} keyboardType={numeric ? "decimal-pad" : "default"} /></View>;

  return <Screen title="Exchange" description="Persistent sandbox matching, exact settlement, advanced orders and launch-controlled institutional products.">
    <Text style={styles.note}>Market data and liquidity are simulated. Derivatives, lending and yield require launch flags and step-up verification; they are not live regulated products.</Text>
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    <View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap" }]}>{(["spot", "recurring", "institutional"] as const).map((item) => <Button key={item} title={item} secondary={tab !== item} onPress={() => setTab(item)} />)}</View>
    {!markets ? <Loading /> : <>
      <View style={styles.panel}><Text style={styles.sectionTitle}>Market</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap" }]}>{markets.map((item) => <Button key={item.id} title={item.id} secondary={market !== item.id} onPress={() => setMarket(item.id)} />)}</View>{book && <Text style={styles.muted}>Bids {book.bids[0] ? decimal(book.bids[0].priceTicks) : "—"} · Asks {book.asks[0] ? decimal(book.asks[0].priceTicks) : "—"} · sequence {book.sequence}</Text>}</View>
      {tab === "spot" && <>
        <View style={styles.panel}><Text style={styles.sectionTitle}>Place order</Text><View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Buy" secondary={side !== "buy"} onPress={() => setSide("buy")} /><Button title="Sell" secondary={side !== "sell"} onPress={() => setSide("sell")} /></View><Text style={styles.inputLabel}>Order type</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap" }]}>{(["market", "limit", "stop_limit", "bracket", "twap", "vwap", "pov", "adaptive", "basis"] as const).map((item) => <Button key={item} title={item.replace("_", " ")} secondary={type !== item} onPress={() => setType(item)} />)}</View>
          {field(`Quantity (${market.split("-")[0]})`, quantity, setQuantity, true)}
          {type !== "market" && !scheduledOrder(type) && field("Limit price", limit, setLimit, true)}
          {["stop_limit", "bracket"].includes(type) && field("Stop price", stop, setStop, true)}
          {type === "bracket" && field("Take-profit price", take, setTake, true)}
          {scheduledOrder(type) && <>{field("Slices", slices, setSlices, true)}{field("Interval seconds", interval, setInterval, true)}{type === "pov" && field("Participation basis points", participation, setParticipation, true)}{type === "adaptive" && field("Maximum slippage basis points", slippage, setSlippage, true)}{type === "basis" && field("Signed price offset", basis, setBasis, true)}</>}
          <Button title={busy ? "Submitting…" : "Place exact order"} disabled={busy} onPress={place} />
        </View>
        <Text style={styles.sectionTitle}>Orders</Text>{orders.length === 0 ? <Text style={styles.muted}>No orders yet.</Text> : orders.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.market} · {item.side} · {item.orderType}</Text><Text style={styles.muted}>{decimal(item.quantityAtomic)} total · {decimal(item.remainingAtomic)} remaining · {item.status}</Text><Text style={styles.code}>{item.clientOrderId}</Text>{["open", "partially_filled", "pending_trigger"].includes(item.status) && <Button title="Cancel order" secondary disabled={busy} onPress={() => token && void run(() => api.cancelExchangeOrder(token, item.id), "Order cancelled and excess reservation released.")} />}</View>)}
      </>}
      {tab === "recurring" && <>
        <View style={styles.panel}><Text style={styles.sectionTitle}>New recurring buy</Text>{field("USD amount", repeatAmount, setRepeatAmount, true)}<Button title="Create weekly schedule" disabled={busy} onPress={() => token && void run(() => api.createRecurringBuy(token, { market, amountMinor: Math.round(Number(repeatAmount) * 100).toString(), cadence: "weekly" }), "Recurring buy created.")} /></View>
        {recurring.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.market} · {money(item.amountMinor)} · {item.cadence}</Text><Text style={styles.muted}>{item.status} · next {new Date(item.nextRunAt).toLocaleString()}</Text>{item.status !== "cancelled" && <Button title={item.status === "active" ? "Pause" : item.status === "paused" ? "Resume" : "Cancel"} secondary disabled={busy} onPress={() => token && void run(() => api.updateRecurringBuy(token, item.id, item.status === "active" ? "pause" : item.status === "paused" ? "resume" : "cancel"), "Schedule updated.")} />}</View>)}
      </>}
      {tab === "institutional" && <>
        <View style={styles.panel}><Text style={styles.sectionTitle}>Open derivative · {market}</Text><View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Long" secondary={derivativeSide !== "long"} onPress={() => setDerivativeSide("long")} /><Button title="Short" secondary={derivativeSide !== "short"} onPress={() => setDerivativeSide("short")} /></View>{field("Quantity", quantity, setQuantity, true)}{field("Leverage", leverage, setLeverage, true)}<View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Perpetual" secondary={instrument !== "perpetual"} onPress={() => setInstrument("perpetual")} /><Button title="Dated future" secondary={instrument !== "dated_future"} onPress={() => setInstrument("dated_future")} /></View>{instrument === "dated_future" && field("Expiry RFC3339", derivativeExpiry, setDerivativeExpiry)}<Button title="Open with step-up" disabled={busy} onPress={() => token && void run(() => api.openDerivative(token, { market, side: derivativeSide, quantityAtomic: atomic(quantity), leverage: Number(leverage), instrumentType: instrument, expiryAt: instrument === "dated_future" ? derivativeExpiry : "", idempotencyKey: requestID() }), "Sandbox derivative position opened.")} /></View>
        {derivatives.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.market} · {item.side} · {item.leverage}×</Text><Text style={styles.muted}>{item.instrumentType.replace("_", " ")}{item.expiryAt ? ` · ${new Date(item.expiryAt).toLocaleString()}` : ""}</Text><Text style={styles.muted}>Margin {money(item.marginMinor)} · PnL {money(item.unrealizedPnlMinor)} · {item.status}</Text>{item.status === "open" && <Button title="Close position" secondary disabled={busy} onPress={() => token && void run(() => api.closeDerivative(token, item.id), "Position closed.")} />}</View>)}
        <View style={styles.panel}><Text style={styles.sectionTitle}>Open BTC-collateralized loan</Text>{field("BTC collateral", collateral, setCollateral, true)}{field("Principal USD", principal, setPrincipal, true)}<Button title="Open loan with step-up" disabled={busy} onPress={() => token && void run(() => api.openLoan(token, { collateralAsset: "BTC", collateralAtomic: atomic(collateral), principalMinor: Math.round(Number(principal) * 100).toString(), annualRateBps: 1200, idempotencyKey: requestID() }), "Sandbox loan opened.")} /></View>
        {loans.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{money(item.principalMinor)} · {item.collateralAsset}</Text><Text style={styles.muted}>Interest {money(item.interestMinor)} · LTV {item.currentLtvBps / 100}% · {item.status}</Text>{item.status === "open" && <Button title="Repay loan" secondary disabled={busy} onPress={() => token && void run(() => api.repayLoan(token, item.id), "Loan repaid and collateral released.")} />}</View>)}
        <View style={styles.panel}><Text style={styles.sectionTitle}>Stake ETH · sandbox yield</Text>{field("ETH amount", stakeAmount, setStakeAmount, true)}<Button title="Stake with step-up" disabled={busy} onPress={() => token && void run(() => api.stakeYield(token, { asset: "ETH", protocol: "sandbox-staking", amountAtomic: atomic(stakeAmount), annualRateBps: 500, idempotencyKey: requestID() }), "Sandbox yield position opened.")} /></View>
        {positions.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{decimal(item.amountAtomic)} {item.asset} · {item.status}</Text><Text style={styles.muted}>Rewards {decimal(item.rewardAtomic)} · {item.annualRateBps / 100}% annual rate</Text>{item.status === "active" && <Button title="Unstake" secondary disabled={busy} onPress={() => token && void run(() => api.unstakeYield(token, item.id), "Yield position unstaked.")} />}</View>)}
      </>}
    </>}
  </Screen>;
}
