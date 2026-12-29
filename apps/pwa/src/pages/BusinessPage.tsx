import { useCallback, useEffect, useState } from "react";
import { Download, ExternalLink, FileText, ReceiptText, Store } from "lucide-react";
import { Link } from "react-router-dom";
import type { ExpenseReport, Invoice, MerchantCheckout, MerchantRefund } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime, money, toMinor } from "../components/UI";

type Tab = "invoices" | "checkout" | "expenses";

export function BusinessPage() {
  const { token } = useAuth();
  const [tab, setTab] = useState<Tab>("invoices");
  const [invoices, setInvoices] = useState<Invoice[] | null>(null);
  const [checkouts, setCheckouts] = useState<MerchantCheckout[]>([]);
  const [refunds, setRefunds] = useState<MerchantRefund[]>([]);
  const [report, setReport] = useState<ExpenseReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [invoice, setInvoice] = useState({ customerName: "", customerEmail: "", description: "Professional services", quantity: "1", unitAmount: "250.00", tax: "0.00", recurrence: "none", publish: true });
  const [checkout, setCheckout] = useState({ asset: "USDC", network: "ethereum", amount: "100.00", depositAddress: "0x1111111111111111111111111111111111111111" });
  const [expense, setExpense] = useState({ merchantName: "", category: "operations", amount: "50.00", tax: "0.00", notes: "" });
  const [refund, setRefund] = useState({ checkoutId: "", amount: "10.00", reason: "Customer return" });

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [invoiceResult, checkoutResult, expenseResult, refundResult] = await Promise.all([
        api.invoices(token), api.checkouts(token), api.expenses(token), api.refunds(token),
      ]);
      setInvoices(invoiceResult.items);
      setCheckouts(checkoutResult.items);
      setReport(expenseResult);
      setRefunds(refundResult.items);
      setRefund((current) => ({
        ...current,
        checkoutId: current.checkoutId || checkoutResult.items.find((item) => ["settled", "partially_refunded"].includes(item.status))?.id || "",
      }));
      setError("");
    } catch (cause) {
      setInvoices([]);
      setError(cause instanceof Error ? cause.message : "Could not load business data");
    }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const run = async (action: () => Promise<string>) => {
    setBusy(true); setError(""); setNotice("");
    try { setNotice(await action()); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Request failed"); }
    finally { setBusy(false); }
  };

  const exportAccounting = () => {
    if (!token) return;
    void run(async () => {
      const blob = await api.accountingExport(token);
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = "anytime-accounting.csv";
      anchor.click();
      URL.revokeObjectURL(url);
      return "Balanced accounting entries exported from immutable ledger records.";
    });
  };

  const submitInvoice = (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    void run(async () => {
      const quantity = Number(invoice.quantity);
      if (!Number.isInteger(quantity) || quantity < 1) throw new Error("Quantity must be a positive integer");
      const result = await api.createInvoice(token, {
        customerName: invoice.customerName, customerEmail: invoice.customerEmail,
        items: [{ description: invoice.description, quantity, unitAmountMinor: toMinor(invoice.unitAmount), amountMinor: "0" }],
        taxMinor: toMinor(invoice.tax), recurrence: invoice.recurrence,
        dueAt: new Date(Date.now() + 72 * 60 * 60 * 1000).toISOString(), publish: invoice.publish,
      });
      return `${result.invoiceNumber} published for ${money(result.totalMinor)}. Line items were recalculated by the backend.`;
    });
  };

  const submitCheckout = (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    void run(async () => {
      const result = await api.createCheckout(token, { asset: checkout.asset, network: checkout.network, amountMinor: toMinor(checkout.amount), depositAddress: checkout.depositAddress });
      return `Checkout ${result.id.slice(0, 8)} opened: ${money(result.netMinor)} net after ${money(result.feeMinor)} fee.`;
    });
  };

  const submitRefund = (event: React.FormEvent) => {
    event.preventDefault(); if (!token || !refund.checkoutId) return;
    void run(async () => {
      const result = await api.createRefund(token, {
        checkoutId: refund.checkoutId, amountMinor: toMinor(refund.amount), reason: refund.reason, idempotencyKey: crypto.randomUUID(),
      });
      return result.status === "pending"
        ? `Refund ${result.id.slice(0, 8)} is pending. Net cash is reserved until signed provider evidence arrives.`
        : `Simulated refund ${result.id.slice(0, 8)} completed: ${money(result.netMinor)} net debit and ${money(result.feeRebateMinor)} fee rebate.`;
    });
  };

  const submitExpense = (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    void run(async () => {
      const result = await api.createExpense(token, { merchantName: expense.merchantName, category: expense.category, amountMinor: toMinor(expense.amount), taxMinor: toMinor(expense.tax), notes: expense.notes, incurredAt: new Date().toISOString() });
      return `${result.merchantName} expense recorded for ${money(result.amountMinor)}.`;
    });
  };

  if (!invoices || !report) return <Loading label="Loading invoices, expenses and checkouts" />;
  const refundable = checkouts.filter((item) => ["settled", "partially_refunded"].includes(item.status));
  return <div className="page-stack">
    <PageHeader title="Business workspace" description="Issue exact invoices, accept stablecoin checkout, manage refunds, and export balanced accounting entries." action={<button className="button secondary" disabled={busy} onClick={exportAccounting}><Download size={17} />Export accounting</button>} />
    <div className="tab-bar" role="tablist" aria-label="Business tools">{([{ key: "invoices", label: "Invoicing", icon: FileText }, { key: "checkout", label: "Checkout & refunds", icon: Store }, { key: "expenses", label: "Expenses", icon: ReceiptText }] as const).map(({ key, label, icon: Icon }) => <button role="tab" aria-selected={tab === key} className={tab === key ? "active" : ""} key={key} onClick={() => setTab(key)}><Icon size={17} />{label}</button>)}</div>

    {tab === "invoices" && <div className="workspace-grid"><section className="workspace-main">
      <div className="section-heading"><div><p className="section-label">RECEIVABLES</p><h2>Invoice register</h2></div></div>
      {invoices.length === 0 ? <EmptyState title="No invoices" detail="Create an invoice with server-verified line-item arithmetic." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Invoice</th><th>Total</th><th>Status</th><th>Action</th></tr></thead><tbody>{invoices.map((item) => <tr key={item.id}><td><strong>{item.invoiceNumber}</strong><small>{item.customerName} · due {dateTime(item.dueAt)}</small></td><td className="money-cell">{money(item.totalMinor)}</td><td><StatusPill status={item.status} /><small>{item.recurrence}</small></td><td><div className="table-actions"><Link to={`/public/invoices/${item.publicToken}`} target="_blank" aria-label={`Open ${item.invoiceNumber}`}><ExternalLink size={14} />View</Link>{["open", "overdue"].includes(item.status) && <button disabled={busy} onClick={() => void run(async () => { const paid = await api.payInvoice(token!, item.id); return `${paid.invoiceNumber} marked paid in the simulator.`; })}>Simulate payment</button>}</div></td></tr>)}</tbody></table></div>}
    </section><aside className="workspace-rail"><form className="rail-form" onSubmit={submitInvoice}>
      <p className="section-label">NEW INVOICE</p><h2>Bill a customer</h2>
      <label>Customer name<input value={invoice.customerName} onChange={(event) => setInvoice({ ...invoice, customerName: event.target.value })} required /></label>
      <label>Email<input type="email" value={invoice.customerEmail} onChange={(event) => setInvoice({ ...invoice, customerEmail: event.target.value })} required /></label>
      <label>Line item<input value={invoice.description} onChange={(event) => setInvoice({ ...invoice, description: event.target.value })} required /></label>
      <div className="field-grid"><label>Quantity<input type="number" min="1" step="1" value={invoice.quantity} onChange={(event) => setInvoice({ ...invoice, quantity: event.target.value })} required /></label><label>Unit amount (USD)<input inputMode="decimal" value={invoice.unitAmount} onChange={(event) => setInvoice({ ...invoice, unitAmount: event.target.value })} required /></label></div>
      <div className="field-grid"><label>Tax (USD)<input inputMode="decimal" value={invoice.tax} onChange={(event) => setInvoice({ ...invoice, tax: event.target.value })} /></label><label>Recurrence<select value={invoice.recurrence} onChange={(event) => setInvoice({ ...invoice, recurrence: event.target.value })}><option value="none">One time</option><option value="weekly">Weekly</option><option value="monthly">Monthly</option><option value="yearly">Yearly</option></select></label></div>
      <label className="check-row"><input type="checkbox" checked={invoice.publish} onChange={(event) => setInvoice({ ...invoice, publish: event.target.checked })} /><span>Publish immediately</span></label>
      <button className="button primary wide" disabled={busy}>Create invoice</button>
    </form></aside></div>}

    {tab === "checkout" && <>
      <div className="workspace-grid"><section className="workspace-main">
        <div className="section-heading"><div><p className="section-label">STABLECOIN ACCEPTANCE</p><h2>Merchant checkouts</h2></div></div>
        {checkouts.length === 0 ? <EmptyState title="No checkouts" detail="Create a stablecoin checkout to see gross, fee and net settlement." /> : <div className="data-table-wrap"><table className="data-table responsive-table"><thead><tr><th>Reference</th><th>Gross / net</th><th>Refunded</th><th>Status</th><th>Action</th></tr></thead><tbody>{checkouts.map((item) => <tr key={item.id}><td data-label="Reference"><strong>{item.asset} · {item.network}</strong><small>{item.providerReference}</small></td><td data-label="Gross / net" className="money-cell">{money(item.amountMinor)}<small>Net {money(item.netMinor)} · fee {money(item.feeMinor)}</small></td><td data-label="Refunded" className="money-cell">{money(item.refundedAmountMinor)}</td><td data-label="Status"><StatusPill status={item.status} /></td><td data-label="Action"><div className="table-actions">{item.status === "open" && <button disabled={busy} onClick={() => void run(async () => { await api.settleCheckout(token!, item.id); return "Sandbox settlement posted once with separate principal and fee entries."; })}>Simulate settlement</button>}{["settled", "partially_refunded"].includes(item.status) && <button disabled={busy} onClick={() => { setRefund({ ...refund, checkoutId: item.id, amount: ((Number(item.amountMinor) - Number(item.refundedAmountMinor)) / 100).toString() }); }}>Select for refund</button>}</div></td></tr>)}</tbody></table></div>}
      </section><aside className="workspace-rail">
        <form className="rail-form" onSubmit={submitCheckout}><p className="section-label">NEW CHECKOUT</p><h2>Accept stablecoins</h2>
          <label>Asset<select value={checkout.asset} onChange={(event) => setCheckout({ ...checkout, asset: event.target.value })}><option>USDC</option><option>USDT</option></select></label>
          <label>Network<select value={checkout.network} onChange={(event) => setCheckout({ ...checkout, network: event.target.value })}><option value="ethereum">Ethereum</option><option value="solana">Solana</option><option value="tron">TRON</option></select></label>
          <label>Amount (USD)<input inputMode="decimal" value={checkout.amount} onChange={(event) => setCheckout({ ...checkout, amount: event.target.value })} /></label>
          <label>Settlement address<input value={checkout.depositAddress} onChange={(event) => setCheckout({ ...checkout, depositAddress: event.target.value })} required /></label>
          <button className="button primary wide" disabled={busy}>Open checkout</button>
        </form>
        <form className="rail-form" onSubmit={submitRefund}><p className="section-label">MERCHANT REFUND</p><h2>Return a settled payment</h2>
          <p className="rail-description">Fee rebates use cumulative exact arithmetic. Live refunds reserve net cash until a signed provider callback.</p>
          <label>Settled checkout<select value={refund.checkoutId} onChange={(event) => setRefund({ ...refund, checkoutId: event.target.value })} required><option value="">Select checkout</option>{refundable.map((item) => <option key={item.id} value={item.id}>{item.id.slice(0, 8)} · {money(item.amountMinor)} gross</option>)}</select></label>
          <label>Refund amount (USD)<input inputMode="decimal" value={refund.amount} onChange={(event) => setRefund({ ...refund, amount: event.target.value })} required /></label>
          <label>Reason<input value={refund.reason} onChange={(event) => setRefund({ ...refund, reason: event.target.value })} minLength={2} maxLength={500} required /></label>
          <button className="button secondary wide" disabled={busy || !refund.checkoutId}>Create refund</button>
        </form>
      </aside></div>
      <section><div className="section-heading"><div><p className="section-label">REFUND REGISTER</p><h2>Provider and accounting status</h2></div></div>
        {refunds.length === 0 ? <EmptyState title="No refunds" detail="Settled checkouts can be refunded sequentially in full or in part." /> : <div className="data-table-wrap"><table className="data-table responsive-table"><thead><tr><th>Refund</th><th>Gross</th><th>Net / rebate</th><th>Status</th><th>Provider evidence</th></tr></thead><tbody>{refunds.map((item) => <tr key={item.id}><td data-label="Refund"><strong>{item.id.slice(0, 8)}</strong><small>{item.reason} · {dateTime(item.createdAt)}</small></td><td data-label="Gross" className="money-cell">{money(item.amountMinor)}</td><td data-label="Net / rebate" className="money-cell">{money(item.netMinor)}<small>Fee rebate {money(item.feeRebateMinor)}</small></td><td data-label="Status"><StatusPill status={item.status} /><small>{item.providerMode}</small></td><td data-label="Provider evidence"><strong>{item.provider}</strong><small>{item.status === "pending" ? "Awaiting signed provider callback" : item.settlementReference || item.providerReference}</small></td></tr>)}</tbody></table></div>}
      </section>
    </>}

    {tab === "expenses" && <div className="workspace-grid"><section className="workspace-main">
      <div className="metric-strip"><div><span>Recorded expenses</span><strong>{money(report.totalMinor)}</strong></div><div><span>Tax</span><strong>{money(report.taxMinor)}</strong></div><div><span>Categories</span><strong>{Object.keys(report.byCategory).length}</strong></div></div>
      {report.items.length === 0 ? <EmptyState title="No expenses" detail="Record an expense to build a category-level report." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Merchant</th><th>Category</th><th>Amount</th><th>Tax</th></tr></thead><tbody>{report.items.map((item) => <tr key={item.id}><td><strong>{item.merchantName}</strong><small>{dateTime(item.incurredAt)}{item.notes && ` · ${item.notes}`}</small></td><td>{item.category}</td><td className="money-cell">{money(item.amountMinor)}</td><td className="money-cell">{money(item.taxMinor)}</td></tr>)}</tbody></table></div>}
    </section><aside className="workspace-rail"><form className="rail-form" onSubmit={submitExpense}>
      <p className="section-label">EXPENSE ENTRY</p><h2>Record spend</h2>
      <label>Merchant<input value={expense.merchantName} onChange={(event) => setExpense({ ...expense, merchantName: event.target.value })} required /></label>
      <label>Category<input value={expense.category} onChange={(event) => setExpense({ ...expense, category: event.target.value })} required /></label>
      <label>Amount (USD)<input inputMode="decimal" value={expense.amount} onChange={(event) => setExpense({ ...expense, amount: event.target.value })} /></label>
      <label>Included tax (USD)<input inputMode="decimal" value={expense.tax} onChange={(event) => setExpense({ ...expense, tax: event.target.value })} /></label>
      <label>Notes<textarea value={expense.notes} onChange={(event) => setExpense({ ...expense, notes: event.target.value })} maxLength={1000} /></label>
      <button className="button primary wide" disabled={busy}>Record expense</button>
    </form></aside></div>}
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
