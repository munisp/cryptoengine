import { useState } from "react";
import { ArrowRight, Check, Fingerprint, ShieldCheck } from "lucide-react";
import { applicationEnvironment, useAuth } from "../auth";
import { InlineMessage } from "../components/UI";

export function LoginPage() {
  const { login, passkeyLogin, loading } = useAuth();
  const [error, setError] = useState("");
  const [email, setEmail] = useState("");
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const enter = async () => {
    setError("");
    try { await login(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not start sign-in"); }
  };
  const enterWithPasskey = async (event: React.FormEvent) => {
    event.preventDefault();
    setError(""); setPasskeyBusy(true);
    try { await passkeyLogin(email); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Passkey sign-in failed"); }
    finally { setPasskeyBusy(false); }
  };
  return <main className="login-page">
    <section className="login-brand-panel">
      <div className="login-brand brand"><span className="brand-mark">A</span><span>ANYTIME<small>OPEN FINANCE</small></span></div>
      <div className="login-statement"><p className="section-label">ONE FINANCIAL RELATIONSHIP</p><h1>Money, without the mystery.</h1><p>Track cash, self-custody addresses, conversion fees, and settlement evidence from one open ledger.</p></div>
      <div className="login-proof"><span><Check size={16} /> Integer minor-unit accounting</span><span><Check size={16} /> Explicit partner and network fees</span><span><Check size={16} /> Idempotent conversion posting</span></div>
    </section>
    <section className="login-action-panel">
      <div className="login-form"><ShieldCheck size={36} strokeWidth={1.5} /><p className="section-label">{applicationEnvironment === "sandbox" ? "CONTROLLED SANDBOX" : "SECURE IDENTITY"}</p><h2>{applicationEnvironment === "sandbox" ? "Explore the working ledger." : "Sign in to Anytime."}</h2><p>{applicationEnvironment === "sandbox" ? "Use the seeded demo identity to test banking, cards, conversions, business tools, and local wallet signing. No real funds move." : "Continue with your organization’s OpenID Connect identity. Step-up verification is requested for sensitive operations."}</p>{error && <InlineMessage tone="error">{error}</InlineMessage>}<button className="button primary wide" onClick={enter} disabled={loading || passkeyBusy}>{loading ? "Starting secure session…" : applicationEnvironment === "sandbox" ? "Enter sandbox" : "Continue with secure sign-in"}<ArrowRight size={18} /></button><small>{applicationEnvironment === "sandbox" ? "By entering, you acknowledge that all balances and settlement references are simulated." : "Authentication is handled by the configured identity provider; Anytime does not collect your password."}</small>
        <form onSubmit={enterWithPasskey} style={{ marginTop: 24, borderTop: "1px solid var(--line)", paddingTop: 20 }}><label>Passkey account email<input type="email" value={email} onChange={(event) => setEmail(event.target.value)} autoComplete="email webauthn" required placeholder="you@example.com" /></label><button className="button secondary wide" disabled={loading || passkeyBusy || !email.trim()}><Fingerprint size={18} />{passkeyBusy ? "Verifying passkey…" : "Sign in with a passkey"}</button><small>Available after you register a passkey in Account security.</small></form>
      </div>
    </section>
  </main>;
}
