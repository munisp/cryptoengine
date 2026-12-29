import { useCallback, useEffect, useState } from "react";
import { ExternalLink, FileText, Plus, ReceiptText, Store } from "lucide-react";
import { Link } from "react-router-dom";
import type { ExpenseReport, Invoice, MerchantCheckout } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime, money, toMinor } from "../components/UI";

type Tab = "invoices" | "checkout" | "expenses";

export function BusinessPage() {
  const { token } = useAuth();
  const [tab, setTab] = useState<Tab>("invoices");
  const [invoices, setInvoices] = useState<Invoice[] | null>(null);
  const [checkouts, setCheckouts] = useState<MerchantCheckout[]>([]);
  const [report, setReport] = useState<ExpenseReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [invoice, setInvoice] = useState({ customerName: "", customerEmail: "", description: "Professional services", quantity: "1", unitAmount: "250.00", tax: "0.00", recurrence: "none", publish: true });
  const [checkout, setCheckout] = useState({ asset: "USDC", network: "ethereum", amount: "100.00", depositAddress: "0x1111111111111111111111111111111111111111" });
  const [expense, setExpense] = useState({ merchantName: "", category: "operations", amount: "50.00", tax: "0.00", notes: "" });

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [invoiceResult, checkoutResult, expenseResult] = await Promise.all([api.invoices(token), api.checkouts(token), api.expenses(token)]);
      setInvoices(invoiceResult.items); setCheckouts(checkoutResult.items); setReport(expenseResult); setError("");
    } catch (cause) { setInvoices([]); setError(cause instanceof Error ? cause.message : "Could not load business data"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const run = async (action: () => Promise<string>) => {
    setBusy(true); setError(""); setNotice("");
    try { setNotice(await action()); await load(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Request failed"); } finally { setBusy(false); }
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
  const submitExpense = (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    void run(async () => {
      const result = await api.createExpense(token, { merchantName: expense.merchantName, category: expense.category, amountMinor: toMinor(expense.amount), taxMinor: toMinor(expense.tax), notes: expense.notes, incurredAt: new Date().toISOString() });
      return `${result.merchantName} expense recorded for ${money(result.amountMinor)}.`;
    });
  };

  if (!invoices || !report) return <Loading label="Loading invoices, expenses and checkouts" />;
  return <div className="page-stack">
    <PageHeader title="Business workspace" description="Issue exact invoices, accept stablecoin checkout, and keep expense totals traceable by category." />
    <div className="tab-bar" role="tablist" aria-label="Business tools">{([{ key: "invoices", label: "Invoicing", icon: FileText }, { key: "checkout", label: "Merchant checkout", icon: Store }, { key: "expenses", label: "Expenses", icon: ReceiptText }] as const).map(({ key, label, icon: Icon }) => <button role="tab" aria-selected={tab === key} className={tab === key ? "active" : ""} key={key} onClick={() => setTab(key)}><Icon size={17} />{label}</button>)}</div>
    {tab === "invoices" && <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">RECEIVABLES</p><h2>Invoice register</h2></div></div>{invoices.length === 0 ? <EmptyState title="No invoices" detail="Create an invoice with server-verified line-item arithmetic." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Invoice</th><th>Total</th><th>Status</th><th>Action</th></tr></thead><tbody>{invoices.map((item) => <tr key={item.id}><td><strong>{item.invoiceNumber}</strong><small>{item.customerName} · due {dateTime(item.dueAt)}</small></td><td className="money-cell">{money(item.totalMinor)}</td><td><StatusPill status={item.status} /><small>{item.recurrence}</small></td><td><div className="table-actions"><Link to={`/public/invoices/${item.publicToken}`} target="_blank" aria-label={`Open ${item.invoiceNumber}`}><ExternalLink size={14} />View</Link>{["open", "overdue"].includes(item.status) && <button disabled={busy} onClick={() => void run(async () => { const paid = await api.payInvoice(token!, item.id); return `${paid.invoiceNumber} marked paid in the simulator.`; })}>Simulate payment</button>}</div></td></tr>)}</tbody></table></div>}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={submitInvoice}><p className="section-label">NEW INVOICE</p><h2>Bill a customer</h2><label>Customer name<input value={invoice.customerName} onChange={(event) => setInvoice({ ...invoice, customerName: event.target.value })} required /></label><label>Email<input type="email" value={invoice.customerEmail} onChange={(event) => setInvoice({ ...invoice, customerEmail: event.target.value })} required /></label><label>Line item<input value={invoice.description} onChange={(event) => setInvoice({ ...invoice, description: event.target.value })} required /></label><div className="field-grid"><label>Quantity<input type="number" min="1" step="1" value={invoice.quantity} onChange={(event) => setInvoice({ ...invoice, quantity: event.target.value })} /></label><label>Unit amount<input inputMode="decimal" value={invoice.unitAmount} onChange={(event) => setInvoice({ ...invoice, unitAmount: event.target.value })} /></label></div><label>Tax (USD)<input inputMode="decimal" value={invoice.tax} onChange={(event) => setInvoice({ ...invoice, tax: event.target.value })} /></label><label>Recurrence<select value={invoice.recurrence} onChange={(event) => setInvoice({ ...invoice, recurrence: event.target.value })}><option value="none">One time</option><option value="weekly">Weekly</option><option value="monthly">Monthly</option><option value="yearly">Yearly</option></select></label><label className="check-row"><input type="checkbox" checked={invoice.publish} onChange={(event) => setInvoice({ ...invoice, publish: event.target.checked })} /><span>Publish immediately</span></label><button className="button primary wide" disabled={busy}><Plus size={17} />Create invoice</button></form></aside></div>}
    {tab === "checkout" && <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">STABLECOIN ACCEPTANCE</p><h2>Merchant checkouts</h2></div></div>{checkouts.length === 0 ? <EmptyState title="No checkouts" detail="Create a stablecoin checkout to see gross, fee and net settlement." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Reference</th><th>Gross / net</th><th>Status</th><th>Action</th></tr></thead><tbody>{checkouts.map((item) => <tr key={item.id}><td><strong>{item.asset} · {item.network}</strong><small>{item.providerReference}</small></td><td className="money-cell">{money(item.amountMinor)}<small>Net {money(item.netMinor)} · fee {money(item.feeMinor)}</small></td><td><StatusPill status={item.status} /></td><td>{item.status === "open" && <button className="table-action" disabled={busy} onClick={() => void run(async () => { await api.settleCheckout(token!, item.id); return "Sandbox settlement posted once with separate principal and fee entries."; })}>Simulate settlement</button>}</td></tr>)}</tbody></table></div>}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={submitCheckout}><p className="section-label">NEW CHECKOUT</p><h2>Accept stablecoins</h2><label>Asset<select value={checkout.asset} onChange={(event) => setCheckout({ ...checkout, asset: event.target.value })}><option>USDC</option><option>USDT</option></select></label><label>Network<select value={checkout.network} onChange={(event) => setCheckout({ ...checkout, network: event.target.value })}><option value="ethereum">Ethereum</option><option value="solana">Solana</option><option value="tron">TRON</option></select></label><label>Amount (USD)<input inputMode="decimal" value={checkout.amount} onChange={(event) => setCheckout({ ...checkout, amount: event.target.value })} /></label><label>Settlement address<input value={checkout.depositAddress} onChange={(event) => setCheckout({ ...checkout, depositAddress: event.target.value })} required /></label><button className="button primary wide" disabled={busy}>Create checkout</button></form></aside></div>}
    {tab === "expenses" && <div className="workspace-grid"><section className="workspace-main"><div className="metric-strip"><div><span>Recorded expenses</span><strong>{money(report.totalMinor)}</strong></div><div><span>Tax</span><strong>{money(report.taxMinor)}</strong></div><div><span>Categories</span><strong>{Object.keys(report.byCategory).length}</strong></div></div>{report.items.length === 0 ? <EmptyState title="No expenses" detail="Record an expense to build a category-level report." /> : <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Merchant</th><th>Category</th><th>Amount</th><th>Tax</th></tr></thead><tbody>{report.items.map((item) => <tr key={item.id}><td><strong>{item.merchantName}</strong><small>{dateTime(item.incurredAt)}{item.notes && ` · ${item.notes}`}</small></td><td>{item.category}</td><td className="money-cell">{money(item.amountMinor)}</td><td className="money-cell">{money(item.taxMinor)}</td></tr>)}</tbody></table></div>}</section><aside className="workspace-rail"><form className="rail-form" onSubmit={submitExpense}><p className="section-label">EXPENSE ENTRY</p><h2>Record spend</h2><label>Merchant<input value={expense.merchantName} onChange={(event) => setExpense({ ...expense, merchantName: event.target.value })} required /></label><label>Category<input value={expense.category} onChange={(event) => setExpense({ ...expense, category: event.target.value })} required /></label><label>Amount (USD)<input inputMode="decimal" value={expense.amount} onChange={(event) => setExpense({ ...expense, amount: event.target.value })} /></label><label>Included tax (USD)<input inputMode="decimal" value={expense.tax} onChange={(event) => setExpense({ ...expense, tax: event.target.value })} /></label><label>Notes<textarea value={expense.notes} onChange={(event) => setExpense({ ...expense, notes: event.target.value })} maxLength={1000} /></label><button className="button primary wide" disabled={busy}>Record expense</button></form></aside></div>}
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
