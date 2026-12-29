import { useCallback, useEffect, useState } from "react";
import { Eye, Plus, ShieldCheck } from "lucide-react";
import type { Wallet } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill } from "../components/UI";

export function WalletsPage() {
  const { token } = useAuth();
  const [wallets, setWallets] = useState<Wallet[] | null>(null);
  const [showForm, setShowForm] = useState(false);
  const [label, setLabel] = useState("My USDC address");
  const [asset, setAsset] = useState("USDC");
  const [network, setNetwork] = useState("ethereum");
  const [address, setAddress] = useState("0x1111111111111111111111111111111111111111");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(() => {
    if (token) {
      api.wallets(token).then((result) => setWallets(result.items)).catch((cause) => setError(cause instanceof Error ? cause.message : "Could not load wallets"));
    }
  }, [token]);
  useEffect(load, [load]);
  const submit = async (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    setBusy(true); setError("");
    try { await api.createWallet(token, { label, asset, network, address }); setShowForm(false); load(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not register address"); } finally { setBusy(false); }
  };
  return <div className="page-stack"><PageHeader title="Self-custody addresses" description="Register public, watch-only addresses for conversion and portfolio context. Private keys are never sent to this backend." action={<button className="button primary" onClick={() => setShowForm(!showForm)}><Plus size={18} />{showForm ? "Close form" : "Add address"}</button>} />
    <div className="risk-note"><ShieldCheck size={20} /><span>This vertical slice is watch-only. Seed import, transaction signing, and live chain synchronization are intentionally disabled pending independent wallet security review.</span></div>
    {error && <InlineMessage tone="error">{error}</InlineMessage>}
    {showForm && <form className="panel-form" onSubmit={submit}><div className="field-grid"><label>Label<input value={label} onChange={(event) => setLabel(event.target.value)} minLength={2} maxLength={40} required /></label><label>Asset<select value={asset} onChange={(event) => setAsset(event.target.value)}><option>USDC</option><option>USDT</option></select></label></div><div className="field-grid"><label>Network<select value={network} onChange={(event) => { setNetwork(event.target.value); setAddress(event.target.value === "ethereum" ? "0x1111111111111111111111111111111111111111" : ""); }}><option value="ethereum">Ethereum</option><option value="solana">Solana</option><option value="tron">TRON</option></select></label><label>Public address<input value={address} onChange={(event) => setAddress(event.target.value)} minLength={8} maxLength={128} required /></label></div><button className="button primary" disabled={busy}>{busy ? "Validating…" : "Validate and register"}</button></form>}
    {!wallets ? <Loading label="Loading public addresses" /> : wallets.length === 0 ? <EmptyState title="No watch-only addresses" detail="Add a public address to make it available during conversion." /> : <div className="wallet-list">{wallets.map((wallet) => <article className="wallet-row" key={wallet.id}><div className="wallet-icon"><Eye size={20} /></div><div><h3>{wallet.label}</h3><p>{wallet.asset} · {wallet.network}</p><code>{wallet.address}</code></div><div className="wallet-meta"><StatusPill status="watch only" /><span>{wallet.balanceAtomic} base units</span></div></article>)}</div>}
  </div>;
}
