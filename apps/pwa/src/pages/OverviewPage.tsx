import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, CheckCircle2, Copy, MessageCircle, WalletCards } from "lucide-react";
import type { Dashboard } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { ActivityList, InlineMessage, Loading, money, PageHeader } from "../components/UI";

export function OverviewPage() {
  const { token } = useAuth();
  const [data, setData] = useState<Dashboard | null>(null);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);
  const load = useCallback(() => {
    if (!token) return;
    api.dashboard(token).then(setData).catch((cause) => setError(cause instanceof Error ? cause.message : "Could not load account"));
  }, [token]);
  useEffect(load, [load]);
  if (error) return <InlineMessage tone="error">{error}</InlineMessage>;
  if (!data) return <Loading />;
  const cash = data.accounts.find((account) => account.kind === "user_cash");
  const copyAccount = async () => {
    if (!cash) return;
    await navigator.clipboard.writeText(cash.id);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1800);
  };
  return <div className="page-stack">
    <PageHeader title={`Good to see you, ${data.user.fullName.split(" ")[0]}.`} description="Your cash, wallet addresses, and settlement evidence—without hidden balances." action={<Link to="/convert" className="button primary">New conversion<ArrowRight size={18} /></Link>} />
    <section className="overview-grid">
      <div className="balance-board">
        <div className="balance-top"><span>AVAILABLE CASH / USD</span><span className="simulation-label">SIMULATED</span></div>
        <strong className="balance-value">{money(cash?.balanceMinor ?? "0")}</strong>
        <p>Sponsor-bank mirror in the sandbox ledger</p>
        <div className="balance-account"><span>Ledger account</span><code>{cash?.id.slice(0, 18)}…</code><button onClick={copyAccount} aria-label="Copy ledger account ID">{copied ? <CheckCircle2 size={17} /> : <Copy size={17} />}</button></div>
      </div>
      <div className="integrity-panel">
        <div className="panel-heading"><span className="section-label">CONTROL PLANE</span><h2>Ledger integrity</h2></div>
        <dl className="metric-list">
          <div><dt>Double-entry status</dt><dd className={data.reconciliation.ledgerBalanced ? "positive" : "negative"}>{data.reconciliation.ledgerBalanced ? "Balanced" : "Break detected"}</dd></div>
          <div><dt>Open reconciliation breaks</dt><dd>{data.reconciliation.unreconciledBreaks}</dd></div>
          <div><dt>Outbox events pending</dt><dd>{data.reconciliation.pendingOutbox}</dd></div>
          <div><dt>Last control check</dt><dd>{new Date(data.reconciliation.lastCheckedAt).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })}</dd></div>
        </dl>
      </div>
    </section>
    <section className="quick-actions" aria-label="Quick actions">
      <Link to="/convert"><ArrowRight size={20} /><span><strong>Convert cash</strong><small>See the complete fee breakdown first</small></span></Link>
      <Link to="/wallets"><WalletCards size={20} /><span><strong>Register an address</strong><small>Watch-only; no keys leave your device</small></span></Link>
      <Link to="/whatsapp"><MessageCircle size={20} /><span><strong>Use WhatsApp</strong><small>Link, query balances, and request quotes</small></span></Link>
    </section>
    <section className="content-section"><div className="section-heading"><div><p className="section-label">APPEND-ONLY RECORD</p><h2>Recent activity</h2></div><Link to="/activity" className="text-link">View all<ArrowRight size={16} /></Link></div><ActivityList items={data.recentActivity} /></section>
  </div>;
}
