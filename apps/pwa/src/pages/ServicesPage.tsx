import { useCallback, useEffect, useState } from "react";
import { ArrowRight, Bell, Building2, ChartCandlestick, CreditCard, Download, Fingerprint, Landmark, MessageCircle, ShieldCheck, UserCheck, WalletCards } from "lucide-react";
import { Link } from "react-router-dom";
import type { Notification } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, PageHeader, StatusPill, dateTime } from "../components/UI";

export function ServicesPage() {
  const { token, user } = useAuth();
  const [notifications, setNotifications] = useState<Notification[]>([]);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const load = useCallback(() => { if (token) api.notifications(token).then((result) => setNotifications(result.items)).catch((cause) => setError(cause instanceof Error ? cause.message : "Could not load notifications")); }, [token]);
  useEffect(load, [load]);
  const exportData = async () => {
    if (!token) return;
    setError("");
    try {
      const blob = await api.privacyExport(token);
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a"); anchor.href = url; anchor.download = "anytime-data-export.json"; anchor.click(); URL.revokeObjectURL(url);
      setNotice("Portable privacy export downloaded without credentials, full account numbers, or other customers’ data.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Export failed"); }
  };
  const startScreening = async () => {
    if (!token) return;
    setError("");
    try { const result = await api.startScreening(token); setNotice(`Identity case ${result.id.slice(0, 8)} is ${result.status}. An authorized analyst must complete review.`); } catch (cause) { setError(cause instanceof Error ? cause.message : "Screening could not start"); }
  };
  const modules = [
    { to: "/banking", label: "Banking & transfers", detail: "ACH, wire, RTP and sponsor accounts", icon: Landmark },
    { to: "/cards", label: "Cards", detail: "Issuing, holds and spend controls", icon: CreditCard },
    { to: "/exchange", label: "Exchange", detail: "Spot, advanced orders and institutional sandbox products", icon: ChartCandlestick },
    { to: "/wallets", label: "Wallets & vault", detail: "Public addresses and signed broadcasts", icon: WalletCards },
    { to: "/security", label: "Account security", detail: "Passkey registration and revocation", icon: Fingerprint },
    { to: "/whatsapp", label: "WhatsApp", detail: "Channel linking and sandbox transcript", icon: MessageCircle },
  ];
  return <div className="page-stack"><PageHeader title="Services & account" description="Reach every customer module, manage notifications, verify identity, and download a portable privacy export." />
    <div className="service-grid">{modules.map(({ to, label, detail, icon: Icon }) => <Link to={to} className="service-link" key={to}><Icon size={23} /><div><strong>{label}</strong><span>{detail}</span></div><ArrowRight size={17} /></Link>)}{user?.roles.some((role) => role !== "customer") && <Link to="/operations" className="service-link"><Building2 size={23} /><div><strong>Operations console</strong><span>Branch, compliance, reconciliation and audit</span></div><ArrowRight size={17} /></Link>}</div>
    <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">INBOX</p><h2>Notifications</h2></div><Bell size={22} /></div>{notifications.length === 0 ? <EmptyState title="No notifications" detail="Transfer, merchant and branch updates will appear here." /> : <div className="notification-list">{notifications.map((item) => <article key={item.id} className={item.readAt ? "read" : ""}><div><strong>{item.title}</strong><p>{item.body}</p><small>{dateTime(item.createdAt)}</small></div>{item.readAt ? <StatusPill status="read" /> : <button className="text-link" onClick={() => { if (token) void api.readNotification(token, item.id).then(load); }}>Mark read</button>}</article>)}</div>}</section><aside className="workspace-rail"><div className="rail-form"><p className="section-label">IDENTITY & PRIVACY</p><h2>{user?.fullName}</h2><div className="identity-status"><span>Identity status</span><StatusPill status={user?.kycStatus ?? "pending"} /></div>{user?.kycStatus !== "approved" && <button className="button secondary wide" onClick={() => void startScreening()}><UserCheck size={17} />Start screening</button>}<button className="button primary wide" onClick={() => void exportData()}><Download size={17} />Download my data</button><div className="risk-note"><ShieldCheck size={17} /><span>Sessions and wallet secrets are not included in this export.</span></div></div></aside></div>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
