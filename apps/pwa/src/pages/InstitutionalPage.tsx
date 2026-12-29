import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Activity, ArrowDownUp, Check, Network, ShieldAlert, TrendingUp } from "lucide-react";
import { formatUnits, parseUnits } from "ethers";
import type { DerivativePosition, InstitutionalRFQ, Market, MarketStreamSnapshot, OptionPosition, PortfolioMarginSnapshot } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime, money, signedMoney, toMinor } from "../components/UI";

const atomic = (value: string) => parseUnits(value || "0", 8).toString();
const decimal = (value: string) => formatUnits(value || "0", 8);
const idempotency = () => `web-${crypto.randomUUID()}`;
const futureLocal = (days: number) => {
  const value = new Date(Date.now() + days * 86_400_000);
  value.setMinutes(value.getMinutes() - value.getTimezoneOffset());
  return value.toISOString().slice(0, 16);
};
const rfc3339 = (value: string) => new Date(value).toISOString();

export function InstitutionalPage() {
  const { token } = useAuth();
  const [markets, setMarkets] = useState<Market[] | null>(null);
  const [market, setMarket] = useState("BTC-USD");
  const [portfolio, setPortfolio] = useState<PortfolioMarginSnapshot | null>(null);
  const [derivatives, setDerivatives] = useState<DerivativePosition[]>([]);
  const [options, setOptions] = useState<OptionPosition[]>([]);
  const [rfqs, setRFQs] = useState<InstitutionalRFQ[]>([]);
  const [snapshot, setSnapshot] = useState<MarketStreamSnapshot | null>(null);
  const [derivative, setDerivative] = useState({ side: "long" as "long" | "short", instrument: "perpetual" as "perpetual" | "dated_future", quantity: "0.01", leverage: "2", expiry: futureLocal(30) });
  const [option, setOption] = useState({ type: "call" as "call" | "put", quantity: "0.01", strike: "67000", premium: "100", expiry: futureLocal(30) });
  const [rfq, setRFQ] = useState({ side: "buy" as "buy" | "sell", quantity: "0.1" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const selected = markets?.find((item) => item.id === market);

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [m, p, d, o, r] = await Promise.all([
        api.markets(token), api.portfolioMargin(token), api.derivativePositions(token), api.optionPositions(token), api.rfqs(token),
      ]);
      setMarkets(m.items); setPortfolio(p); setDerivatives(d.items); setOptions(o.items); setRFQs(r.items); setError("");
    } catch (cause) {
      setMarkets([]);
      setError(cause instanceof Error ? cause.message : "Could not load institutional products");
    }
  }, [token]);

  const loadDirect = useCallback(async () => {
    try { setSnapshot(await api.directSnapshot(market)); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Direct market snapshot failed"); }
  }, [market]);

  useEffect(() => { void load(); }, [load]);
  useEffect(() => { void loadDirect(); }, [loadDirect]);
  useEffect(() => {
    if (selected) setOption((current) => ({ ...current, strike: decimal(selected.priceTicks) }));
  }, [selected]);

  const run = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true); setError(""); setNotice("");
    try { await action(); setNotice(message); await Promise.all([load(), loadDirect()]); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Institutional request failed"); }
    finally { setBusy(false); }
  };

  const openDerivative = (event: FormEvent) => {
    event.preventDefault();
    if (!token) return;
    try {
      void run(() => api.openDerivative(token, {
        market, side: derivative.side, quantityAtomic: atomic(derivative.quantity), leverage: Number(derivative.leverage),
        instrumentType: derivative.instrument, expiryAt: derivative.instrument === "dated_future" ? rfc3339(derivative.expiry) : "", idempotencyKey: idempotency(),
      }), "Derivative opened with unified-margin capacity checks.");
    } catch { setError("Enter a valid quantity, leverage, and future expiry"); }
  };

  const openOption = (event: FormEvent) => {
    event.preventDefault();
    if (!token) return;
    try {
      void run(() => api.openOption(token, {
        market, optionType: option.type, quantityAtomic: atomic(option.quantity), strikePriceTicks: atomic(option.strike),
        maxPremiumMinor: toMinor(option.premium), expiryAt: rfc3339(option.expiry), idempotencyKey: idempotency(),
      }), "European option opened with an exact premium reservation.");
    } catch { setError("Enter a valid option quantity, strike, premium limit, and future expiry"); }
  };

  const createRFQ = (event: FormEvent) => {
    event.preventDefault();
    if (!token) return;
    try { void run(() => api.createRFQ(token, { market, side: rfq.side, quantityAtomic: atomic(rfq.quantity), idempotencyKey: idempotency() }), "RFQ candidates ranked by exact executable total."); }
    catch { setError("Enter a valid RFQ quantity"); }
  };

  if (!markets) return <Loading label="Loading institutional workspace" />;
  return <div className="page-stack">
    <PageHeader title="Institutional workspace" description="Unified portfolio margin, perpetual and dated futures, European options, competitive RFQs, and direct sequence-aware market data." />
    <div className="risk-note"><ShieldAlert size={20} /><span>Sandbox liquidity, option underwriting, and RFQ candidates are simulated. Products remain launch-flag and step-up controlled; live liquidity, qualified custody, and regulatory authorization are not implied.</span></div>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}

    <section className="panel-form"><div className="field-grid"><label>Market<select value={market} onChange={(event) => setMarket(event.target.value)}>{markets.map((item) => <option key={item.id} value={item.id}>{item.id}</option>)}</select></label><div><span className="section-label">DIRECT FEED SNAPSHOT</span><h2>{snapshot ? `${decimal(snapshot.market.priceTicks)} · sequence ${snapshot.sequence}` : "Loading snapshot"}</h2><small>{snapshot ? `${snapshot.market.source} · ${snapshot.market.providerMode} · ${dateTime(snapshot.market.observedAt)}` : "Unauthenticated public market data"}</small></div></div><button className="button secondary" disabled={busy} onClick={() => void loadDirect()}><Network size={17} />Refresh direct snapshot</button></section>

    <section><div className="section-heading"><div><p className="section-label">UNIFIED PORTFOLIO</p><h2>Cross-product margin</h2></div>{portfolio && <button className={portfolio.enabled ? "button secondary" : "button primary"} disabled={busy} onClick={() => token && void run(() => api.configurePortfolioMargin(token, !portfolio.enabled), `Portfolio margin ${portfolio.enabled ? "disabled" : "enabled"}.`)}>{portfolio.enabled ? "Disable offsets" : "Enable hedged offsets"}</button>}</div>
      {portfolio ? <div className="metric-strip institutional-metrics"><div><span>Unified equity</span><strong>{signedMoney(portfolio.equityMinor)}</strong><small>Cash, collateral, debt and unrealized PnL</small></div><div><span>Available margin</span><strong>{money(portfolio.availableMarginMinor)}</strong><small>{portfolio.maintenanceHealthy ? "Above maintenance" : "Maintenance breached"}</small></div><div><span>Initial requirement</span><strong>{money(portfolio.initialRequirementMinor)}</strong><small>Hedged offsets {portfolio.enabled ? "active" : "inactive"}</small></div><div><span>Maintenance</span><strong>{money(portfolio.maintenanceRequirementMinor)}</strong><small>Unrealized PnL {signedMoney(portfolio.unrealizedPnlMinor)}</small></div></div> : <EmptyState title="Portfolio snapshot unavailable" detail="Load the workspace again after the institutional migration is applied." />}
    </section>

    <div className="workspace-grid section-spaced"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">FUTURES</p><h2>Derivative positions</h2></div></div>{derivatives.length === 0 ? <EmptyState title="No futures positions" detail="Open a perpetual or dated future with step-up verification." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Instrument</th><th>Margin</th><th>Entry / mark</th><th>PnL</th><th>Action</th></tr></thead><tbody>{derivatives.map((item) => <tr key={item.id}><td><strong>{item.market} · {item.side} · {item.leverage}×</strong><small>{item.instrumentType.replace("_", " ")}{item.expiryAt ? ` · expires ${dateTime(item.expiryAt)}` : ""}</small></td><td>{money(item.marginMinor)}<small>Maintenance {money(item.maintenanceMinor)}</small></td><td>{decimal(item.entryPriceTicks)}<small>{decimal(item.markPriceTicks)}</small></td><td>{signedMoney(item.unrealizedPnlMinor)}<StatusPill status={item.status} /></td><td>{item.status === "open" && <button className="table-action" disabled={busy} onClick={() => token && void run(() => api.closeDerivative(token, item.id), "Position closed with exact PnL settlement.")}>Close</button>}</td></tr>)}</tbody></table></div>}</section>
      <aside className="workspace-rail"><form className="rail-form" onSubmit={openDerivative}><p className="section-label">HIGH-RISK SANDBOX</p><h2>Open a future</h2><div className="field-grid"><label>Side<select value={derivative.side} onChange={(event) => setDerivative({ ...derivative, side: event.target.value as "long" | "short" })}><option value="long">Long</option><option value="short">Short</option></select></label><label>Instrument<select value={derivative.instrument} onChange={(event) => setDerivative({ ...derivative, instrument: event.target.value as "perpetual" | "dated_future" })}><option value="perpetual">Perpetual</option><option value="dated_future">Dated future</option></select></label></div><label>Quantity<input required inputMode="decimal" value={derivative.quantity} onChange={(event) => setDerivative({ ...derivative, quantity: event.target.value })} /></label><label>Leverage<input type="number" min="1" max="20" value={derivative.leverage} onChange={(event) => setDerivative({ ...derivative, leverage: event.target.value })} /></label>{derivative.instrument === "dated_future" && <label>Expiry<input required type="datetime-local" value={derivative.expiry} onChange={(event) => setDerivative({ ...derivative, expiry: event.target.value })} /></label>}<button className="button primary wide" disabled={busy}><TrendingUp size={17} />Open with step-up</button></form></aside>
    </div>

    <div className="workspace-grid section-spaced"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">EUROPEAN OPTIONS</p><h2>Long calls and puts</h2></div></div>{options.length === 0 ? <EmptyState title="No option positions" detail="Long European options settle automatically at expiry using intrinsic value." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Contract</th><th>Strike / mark</th><th>Premium</th><th>Payoff</th><th>Status</th></tr></thead><tbody>{options.map((item) => <tr key={item.id}><td><strong>{item.market} · {item.optionType}</strong><small>{decimal(item.quantityAtomic)} · expires {dateTime(item.expiryAt)}</small></td><td>{decimal(item.strikePriceTicks)}<small>{decimal(item.markPriceTicks)}</small></td><td>{money(item.premiumMinor)}</td><td>{money(item.status === "expired" ? item.settledPayoffMinor : item.currentPayoffMinor)}<small>{item.status === "expired" ? "Settled" : "Current intrinsic"}</small></td><td><StatusPill status={item.status} /></td></tr>)}</tbody></table></div>}</section>
      <aside className="workspace-rail"><form className="rail-form" onSubmit={openOption}><p className="section-label">EXACT INTRINSIC SETTLEMENT</p><h2>Buy a European option</h2><label>Type<select value={option.type} onChange={(event) => setOption({ ...option, type: event.target.value as "call" | "put" })}><option value="call">Long call</option><option value="put">Long put</option></select></label><label>Quantity<input required inputMode="decimal" value={option.quantity} onChange={(event) => setOption({ ...option, quantity: event.target.value })} /></label><label>Strike price<input required inputMode="decimal" value={option.strike} onChange={(event) => setOption({ ...option, strike: event.target.value })} /></label><label>Maximum premium USD<input required inputMode="decimal" value={option.premium} onChange={(event) => setOption({ ...option, premium: event.target.value })} /></label><label>Expiry<input required type="datetime-local" value={option.expiry} onChange={(event) => setOption({ ...option, expiry: event.target.value })} /></label><button className="button primary wide" disabled={busy}><Activity size={17} />Open with step-up</button></form></aside>
    </div>

    <div className="workspace-grid section-spaced"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">REQUEST FOR QUOTE</p><h2>Executable candidate ranking</h2></div></div>{rfqs.length === 0 ? <EmptyState title="No RFQs" detail="Request a 30-second sandbox quote to compare three simulated liquidity candidates." /> : rfqs.map((item) => <article className="rail-form section-spaced" key={item.id}><div className="section-heading"><div><h3>{item.market} · {item.side} · {decimal(item.quantityAtomic)}</h3><p>Winner {item.winningProvider} · expires {dateTime(item.expiresAt)}</p></div><StatusPill status={item.status} /></div><div className="data-table-wrap"><table className="data-table"><thead><tr><th>Candidate</th><th>Price</th><th>Fee</th><th>Total</th></tr></thead><tbody>{item.candidates.map((candidate) => <tr key={candidate.provider}><td>{candidate.provider}{candidate.provider === item.winningProvider && <Check size={15} aria-label="Winning candidate" />}</td><td>{decimal(candidate.priceTicks)}</td><td>{money(candidate.feeMinor)}</td><td>{money(candidate.totalMinor)}</td></tr>)}</tbody></table></div>{item.status === "open" && <button className="button primary" disabled={busy} onClick={() => token && void run(() => api.acceptRFQ(token, item.id), "RFQ accepted and executed through the real order book.")}><ArrowDownUp size={17} />Accept winning quote</button>}{item.orderId && <small>Execution order {item.orderId}</small>}</article>)}</section>
      <aside className="workspace-rail"><form className="rail-form" onSubmit={createRFQ}><p className="section-label">30-SECOND SANDBOX QUOTE</p><h2>Request competitive prices</h2><label>Side<select value={rfq.side} onChange={(event) => setRFQ({ ...rfq, side: event.target.value as "buy" | "sell" })}><option value="buy">Buy</option><option value="sell">Sell</option></select></label><label>Quantity<input required inputMode="decimal" value={rfq.quantity} onChange={(event) => setRFQ({ ...rfq, quantity: event.target.value })} /></label><button className="button primary wide" disabled={busy}>Request quotes with step-up</button></form></aside>
    </div>
  </div>;
}
