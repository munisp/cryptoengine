import { useEffect, useState } from "react";
import { CheckCircle2, FileText } from "lucide-react";
import { Link, useParams } from "react-router-dom";
import type { Invoice } from "@anytime/contracts";
import { api } from "../api";
import { InlineMessage, Loading, StatusPill, dateTime, money } from "../components/UI";

export function PublicInvoicePage() {
  const { token = "" } = useParams();
  const [invoice, setInvoice] = useState<Invoice | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!token) return;
    api.publicInvoice(token).then(setInvoice).catch((cause) => setError(cause instanceof Error ? cause.message : "Invoice could not be loaded"));
  }, [token]);
  return <main className="public-invoice"><Link to="/" className="brand"><span className="brand-mark">A</span><span>ANYTIME<small>OPEN FINANCE</small></span></Link>{error ? <InlineMessage tone="error">{error}</InlineMessage> : !invoice ? <Loading label="Loading published invoice" /> : <article className="invoice-document"><header><div><p className="section-label">PUBLISHED INVOICE</p><h1>{invoice.invoiceNumber}</h1><p>Issued to {invoice.customerName}</p></div><FileText size={38} /></header><div className="invoice-facts"><div><span>Status</span><StatusPill status={invoice.status} /></div><div><span>Due</span><strong>{dateTime(invoice.dueAt)}</strong></div><div><span>Currency</span><strong>{invoice.currency}</strong></div></div><table className="data-table"><thead><tr><th>Description</th><th>Quantity</th><th>Unit</th><th>Amount</th></tr></thead><tbody>{invoice.items.map((item, index) => <tr key={item.id ?? index}><td>{item.description}</td><td>{item.quantity}</td><td className="money-cell">{money(item.unitAmountMinor)}</td><td className="money-cell">{money(item.amountMinor)}</td></tr>)}</tbody></table><dl className="invoice-total"><div><dt>Subtotal</dt><dd>{money(invoice.subtotalMinor)}</dd></div><div><dt>Tax</dt><dd>{money(invoice.taxMinor)}</dd></div><div><dt>Total</dt><dd>{money(invoice.totalMinor)}</dd></div></dl>{invoice.status === "paid" && <InlineMessage tone="success"><CheckCircle2 size={17} />This invoice has been paid.</InlineMessage>}<p className="invoice-footnote">Payment references and financial state are supplied by the issuing Anytime environment. Sandbox invoices do not request real funds.</p></article>}</main>;
}
