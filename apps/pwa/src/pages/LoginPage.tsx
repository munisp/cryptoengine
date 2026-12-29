import { useState } from "react";
import { ArrowRight, Check, ShieldCheck } from "lucide-react";
import { useAuth } from "../auth";
import { InlineMessage } from "../components/UI";

export function LoginPage() {
  const { login, loading } = useAuth();
  const [error, setError] = useState("");
  const enter = async () => {
    setError("");
    try { await login(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not start sandbox"); }
  };
  return <main className="login-page">
    <section className="login-brand-panel">
      <div className="login-brand brand"><span className="brand-mark">A</span><span>ANYTIME<small>OPEN FINANCE</small></span></div>
      <div className="login-statement"><p className="section-label">ONE FINANCIAL RELATIONSHIP</p><h1>Money, without the mystery.</h1><p>Track cash, self-custody addresses, conversion fees, and settlement evidence from one open ledger.</p></div>
      <div className="login-proof"><span><Check size={16} /> Integer minor-unit accounting</span><span><Check size={16} /> Explicit partner and network fees</span><span><Check size={16} /> Idempotent conversion posting</span></div>
    </section>
    <section className="login-action-panel">
      <div className="login-form"><ShieldCheck size={36} strokeWidth={1.5} /><p className="section-label">CONTROLLED SANDBOX</p><h2>Explore the working ledger.</h2><p>Use the seeded demo identity to test quotes, conversions, wallet registration, and WhatsApp commands. No real funds or blockchain transfers are used.</p>{error && <InlineMessage tone="error">{error}</InlineMessage>}<button className="button primary wide" onClick={enter} disabled={loading}>{loading ? "Starting sandbox…" : "Enter sandbox"}<ArrowRight size={18} /></button><small>By entering, you acknowledge that all balances and settlement references are simulated.</small></div>
    </section>
  </main>;
}
