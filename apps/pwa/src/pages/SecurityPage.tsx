import { useCallback, useEffect, useState } from "react";
import { Fingerprint, KeyRound, ShieldCheck, Trash2 } from "lucide-react";
import { startRegistration, type PublicKeyCredentialCreationOptionsJSON } from "@simplewebauthn/browser";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, dateTime } from "../components/UI";

interface Passkey { id: string; credentialId: string; name: string; createdAt: string; lastUsedAt?: string }

export function SecurityPage() {
  const { token, user } = useAuth();
  const [items, setItems] = useState<Passkey[] | null>(null);
  const [name, setName] = useState("This device");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const load = useCallback(async () => {
    if (!token) return;
    try { setItems((await api.passkeys(token)).items); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load passkeys"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const register = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const begin = await api.beginPasskeyRegistration(token);
      const credential = await startRegistration({ optionsJSON: begin.options as PublicKeyCredentialCreationOptionsJSON });
      await api.finishPasskeyRegistration(token, { challengeId: begin.challengeId, name, credential });
      setNotice("Passkey registered. You can now use it to sign in on this device or through your synced authenticator.");
      setName("This device"); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Passkey registration failed"); }
    finally { setBusy(false); }
  };
  const revoke = async (id: string) => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try { await api.revokePasskey(token, id); setNotice("Passkey revoked. Existing sessions expire independently."); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Passkey revocation failed"); }
    finally { setBusy(false); }
  };

  return <div className="page-stack"><PageHeader title="Account security" description={`Passkeys for ${user?.email ?? "your account"}. Authentication uses device biometrics, a PIN, or a security key; Anytime never receives those secrets.`} />
    <div className="risk-note"><ShieldCheck size={20} /><span>Passkeys protect account sign-in. They do not replace or recover a self-custody wallet recovery phrase. Keep a second passkey before revoking your only sign-in method.</span></div>
    <div className="workspace-grid"><section className="workspace-main"><div className="section-heading"><div><p className="section-label">PASSWORDLESS AUTHENTICATION</p><h2>Registered passkeys</h2></div></div>
      {!items ? <Loading label="Loading passkeys" /> : items.length === 0 ? <EmptyState title="No passkeys registered" detail="Register this device below, then use your account email on the sign-in page." /> : <div className="wallet-list">{items.map((item) => <article className="wallet-row" key={item.id}><div className="wallet-icon"><Fingerprint size={20} /></div><div><h3>{item.name}</h3><p>Added {dateTime(item.createdAt)}{item.lastUsedAt ? ` · Last used ${dateTime(item.lastUsedAt)}` : ""}</p><code>{item.credentialId}</code></div><button className="button secondary" disabled={busy} onClick={() => void revoke(item.id)}><Trash2 size={16} />Revoke</button></article>)}</div>}
    </section><aside className="workspace-rail"><form className="rail-form" onSubmit={register}><p className="section-label">NEW AUTHENTICATOR</p><h2>Register a passkey</h2><label>Passkey name<input value={name} onChange={(event) => setName(event.target.value)} minLength={2} maxLength={60} required /></label><button className="button primary wide" disabled={busy || !name.trim()}><KeyRound size={17} />{busy ? "Waiting for authenticator…" : "Create passkey"}</button><small>Your browser will open its native passkey prompt. Registration is bound to this Anytime origin.</small></form></aside></div>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
