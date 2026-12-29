import { useCallback, useEffect, useState } from "react";
import { CreditCard, Plus, RefreshCw, Snowflake } from "lucide-react";
import type { Card, CardAuthorization, CardDispute } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime, money, toMinor } from "../components/UI";

export function CardsPage() {
  const { token, user } = useAuth();
  const [cards, setCards] = useState<Card[] | null>(null);
  const [authorizations, setAuthorizations] = useState<CardAuthorization[]>([]);
  const [disputes, setDisputes] = useState<CardDispute[]>([]);
  const [selected, setSelected] = useState("");
  const [kind, setKind] = useState("virtual");
  const [network, setNetwork] = useState("visa");
  const [spend, setSpend] = useState("100.00");
  const [daily, setDaily] = useState("500.00");
  const [merchant, setMerchant] = useState("Sandbox Market");
  const [category, setCategory] = useState("5411");
  const [authAmount, setAuthAmount] = useState("25.00");
  const [authOnline, setAuthOnline] = useState(true);
  const [dispute, setDispute] = useState({ authorizationId: "", amount: "25.00", reason: "Goods or services not received", provisionalCredit: false });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [cardResult, authResult, disputeResult] = await Promise.all([api.cards(token), api.cardAuthorizations(token), api.cardDisputes(token)]);
      setCards(cardResult.items); setAuthorizations(authResult.items); setDisputes(disputeResult.items);
      setSelected((current) => current || cardResult.items[0]?.id || "");
      setDispute((current) => ({ ...current, authorizationId: current.authorizationId || authResult.items.find((item) => item.status === "cleared")?.id || "" }));
      setError("");
    } catch (cause) { setCards([]); setError(cause instanceof Error ? cause.message : "Could not load cards"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);
  const card = cards?.find((item) => item.id === selected);
  const cleared = authorizations.filter((item) => item.status === "cleared");

  const issue = async (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const issued = await api.issueCard(token, { kind, network, spendLimitMinor: toMinor(spend), dailyLimitMinor: toMinor(daily), idempotencyKey: crypto.randomUUID() });
      setSelected(issued.id); setNotice(`${issued.providerMode === "simulator" ? "Simulated" : "Live"} ${issued.kind} card ending ${issued.last4} issued without storing PAN data.`); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Card issuing failed"); } finally { setBusy(false); }
  };

  const saveControls = async (changes: Partial<Card>) => {
    if (!token || !card) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await api.updateCardControls(token, card.id, {
        status: changes.status ?? card.status, spendLimitMinor: card.spendLimitMinor, dailyLimitMinor: card.dailyLimitMinor,
        atmEnabled: changes.atmEnabled ?? card.atmEnabled, onlineEnabled: changes.onlineEnabled ?? card.onlineEnabled,
        internationalEnabled: changes.internationalEnabled ?? card.internationalEnabled,
      });
      setNotice("Issuer controls and local policy state updated."); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not update card controls"); } finally { setBusy(false); }
  };

  const authorize = async (event: React.FormEvent) => {
    event.preventDefault(); if (!token || !card) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await api.authorizeCard(token, card.id, { merchantName: merchant, merchantCategory: category, amountMinor: toMinor(authAmount), online: authOnline, atm: false, international: false, idempotencyKey: crypto.randomUUID() });
      setNotice(result.status === "approved" ? `Simulator approved ${money(result.amountMinor)} and placed an exact ledger hold.` : `Simulator declined: ${result.declineReason}. No hold was posted.`); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Authorization failed"); } finally { setBusy(false); }
  };

  const finalize = async (authorization: CardAuthorization, outcome: string) => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try { await api.finalizeCardAuthorization(token, authorization.id, outcome); setNotice(`Authorization ${outcome}; the original hold remains immutable.`); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not finalize authorization"); } finally { setBusy(false); }
  };

  const createDispute = async (event: React.FormEvent) => {
    event.preventDefault(); if (!token || !dispute.authorizationId) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await api.createCardDispute(token, { authorizationId: dispute.authorizationId, reason: dispute.reason, provisionalCredit: dispute.provisionalCredit, amountMinor: toMinor(dispute.amount), idempotencyKey: crypto.randomUUID() });
      setNotice(`Dispute ${result.id.slice(0, 8)} opened for ${money(result.amountMinor)}${result.provisionalCredit ? " with provisional credit" : " without an immediate credit"}.`); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not open dispute"); } finally { setBusy(false); }
  };

  const resolveDispute = async (item: CardDispute, outcome: "won" | "lost" | "withdrawn") => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await api.resolveCardDispute(token, item.id, outcome);
      setNotice(`Dispute marked ${result.status}. Any provisional credit correction was posted without mutating history.`); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not resolve dispute"); } finally { setBusy(false); }
  };

  if (!cards) return <Loading label="Loading cards and authorizations" />;
  const treasury = user?.roles.some((role) => role === "treasury" || role === "ops_admin");
  return <div className="page-stack">
    <PageHeader title="Cards & spend controls" description="Issue cards, reconcile authorization holds, and manage disputes with explicit provisional-credit accounting." action={<button className="button secondary" onClick={() => void load()}><RefreshCw size={17} />Refresh</button>} />
    <div className="workspace-grid"><section className="workspace-main">
      <div className="section-heading"><div><p className="section-label">CARD PORTFOLIO</p><h2>Issued cards</h2></div></div>
      {cards.length === 0 ? <EmptyState title="No cards issued" detail="Use the issuing form to create a sandbox card." /> : <div className="record-grid">{cards.map((item) => <button className={`record-card selectable ${selected === item.id ? "selected" : ""}`} key={item.id} onClick={() => setSelected(item.id)}><CreditCard size={22} /><div><h3>{item.kind} {item.network} ···· {item.last4}</h3><p>{money(item.spendLimitMinor)} per transaction · {money(item.dailyLimitMinor)} daily</p></div><div className="record-meta"><StatusPill status={item.status} /><span>{item.providerMode}</span></div></button>)}</div>}
      {card && <section className="control-band"><div><p className="section-label">ACTIVE CONTROLS</p><h3>Card ···· {card.last4}</h3></div><label className="check-row"><input type="checkbox" checked={card.atmEnabled} onChange={(event) => void saveControls({ atmEnabled: event.target.checked })} /><span>ATM</span></label><label className="check-row"><input type="checkbox" checked={card.onlineEnabled} onChange={(event) => void saveControls({ onlineEnabled: event.target.checked })} /><span>Online</span></label><label className="check-row"><input type="checkbox" checked={card.internationalEnabled} onChange={(event) => void saveControls({ internationalEnabled: event.target.checked })} /><span>International</span></label><button className="button secondary" disabled={busy || card.status === "cancelled"} onClick={() => void saveControls({ status: card.status === "frozen" ? "active" : "frozen" })}><Snowflake size={16} />{card.status === "frozen" ? "Unfreeze" : "Freeze"}</button></section>}
      <div className="section-heading section-spaced"><div><p className="section-label">AUTHORIZATION LEDGER</p><h2>Holds and final outcomes</h2></div></div>
      {authorizations.length === 0 ? <EmptyState title="No authorizations" detail="Run a sandbox authorization to validate hold behavior." /> : <div className="data-table-wrap"><table className="data-table responsive-table"><thead><tr><th>Merchant</th><th>Amount</th><th>Status</th><th>Treasury action</th></tr></thead><tbody>{authorizations.map((item) => <tr key={item.id}><td data-label="Merchant"><strong>{item.merchantName}</strong><small>MCC {item.merchantCategory} · {dateTime(item.createdAt)}</small></td><td data-label="Amount" className="money-cell">{money(item.amountMinor)}</td><td data-label="Status"><StatusPill status={item.status} />{item.declineReason && <small>{item.declineReason}</small>}</td><td data-label="Treasury action">{treasury && item.status === "approved" ? <div className="table-actions"><button onClick={() => void finalize(item, "cleared")}>Clear</button><button onClick={() => void finalize(item, "reversed")}>Reverse</button><button onClick={() => void finalize(item, "expired")}>Expire</button></div> : <span className="muted">{item.status === "approved" ? "Treasury only" : "Final"}</span>}</td></tr>)}</tbody></table></div>}
    </section><aside className="workspace-rail">
      <form className="rail-form" onSubmit={issue}><p className="section-label">NEW CARD</p><h2>Issue securely</h2><p className="rail-description">Only provider reference and last four digits are persisted.</p><label>Form factor<select value={kind} onChange={(event) => setKind(event.target.value)}><option value="virtual">Virtual</option><option value="physical">Physical</option></select></label><label>Network<select value={network} onChange={(event) => setNetwork(event.target.value)}><option value="visa">Visa</option><option value="mastercard">Mastercard</option></select></label><label>Transaction limit (USD)<input inputMode="decimal" value={spend} onChange={(event) => setSpend(event.target.value)} /></label><label>Daily limit (USD)<input inputMode="decimal" value={daily} onChange={(event) => setDaily(event.target.value)} /></label><button className="button primary wide" disabled={busy || user?.kycStatus !== "approved"}><Plus size={17} />Issue card</button></form>
      <form className="rail-form" onSubmit={authorize}><p className="section-label">SIMULATOR ONLY</p><h2>Test authorization</h2><label>Card<select value={selected} onChange={(event) => setSelected(event.target.value)} required><option value="">Select card</option>{cards.map((item) => <option key={item.id} value={item.id}>{item.network} ···· {item.last4}</option>)}</select></label><label>Merchant<input value={merchant} onChange={(event) => setMerchant(event.target.value)} required /></label><label>Category (MCC)<input value={category} onChange={(event) => setCategory(event.target.value)} pattern="[0-9]{4}" required /></label><label>Amount (USD)<input inputMode="decimal" value={authAmount} onChange={(event) => setAuthAmount(event.target.value)} required /></label><label className="check-row"><input type="checkbox" checked={authOnline} onChange={(event) => setAuthOnline(event.target.checked)} /><span>Online transaction</span></label><button className="button secondary wide" disabled={busy || !card}>Run authorization</button></form>
      <form className="rail-form" onSubmit={createDispute}><p className="section-label">CARD DISPUTE</p><h2>Challenge a cleared charge</h2><p className="rail-description">One full or partial dispute per cleared authorization. Provisional credit is reversed only if sufficient cash remains.</p><label>Cleared authorization<select value={dispute.authorizationId} onChange={(event) => setDispute({ ...dispute, authorizationId: event.target.value })} required><option value="">Select authorization</option>{cleared.map((item) => <option key={item.id} value={item.id}>{item.merchantName} · {money(item.amountMinor)}</option>)}</select></label><label>Dispute amount (USD)<input inputMode="decimal" value={dispute.amount} onChange={(event) => setDispute({ ...dispute, amount: event.target.value })} required /></label><label>Reason<input value={dispute.reason} onChange={(event) => setDispute({ ...dispute, reason: event.target.value })} minLength={3} maxLength={500} required /></label><label className="check-row"><input type="checkbox" checked={dispute.provisionalCredit} onChange={(event) => setDispute({ ...dispute, provisionalCredit: event.target.checked })} /><span>Issue provisional credit now</span></label><button className="button secondary wide" disabled={busy || !dispute.authorizationId}>Open dispute</button></form>
    </aside></div>
    <section><div className="section-heading"><div><p className="section-label">DISPUTE REGISTER</p><h2>Provisional credits and resolutions</h2></div></div>
      {disputes.length === 0 ? <EmptyState title="No disputes" detail="Cleared authorizations can be challenged once, in full or in part." /> : <div className="data-table-wrap"><table className="data-table responsive-table"><thead><tr><th>Reason</th><th>Amount</th><th>Credit</th><th>Status</th><th>Treasury action</th></tr></thead><tbody>{disputes.map((item) => <tr key={item.id}><td data-label="Reason"><strong>{item.reason}</strong><small>{item.id.slice(0, 8)} · {dateTime(item.createdAt)}</small></td><td data-label="Amount" className="money-cell">{money(item.amountMinor)}</td><td data-label="Credit">{item.provisionalCredit ? "Provisional" : "On resolution"}</td><td data-label="Status"><StatusPill status={item.status} />{item.resolvedAt && <small>{dateTime(item.resolvedAt)}</small>}</td><td data-label="Treasury action">{treasury && item.status === "open" ? <div className="table-actions"><button disabled={busy} onClick={() => void resolveDispute(item, "won")}>Won</button><button disabled={busy} onClick={() => void resolveDispute(item, "lost")}>Lost</button><button disabled={busy} onClick={() => void resolveDispute(item, "withdrawn")}>Withdraw</button></div> : <span className="muted">Final</span>}</td></tr>)}</tbody></table></div>}
    </section>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
