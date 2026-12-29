import { useState, type ReactNode } from "react";
import { AlertCircle, CheckCircle2, ChevronDown, Inbox, LoaderCircle } from "lucide-react";
import type { ActivityItem } from "@anytime/contracts";

export function money(minor: string, currency = "USD") {
  const negative = minor.startsWith("-");
  const digits = (negative ? minor.slice(1) : minor).padStart(3, "0");
  const major = (digits.slice(0, -2) || "0").replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  const symbol = currency === "USD" ? "$" : currency === "NGN" ? "₦" : `${currency} `;
  return `${negative ? "−" : ""}${symbol}${major}.${digits.slice(-2)}`;
}

export function signedMoney(minor: string) {
  return `${minor.startsWith("-") ? "" : "+"}${money(minor)}`;
}

export function toMinor(value: string) {
  const normalized = value.trim();
  if (!/^\d+(\.\d{0,2})?$/.test(normalized)) throw new Error("Enter a valid amount with no more than two decimal places");
  const [major = "0", fraction = ""] = normalized.split(".");
  return (BigInt(major) * 100n + BigInt(fraction.padEnd(2, "0") || "0")).toString();
}

export function dateTime(value: string) {
  return new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }).format(new Date(value));
}

export function PageHeader({ title, description, action }: { title: string; description: string; action?: ReactNode }) {
  return <header className="page-header"><div><p className="section-label">ANYTIME / SANDBOX</p><h1>{title}</h1><p>{description}</p></div>{action}</header>;
}

export function StatusPill({ status }: { status: string }) {
  return <span className={`status status-${status.toLowerCase()}`}>{status.replaceAll("_", " ")}</span>;
}

export function InlineMessage({ tone, children }: { tone: "error" | "success" | "info"; children: ReactNode }) {
  return <div className={`inline-message ${tone}`} role={tone === "error" ? "alert" : "status"}>{tone === "error" ? <AlertCircle size={18} /> : <CheckCircle2 size={18} />}<span>{children}</span></div>;
}

export function Loading({ label = "Loading account data" }: { label?: string }) {
  return <div className="loading-state"><LoaderCircle className="spin" size={24} /><span>{label}</span></div>;
}

export function EmptyState({ title, detail }: { title: string; detail: string }) {
  return <div className="empty-state"><Inbox size={28} /><h3>{title}</h3><p>{detail}</p></div>;
}

export function ActivityList({ items, filter = "all" }: { items: ActivityItem[]; filter?: string }) {
  const [expanded, setExpanded] = useState<string | null>(null);
  const visible = items.filter((item) => {
    if (filter === "credit") return !item.amountMinor.startsWith("-");
    if (filter === "debit") return item.amountMinor.startsWith("-");
    return true;
  });
  if (!visible.length) return <EmptyState title="No activity in this view" detail="Try another filter or complete a sandbox conversion." />;
  return <div className="activity-list">{visible.map((item) => {
    const isOpen = expanded === item.id;
    return <div className={`activity-row ${isOpen ? "open" : ""}`} key={`${item.id}-${item.reference}`}>
      <button className="activity-summary" onClick={() => setExpanded(isOpen ? null : item.id)} aria-expanded={isOpen}>
        <span className="activity-main"><strong>{item.description}</strong><small>{dateTime(item.createdAt)}</small></span>
        <span className="activity-amount"><strong className={item.amountMinor.startsWith("-") ? "debit" : "credit"}>{signedMoney(item.amountMinor)}</strong><small><StatusPill status={item.status} /></small></span>
        <ChevronDown className="row-chevron" size={18} />
      </button>
      {isOpen && <div className="activity-detail"><dl><div><dt>Reference</dt><dd>{item.reference}</dd></div><div><dt>Transaction ID</dt><dd>{item.id}</dd></div><div><dt>Type</dt><dd>{item.kind}</dd></div>{item.providerMode && <div><dt>Partner mode</dt><dd>{item.providerMode}</dd></div>}</dl></div>}
    </div>;
  })}</div>;
}
