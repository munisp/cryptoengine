import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Activity, ArrowDownUp, CalendarClock, ChartCandlestick, Landmark, ShieldAlert, TrendingUp } from "lucide-react";
import { formatUnits, parseUnits } from "ethers";
import type { DerivativePosition, ExchangeOrder, MarginLoan, Market, MarketStreamSnapshot, OrderBook, OrderRequest, RecurringBuy, Trade, YieldPosition } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime } from "../components/UI";

const atomic = (value: string) => parseUnits(value || "0", 8).toString();
const decimal = (value: string) => formatUnits(value || "0", 8);
const money = (value: string) => `$${(Number(value || "0") / 100).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
const activeOrder = (order: ExchangeOrder) => ["open", "partially_filled", "pending_trigger"].includes(order.status);
const scheduledOrder = (type: OrderRequest["orderType"]) => ["twap", "vwap", "pov", "adaptive", "basis"].includes(type);
const idempotency = () => `web-${crypto.randomUUID()}`;
const defaultExpiry = () => {
  const value = new Date(Date.now() + 30 * 86_400_000);
  value.setMinutes(value.getMinutes() - value.getTimezoneOffset());
  return value.toISOString().slice(0, 16);
};

export function ExchangePage() {
  const { token } = useAuth();
  const [tab, setTab] = useState<"spot" | "recurring" | "institutional">("spot");
  const [markets, setMarkets] = useState<Market[] | null>(null);
  const [market, setMarket] = useState("BTC-USD");
  const [book, setBook] = useState<OrderBook | null>(null);
  const [orders, setOrders] = useState<ExchangeOrder[]>([]);
  const [trades, setTrades] = useState<Trade[]>([]);
  const [recurring, setRecurring] = useState<RecurringBuy[]>([]);
  const [derivatives, setDerivatives] = useState<DerivativePosition[]>([]);
  const [loans, setLoans] = useState<MarginLoan[]>([]);
  const [positions, setPositions] = useState<YieldPosition[]>([]);
  const [order, setOrder] = useState({ side: "buy" as "buy" | "sell", type: "market" as OrderRequest["orderType"], quantity: "0.01", limit: "67000", stop: "60000", take: "72000", tif: "GTC" as OrderRequest["timeInForce"], slices: "4", interval: "60", participation: "1000", slippage: "50", basis: "0" });
  const [repeat, setRepeat] = useState({ amount: "25", cadence: "weekly" });
  const [derivative, setDerivative] = useState({ side: "long" as "long" | "short", quantity: "0.01", leverage: "2", instrument: "perpetual" as "perpetual" | "dated_future", expiry: defaultExpiry() });
  const [loan, setLoan] = useState({ asset: "BTC", collateral: "0.02", principal: "500", rate: "1200" });
  const [stake, setStake] = useState({ asset: "ETH", protocol: "sandbox-staking", amount: "0.1", rate: "500" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [streamStatus, setStreamStatus] = useState<"connecting" | "live" | "fallback">("connecting");
  const selected = markets?.find((item) => item.id === market);

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [m, o, t, r, d, l, y] = await Promise.all([api.markets(token), api.exchangeOrders(token), api.exchangeTrades(token), api.recurringBuys(token), api.derivativePositions(token), api.marginLoans(token), api.yieldPositions(token)]);
      setMarkets(m.items); setOrders(o.items); setTrades(t.items); setRecurring(r.items); setDerivatives(d.items); setLoans(l.items); setPositions(y.items); setError("");
    } catch (cause) { setMarkets([]); setError(cause instanceof Error ? cause.message : "Could not load exchange"); }
  }, [token]);
  const loadMarket = useCallback(async () => {
    if (!token) return;
    try { const [b, t] = await Promise.all([api.orderBook(token, market), api.exchangeTrades(token, market)]); setBook(b); setTrades(t.items); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load market data"); }
  }, [token, market]);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => { void loadMarket(); }, [loadMarket]);
  useEffect(() => {
    if (!token) return;
    let disposed = false;
    let socket: WebSocket | null = null;
    let retry: number | undefined;
    let attempts = 0;
    let lastSequence = 0;
    const scheduleReconnect = () => {
      if (disposed) return;
      const delay = Math.min(5000, 500 * 2 ** Math.min(attempts, 4));
      attempts += 1;
      retry = window.setTimeout(() => void connect(), delay);
    };
    const connect = async () => {
      if (disposed) return;
      setStreamStatus("connecting");
      try {
        const grant = await api.exchangeStreamTicket(token, market);
        if (disposed) return;
        socket = new WebSocket(api.exchangeStreamURL(market, grant.ticket));
        socket.onopen = () => {
          if (disposed) return;
          attempts = 0;
          lastSequence = 0;
          setStreamStatus("live");
        };
        socket.onmessage = (event) => {
          if (disposed) return;
          try {
            const update = JSON.parse(String(event.data)) as MarketStreamSnapshot;
            if (update.type !== "snapshot" || update.marketId !== market || update.sequence <= lastSequence) return;
            lastSequence = update.sequence;
            setBook(update.book);
            setTrades(update.trades);
            setMarkets((current) => current?.map((item) => item.id === update.marketId ? update.market : item) ?? current);
          } catch {
            socket?.close();
          }
        };
        socket.onerror = () => { if (!disposed) setStreamStatus("fallback"); };
        socket.onclose = () => {
          if (disposed) return;
          setStreamStatus("fallback");
          scheduleReconnect();
        };
      } catch {
        if (!disposed) {
          setStreamStatus("fallback");
          scheduleReconnect();
        }
      }
    };
    void connect();
    return () => {
      disposed = true;
      if (retry !== undefined) window.clearTimeout(retry);
      socket?.close();
    };
  }, [token, market]);
  useEffect(() => {
    if (streamStatus === "live") return;
    const fallback = window.setInterval(() => void loadMarket(), 5000);
    return () => window.clearInterval(fallback);
  }, [streamStatus, loadMarket]);
  useEffect(() => { if (selected) setOrder((current) => ({ ...current, limit: decimal(selected.bestAskTicks || selected.priceTicks) })); }, [selected]);

  const run = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true); setError(""); setNotice("");
    try { await action(); setNotice(message); await Promise.all([load(), loadMarket()]); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Exchange request failed"); }
    finally { setBusy(false); }
  };
  const place = (event: FormEvent) => {
    event.preventDefault();
    if (!token) return;
    try {
      const input: OrderRequest = {
      market, side: order.side, orderType: order.type, quantityAtomic: atomic(order.quantity),
      limitPriceTicks: ["limit", "stop_limit", "bracket"].includes(order.type) ? atomic(order.limit) : "0",
      stopPriceTicks: ["stop_limit", "bracket"].includes(order.type) ? atomic(order.stop) : "0",
      takeProfitTicks: order.type === "bracket" ? atomic(order.take) : "0",
      timeInForce: order.type === "market" ? "IOC" : order.tif,
      twapSlices: scheduledOrder(order.type) ? Number(order.slices) : 0,
      twapIntervalSeconds: scheduledOrder(order.type) ? Number(order.interval) : 0,
      participationBps: order.type === "pov" ? Number(order.participation) : 0,
      maxSlippageBps: order.type === "adaptive" ? Number(order.slippage) : 0,
      basisOffsetTicks: order.type === "basis" ? atomic(order.basis) : "0",
      clientOrderId: idempotency(),
    };
      void run(() => api.placeExchangeOrder(token, input), `${order.type.replace("_", " ")} order accepted with exact reservations.`);
    } catch { setError("Enter valid positive decimal quantities and prices"); }
  };

  return <div className="page-stack"><PageHeader title="Exchange" description="Persistent price-time matching, exact ledger settlement, advanced orders, recurring buys, and launch-controlled institutional products." />
    <div className="risk-note"><ShieldAlert size={20} /><span>{selected?.providerMode === "live" ? "Live provider mode is reported by the market source. Review execution and product authorization before trading." : "Sandbox market data and liquidity are simulated. Derivatives, lending, and yield are disabled by default and are not regulated production offerings."}</span></div>
    <div className="command-chips">{(["spot", "recurring", "institutional"] as const).map((item) => <button key={item} className={tab === item ? "button primary" : "button secondary"} onClick={() => setTab(item)}>{item === "spot" ? <ChartCandlestick size={17} /> : item === "recurring" ? <CalendarClock size={17} /> : <TrendingUp size={17} />}{item[0]?.toUpperCase() + item.slice(1)}</button>)}</div>
    {!markets ? <Loading label="Loading exchange markets" /> : <>
      <section className="panel-form"><div className="field-grid"><label>Market<select value={market} onChange={(event) => setMarket(event.target.value)}>{markets.map((item) => <option key={item.id} value={item.id}>{item.id}</option>)}</select></label><div><span className="section-label">REFERENCE / BEST BID / BEST ASK</span><h2>{selected ? `${decimal(selected.priceTicks)} · ${decimal(selected.bestBidTicks)} · ${decimal(selected.bestAskTicks)}` : "—"}</h2><small>{selected?.source} · sequence {selected?.sequence} · {streamStatus === "live" ? "live stream" : streamStatus === "connecting" ? "connecting live stream" : "REST fallback"}</small></div></div></section>
      {tab === "spot" && <>
        <div className="workspace-grid"><section className="workspace-main"><form className="rail-form" onSubmit={place}><p className="section-label">SPOT ORDER</p><h2>Place an exact order</h2><div className="field-grid"><label>Side<select value={order.side} onChange={(e) => setOrder({ ...order, side: e.target.value as "buy" | "sell" })}><option value="buy">Buy</option><option value="sell">Sell</option></select></label><label>Type<select value={order.type} onChange={(e) => setOrder({ ...order, type: e.target.value as OrderRequest["orderType"] })}><option value="market">Market</option><option value="limit">Limit</option><option value="stop_limit">Stop-limit</option><option value="bracket">Bracket / OCO</option><option value="twap">TWAP</option><option value="vwap">VWAP</option><option value="pov">POV participation</option><option value="adaptive">Adaptive</option><option value="basis">Basis</option></select></label></div>
          <label>Quantity ({selected?.baseAsset})<input required inputMode="decimal" value={order.quantity} onChange={(e) => setOrder({ ...order, quantity: e.target.value })} /></label>
          {order.type !== "market" && !scheduledOrder(order.type) && <label>{order.type === "bracket" ? "Entry limit" : "Limit"} price<input required inputMode="decimal" value={order.limit} onChange={(e) => setOrder({ ...order, limit: e.target.value })} /></label>}
          {["stop_limit", "bracket"].includes(order.type) && <label>Stop price<input required inputMode="decimal" value={order.stop} onChange={(e) => setOrder({ ...order, stop: e.target.value })} /></label>}
          {order.type === "bracket" && <label>Take-profit price<input required inputMode="decimal" value={order.take} onChange={(e) => setOrder({ ...order, take: e.target.value })} /></label>}
          {scheduledOrder(order.type) && <><div className="field-grid"><label>Slices<input type="number" min="2" max="100" value={order.slices} onChange={(e) => setOrder({ ...order, slices: e.target.value })} /></label><label>Interval seconds<input type="number" min="1" max="86400" value={order.interval} onChange={(e) => setOrder({ ...order, interval: e.target.value })} /></label></div>{order.type === "pov" && <label>Participation basis points<input type="number" min="1" max="5000" value={order.participation} onChange={(e) => setOrder({ ...order, participation: e.target.value })} /></label>}{order.type === "adaptive" && <label>Maximum slippage basis points<input type="number" min="1" max="1000" value={order.slippage} onChange={(e) => setOrder({ ...order, slippage: e.target.value })} /></label>}{order.type === "basis" && <label>Signed price offset<input inputMode="decimal" value={order.basis} onChange={(e) => setOrder({ ...order, basis: e.target.value })} /></label>}</>}
          {order.type !== "market" && !scheduledOrder(order.type) && <label>Time in force<select value={order.tif} onChange={(e) => setOrder({ ...order, tif: e.target.value as OrderRequest["timeInForce"] })}><option>GTC</option><option>IOC</option><option>FOK</option><option>GTD</option></select></label>}
          <button className="button primary wide" disabled={busy}><ArrowDownUp size={17} />{busy ? "Submitting…" : `${order.side} ${selected?.baseAsset}`}</button>
        </form></section><aside className="workspace-rail"><div className="rail-form"><p className="section-label">ORDER BOOK</p><h2>Aggregated depth</h2><div className="metric-list"><div><dt>Side</dt><dd>Price · quantity · orders</dd></div>{book?.asks.slice(0, 5).reverse().map((level) => <div key={`a${level.priceTicks}`}><dt>Ask</dt><dd>{decimal(level.priceTicks)} · {decimal(level.quantityAtomic)} · {level.orderCount}</dd></div>)}{book?.bids.slice(0, 5).map((level) => <div key={`b${level.priceTicks}`}><dt>Bid</dt><dd>{decimal(level.priceTicks)} · {decimal(level.quantityAtomic)} · {level.orderCount}</dd></div>)}</div></div></aside></div>
        <section><div className="section-heading section-spaced"><div><p className="section-label">ORDERS</p><h2>Persistent order history</h2></div></div>{orders.length === 0 ? <EmptyState title="No orders" detail="Accepted orders and immutable execution states will appear here." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Order</th><th>Quantity</th><th>Execution</th><th>Status</th><th>Action</th></tr></thead><tbody>{orders.map((item) => <tr key={item.id}><td><strong>{item.market} · {item.side} · {item.orderType}</strong><small>{dateTime(item.createdAt)} · {item.clientOrderId}</small></td><td>{decimal(item.quantityAtomic)}<small>Remaining {decimal(item.remainingAtomic)}</small></td><td>{money(item.filledQuoteMinor)}<small>{item.limitPriceTicks !== "0" ? `Limit ${decimal(item.limitPriceTicks)}` : item.timeInForce}</small></td><td><StatusPill status={item.status} /></td><td>{activeOrder(item) && <button className="table-action" disabled={busy} onClick={() => token && void run(() => api.cancelExchangeOrder(token, item.id), "Order cancelled and excess reservation released.")}>Cancel</button>}</td></tr>)}</tbody></table></div>}</section>
        <section><div className="section-heading section-spaced"><div><p className="section-label">TRADES</p><h2>{market} executions</h2></div></div><div className="data-table-wrap"><table className="data-table"><thead><tr><th>Time</th><th>Price</th><th>Quantity</th><th>Quote</th></tr></thead><tbody>{trades.map((trade) => <tr key={trade.id}><td>{dateTime(trade.createdAt)}</td><td>{decimal(trade.priceTicks)}</td><td>{decimal(trade.quantityAtomic)}</td><td>{money(trade.quoteMinor)}</td></tr>)}</tbody></table></div></section>
      </>}
      {tab === "recurring" && <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">AUTOMATED PURCHASES</p><h2>Recurring buys</h2></div></div>{recurring.length === 0 ? <EmptyState title="No recurring buys" detail="Create a schedule to execute market buys against sandbox liquidity." /> : <div className="wallet-list">{recurring.map((item) => <article className="wallet-row" key={item.id}><div className="wallet-icon"><CalendarClock size={20} /></div><div><h3>{item.market} · {money(item.amountMinor)}</h3><p>{item.cadence} · next {dateTime(item.nextRunAt)}</p></div><div><StatusPill status={item.status} />{item.status !== "cancelled" && <button className="table-action" disabled={busy} onClick={() => token && void run(() => api.updateRecurringBuy(token, item.id, item.status === "active" ? "pause" : item.status === "paused" ? "resume" : "cancel"), "Recurring schedule updated.")}>{item.status === "active" ? "Pause" : item.status === "paused" ? "Resume" : "Cancel"}</button>}</div></article>)}</div>}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={(e) => { e.preventDefault(); if (token) void run(() => api.createRecurringBuy(token, { market, amountMinor: Math.round(Number(repeat.amount) * 100).toString(), cadence: repeat.cadence }), "Recurring buy created; the scheduler executes due purchases."); }}><p className="section-label">NEW SCHEDULE</p><h2>Automate {market}</h2><label>USD amount<input inputMode="decimal" min="1" value={repeat.amount} onChange={(e) => setRepeat({ ...repeat, amount: e.target.value })} required /></label><label>Cadence<select value={repeat.cadence} onChange={(e) => setRepeat({ ...repeat, cadence: e.target.value })}><option>daily</option><option>weekly</option><option>monthly</option></select></label><button className="button primary wide" disabled={busy}>Create recurring buy</button></form></aside></div>}
      {tab === "institutional" && <>
        <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">DERIVATIVES</p><h2>Margin positions</h2></div></div>{derivatives.length === 0 ? <EmptyState title="No derivative positions" detail="Opening requires the derivatives launch flag and step-up verification." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Market</th><th>Margin</th><th>Entry / mark</th><th>PNL</th><th>Action</th></tr></thead><tbody>{derivatives.map((item) => <tr key={item.id}><td><strong>{item.market} · {item.side} · {item.leverage}×</strong><small>Liquidation {decimal(item.liquidationPriceTicks)}</small></td><td>{money(item.marginMinor)}</td><td>{decimal(item.entryPriceTicks)}<small>{decimal(item.markPriceTicks)}</small></td><td>{money(item.unrealizedPnlMinor)}<StatusPill status={item.status} /></td><td>{item.status === "open" && <button className="table-action" onClick={() => token && void run(() => api.closeDerivative(token, item.id), "Position closed with exact PnL settlement.")}>Close</button>}</td></tr>)}</tbody></table></div>}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={(e) => { e.preventDefault(); if (token) void run(() => api.openDerivative(token, { market, side: derivative.side, quantityAtomic: atomic(derivative.quantity), leverage: Number(derivative.leverage), instrumentType: derivative.instrument, expiryAt: derivative.instrument === "dated_future" ? new Date(derivative.expiry).toISOString() : "", idempotencyKey: idempotency() }), "Derivative position opened in the sandbox risk engine."); }}><p className="section-label">HIGH-RISK SANDBOX</p><h2>Open leveraged position</h2><label>Side<select value={derivative.side} onChange={(e) => setDerivative({ ...derivative, side: e.target.value as "long" | "short" })}><option>long</option><option>short</option></select></label><label>Quantity<input inputMode="decimal" value={derivative.quantity} onChange={(e) => setDerivative({ ...derivative, quantity: e.target.value })} /></label><label>Leverage<input type="number" min="1" max="20" value={derivative.leverage} onChange={(e) => setDerivative({ ...derivative, leverage: e.target.value })} /></label><label>Instrument<select value={derivative.instrument} onChange={(e) => setDerivative({ ...derivative, instrument: e.target.value as "perpetual" | "dated_future" })}><option value="perpetual">Perpetual</option><option value="dated_future">Dated future</option></select></label>{derivative.instrument === "dated_future" && <label>Expiry<input required type="datetime-local" value={derivative.expiry} onChange={(e) => setDerivative({ ...derivative, expiry: e.target.value })} /></label>}<button className="button primary wide" disabled={busy}>Open with step-up</button></form></aside></div>
        <div className="workspace-grid section-spaced"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">COLLATERALIZED LENDING</p><h2>Margin loans</h2></div></div>{loans.map((item) => <article className="wallet-row" key={item.id}><div className="wallet-icon"><Landmark size={20} /></div><div><h3>{money(item.principalMinor)} · {item.collateralAsset}</h3><p>Collateral {decimal(item.collateralAtomic)} · interest {money(item.interestMinor)} · LTV {item.currentLtvBps / 100}%</p></div><div><StatusPill status={item.status} />{item.status === "open" && <button className="table-action" onClick={() => token && void run(() => api.repayLoan(token, item.id), "Loan repaid and collateral released.")}>Repay</button>}</div></article>)}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={(e) => { e.preventDefault(); if (token) void run(() => api.openLoan(token, { collateralAsset: loan.asset, collateralAtomic: atomic(loan.collateral), principalMinor: Math.round(Number(loan.principal) * 100).toString(), annualRateBps: Number(loan.rate), idempotencyKey: idempotency() }), "Collateralized loan opened with exact principal and collateral posting."); }}><p className="section-label">HIGH-RISK SANDBOX</p><h2>Open a loan</h2><label>Collateral asset<select value={loan.asset} onChange={(e) => setLoan({ ...loan, asset: e.target.value })}>{["BTC", "ETH", "SOL", "LTC", "XRP", "TRX"].map((asset) => <option key={asset}>{asset}</option>)}</select></label><label>Collateral amount<input inputMode="decimal" value={loan.collateral} onChange={(e) => setLoan({ ...loan, collateral: e.target.value })} /></label><label>Principal USD<input inputMode="decimal" value={loan.principal} onChange={(e) => setLoan({ ...loan, principal: e.target.value })} /></label><label>Annual rate BPS<input type="number" value={loan.rate} onChange={(e) => setLoan({ ...loan, rate: e.target.value })} /></label><button className="button primary wide" disabled={busy}>Open with step-up</button></form></aside></div>
        <div className="workspace-grid section-spaced"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">VARIABLE-RATE YIELD</p><h2>Yield positions</h2></div></div>{positions.map((item) => <article className="wallet-row" key={item.id}><div className="wallet-icon"><Activity size={20} /></div><div><h3>{decimal(item.amountAtomic)} {item.asset}</h3><p>{item.protocol} · rewards {decimal(item.rewardAtomic)} · {item.annualRateBps / 100}% annual rate</p></div><div><StatusPill status={item.status} />{item.status === "active" && <button className="table-action" onClick={() => token && void run(() => api.unstakeYield(token, item.id), "Yield position unstaked with accrued rewards.")}>Unstake</button>}</div></article>)}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={(e) => { e.preventDefault(); if (token) void run(() => api.stakeYield(token, { asset: stake.asset, protocol: stake.protocol, amountAtomic: atomic(stake.amount), annualRateBps: Number(stake.rate), idempotencyKey: idempotency() }), "Yield position opened in the sandbox rewards engine."); }}><p className="section-label">HIGH-RISK SANDBOX</p><h2>Stake assets</h2><label>Asset<select value={stake.asset} onChange={(e) => setStake({ ...stake, asset: e.target.value })}>{["BTC", "ETH", "SOL", "LTC", "XRP", "TRX", "USDC", "USDT"].map((asset) => <option key={asset}>{asset}</option>)}</select></label><label>Protocol<input value={stake.protocol} onChange={(e) => setStake({ ...stake, protocol: e.target.value })} /></label><label>Amount<input inputMode="decimal" value={stake.amount} onChange={(e) => setStake({ ...stake, amount: e.target.value })} /></label><label>Annual rate BPS<input type="number" value={stake.rate} onChange={(e) => setStake({ ...stake, rate: e.target.value })} /></label><button className="button primary wide" disabled={busy}>Stake with step-up</button></form></aside></div>
      </>}
    </>}
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
