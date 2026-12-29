import { useCallback, useEffect, useState } from "react";
import { ArrowDownLeft, ArrowUpRight, Landmark, Plus, RefreshCw } from "lucide-react";
import type { BankAccount, BankTransfer, MojaloopTransfer } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime, money, toMinor } from "../components/UI";

const blankTransfer = { rail: "ach", direction: "push", counterpartyName: "", counterpartyAccountRef: "", amount: "250.00", earlyAvailable: false };

export function BankingPage() {
  const { token, user } = useAuth();
  const [accounts, setAccounts] = useState<BankAccount[] | null>(null);
  const [transfers, setTransfers] = useState<BankTransfer[]>([]);
  const [payouts, setPayouts] = useState<BankTransfer[]>([]);
  const [mojaloopTransfers, setMojaloopTransfers] = useState<MojaloopTransfer[]>([]);
  const [mojaloop, setMojaloop] = useState({ payeeFspId: "dfsp-example", payeePartyId: "+2348012345678", amount: "100.00" });
  const [selectedAccount, setSelectedAccount] = useState("");
  const [form, setForm] = useState(blankTransfer);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [accountResult, transferResult, mojaloopResult, payoutResult] = await Promise.all([api.bankAccounts(token), api.bankTransfers(token), api.mojaloopTransfers(token), api.payouts(token)]);
      setAccounts(accountResult.items);
      setTransfers(transferResult.items);
      setPayouts(payoutResult.items);
      setMojaloopTransfers(mojaloopResult.items);
      setSelectedAccount((current) => current || accountResult.items[0]?.id || "");
      setError("");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Could not load banking data");
      setAccounts([]);
    }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const openAccount = async () => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const account = await api.openBankAccount(token);
      setSelectedAccount(account.id);
      setNotice(`${account.providerMode === "simulator" ? "Simulated" : "Live"} sponsor account ending ${account.accountNumberLast4} is ready.`);
      await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not open bank account"); } finally { setBusy(false); }
  };

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!token || !selectedAccount) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const instruction = {
        bankAccountId: selectedAccount, rail: form.rail,
        counterpartyName: form.counterpartyName, counterpartyAccountRef: form.counterpartyAccountRef,
        amountMinor: toMinor(form.amount), idempotencyKey: crypto.randomUUID(),
      };
      const transfer = form.direction === "push"
        ? await api.createPayout(token, instruction)
        : await api.createBankTransfer(token, { ...instruction, direction: form.direction, earlyAvailable: form.earlyAvailable });
      setNotice(`${transfer.rail.toUpperCase()} ${transfer.direction} recorded as ${transfer.status}. No real funds moved in sandbox.`);
      setForm({ ...blankTransfer, rail: form.rail, direction: form.direction });
      await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Transfer could not be initiated"); } finally { setBusy(false); }
  };

  const settle = async (transfer: BankTransfer, outcome: "settled" | "returned") => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await api.sandboxBankResult(token, transfer.id, outcome);
      setNotice(`Simulator recorded the transfer as ${outcome}. Ledger compensation and availability rules were applied.`);
      await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not apply simulator result"); } finally { setBusy(false); }
  };

  const submitMojaloop = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await api.createMojaloopTransfer(token, {
        payeeFspId: mojaloop.payeeFspId, payeePartyId: mojaloop.payeePartyId,
        amountMinor: toMinor(mojaloop.amount), currency: "USD", idempotencyKey: crypto.randomUUID(),
      });
      setNotice(`Mojaloop transfer ${result.id.slice(0, 8)} is ${result.state}; funds remain reserved until an authenticated COMMITTED or ABORTED callback.`);
      await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Mojaloop transfer failed"); } finally { setBusy(false); }
  };

  if (!accounts) return <Loading label="Loading bank accounts and transfers" />;
  return <div className="page-stack">
    <PageHeader title="Banking & transfers" description="Sponsor-bank accounts, ACH, wire and RTP with explicit pending availability and append-only settlement corrections." action={<button className="button secondary" onClick={() => void load()} disabled={busy}><RefreshCw size={17} />Refresh</button>} />
    <div className="workspace-grid">
      <section className="workspace-main">
        <div className="section-heading"><div><p className="section-label">SPONSOR ACCOUNTS</p><h2>Linked cash accounts</h2></div><button className="button primary" onClick={() => void openAccount()} disabled={busy || user?.kycStatus !== "approved"}><Plus size={17} />Open account</button></div>
        {user?.kycStatus !== "approved" && <InlineMessage tone="info">Approved identity verification is required before opening an account.</InlineMessage>}
        {accounts.length === 0 ? <EmptyState title="No bank account yet" detail="Open a simulated sponsor-bank account to exercise transfer lifecycles." /> : <div className="record-grid">{accounts.map((account) => <article className="record-card" key={account.id}><Landmark size={21} /><div><h3>{account.provider} ···· {account.accountNumberLast4}</h3><p>{account.currency} · Routing {account.routingNumber}</p></div><div className="record-meta"><StatusPill status={account.status} /><span>{account.providerMode}</span></div></article>)}</div>}
        <div className="section-heading section-spaced"><div><p className="section-label">MONEY MOVEMENT</p><h2>Transfer ledger</h2></div></div>
        {transfers.length === 0 ? <EmptyState title="No transfers" detail="Initiate a transfer to see its reservation, settlement and return history." /> : <div className="data-table-wrap"><table className="data-table responsive-table"><thead><tr><th>Transfer</th><th>Rail</th><th>Amount</th><th>Status</th><th>Sandbox action</th></tr></thead><tbody>{transfers.map((transfer) => <tr key={transfer.id}><td data-label="Transfer"><strong>{transfer.counterpartyName}</strong><small>{transfer.direction === "push" ? <ArrowUpRight size={13} /> : <ArrowDownLeft size={13} />}{transfer.direction} · {dateTime(transfer.createdAt)}</small></td><td data-label="Rail" className="mono">{transfer.rail.toUpperCase()}{transfer.earlyAvailable && <small>Early availability</small>}</td><td data-label="Amount" className="money-cell">{money(transfer.amountMinor)}</td><td data-label="Status"><StatusPill status={transfer.status} />{transfer.failureCode && <small>{transfer.failureCode}</small>}</td><td data-label="Sandbox action">{transfer.providerMode === "simulator" && ["pending", "initiated"].includes(transfer.status) ? <div className="table-actions"><button onClick={() => void settle(transfer, "settled")} disabled={busy}>Settle</button><button onClick={() => void settle(transfer, "returned")} disabled={busy}>Return</button></div> : <span className="muted">Final</span>}</td></tr>)}</tbody></table></div>}
      </section>
      <aside className="workspace-rail">
        <form className="rail-form" onSubmit={submit}>
          <p className="section-label">NEW INSTRUCTION</p><h2>Move money</h2><p className="rail-description">Integer minor units are calculated before the request leaves this device.</p>
          <label>Source account<select value={selectedAccount} onChange={(event) => setSelectedAccount(event.target.value)} required><option value="">Select account</option>{accounts.map((account) => <option key={account.id} value={account.id}>{account.provider} ···· {account.accountNumberLast4}</option>)}</select></label>
          <div className="segmented" aria-label="Transfer direction"><button type="button" className={form.direction === "push" ? "active" : ""} onClick={() => setForm({ ...form, direction: "push", earlyAvailable: false })}>Push</button><button type="button" className={form.direction === "pull" ? "active" : ""} onClick={() => setForm({ ...form, direction: "pull", rail: "ach" })}>Pull</button></div>
          <label>Rail<select value={form.rail} onChange={(event) => setForm({ ...form, rail: event.target.value, earlyAvailable: false })}><option value="ach">ACH</option>{form.direction === "push" && <><option value="wire">Wire</option><option value="rtp">RTP</option></>}</select></label>
          <label>Counterparty<input value={form.counterpartyName} onChange={(event) => setForm({ ...form, counterpartyName: event.target.value })} placeholder="Recipient or originator" minLength={2} required /></label>
          <label>Account reference<input value={form.counterpartyAccountRef} onChange={(event) => setForm({ ...form, counterpartyAccountRef: event.target.value })} placeholder="Sandbox external reference" required /></label>
          <label>Amount (USD)<input inputMode="decimal" value={form.amount} onChange={(event) => setForm({ ...form, amount: event.target.value })} required /></label>
          {form.direction === "pull" && <label className="check-row"><input type="checkbox" checked={form.earlyAvailable} onChange={(event) => setForm({ ...form, earlyAvailable: event.target.checked })} /><span>Make funds available before settlement</span></label>}
          <button className="button primary wide" disabled={busy || !selectedAccount}>{busy ? "Recording…" : form.direction === "push" ? "Create payout" : "Initiate transfer"}</button>
        </form>
      </aside>
    </div>
    <section className="section-spaced"><div className="section-heading"><div><p className="section-label">PAYOUT REGISTER</p><h2>Outgoing bank payouts</h2></div></div>
      {payouts.length === 0 ? <EmptyState title="No payouts" detail="Push instructions use the same reservation, provider settlement, return, and idempotency lifecycle as bank transfers." /> : <div className="record-grid">{payouts.map((item) => <article className="record-card" key={item.id}><ArrowUpRight size={21} /><div><h3>{item.counterpartyName}</h3><p>{money(item.amountMinor)} · {item.rail.toUpperCase()} · {item.providerMode}</p></div><div className="record-meta"><StatusPill status={item.status} /><span>{item.providerReference}</span></div></article>)}</div>}
    </section>
    <section className="rail-form section-spaced">
      <p className="section-label">INTEROPERABLE PAYMENTS</p><h2>Mojaloop transfers</h2>
      <p className="rail-description">Prepare a quote and transfer through the configured switch. Settlement changes only through an authenticated callback.</p>
      <form onSubmit={submitMojaloop} className="panel-form">
        <div className="field-grid"><label>Payee FSP<input value={mojaloop.payeeFspId} onChange={(event) => setMojaloop({ ...mojaloop, payeeFspId: event.target.value })} required /></label><label>Payee party<input value={mojaloop.payeePartyId} onChange={(event) => setMojaloop({ ...mojaloop, payeePartyId: event.target.value })} required /></label></div>
        <label>Amount (USD)<input inputMode="decimal" value={mojaloop.amount} onChange={(event) => setMojaloop({ ...mojaloop, amount: event.target.value })} required /></label>
        <button className="button secondary" disabled={busy}>Prepare Mojaloop transfer</button>
      </form>
      {mojaloopTransfers.length > 0 && <div className="record-grid">{mojaloopTransfers.map((item) => <article className="record-card" key={item.id}><div><h3>{item.payeeFspId} · {item.payeePartyId}</h3><p>{money(item.amountMinor)} · {item.providerMode}{item.failureCode && ` · ${item.failureCode}`}</p></div><div className="record-meta"><StatusPill status={item.state} /><span>{item.providerReference}</span></div></article>)}</div>}
    </section>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
