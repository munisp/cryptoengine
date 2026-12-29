import { Fragment, useCallback, useEffect, useState } from "react";
import { Download, Eye, KeyRound, Lock, Plus, ShieldCheck, Unlock } from "lucide-react";
import type { VaultAddresses } from "@anytime/wallet";
import { createRecoveryPhrase, isRecoveryPhraseValid, signEvmTransaction, signSolanaTransaction, signTronTransaction, signUtxoTransaction, signXrpTransaction, vaultAddresses } from "@anytime/wallet";
import { parseUnits } from "ethers";
import type { Wallet, WalletBroadcast, WalletBroadcastEvent } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { EmptyState, InlineMessage, Loading, PageHeader, StatusPill, dateTime } from "../components/UI";

export function WalletsPage() {
  const { token } = useAuth();
  const [wallets, setWallets] = useState<Wallet[] | null>(null);
  const [broadcasts, setBroadcasts] = useState<WalletBroadcast[]>([]);
  const [events, setEvents] = useState<Record<string, WalletBroadcastEvent[]>>({});
  const [phrase, setPhrase] = useState("");
  const [phraseInput, setPhraseInput] = useState("");
  const [addresses, setAddresses] = useState<VaultAddresses | null>(null);
  const [showPhrase, setShowPhrase] = useState(false);
  const [backedUp, setBackedUp] = useState(false);
  const [network, setNetwork] = useState("ethereum");
  const [transaction, setTransaction] = useState({ to: "0x2222222222222222222222222222222222222222", value: "0.001", nonce: "0", chainId: "11155111", gasLimit: "21000", maxFee: "20", priorityFee: "1" });
  const [rawPayload, setRawPayload] = useState("");
  const [signedPayload, setSignedPayload] = useState("");
  const [selectedWallet, setSelectedWallet] = useState("");
  const [label, setLabel] = useState("My public address");
  const [watchNetwork, setWatchNetwork] = useState("ethereum");
  const [watchAddress, setWatchAddress] = useState("0x1111111111111111111111111111111111111111");
  const [showWatchForm, setShowWatchForm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [walletResult, broadcastResult] = await Promise.all([api.wallets(token), api.walletBroadcasts(token)]);
      setWallets(walletResult.items); setBroadcasts(broadcastResult.items);
      setSelectedWallet((current) => current || walletResult.items[0]?.id || ""); setError("");
    } catch (cause) { setWallets([]); setError(cause instanceof Error ? cause.message : "Could not load wallets"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const unlock = (nextPhrase: string) => {
    setError(""); setNotice("");
    try {
      if (!isRecoveryPhraseValid(nextPhrase)) throw new Error("Enter a valid 12- or 24-word BIP-39 recovery phrase");
      setPhrase(nextPhrase); setAddresses(vaultAddresses(nextPhrase)); setBackedUp(false); setSignedPayload("");
      setNotice("Vault unlocked in memory only. The recovery phrase has not left this browser tab.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Vault could not be opened"); }
  };
  const generate = () => unlock(createRecoveryPhrase());
  const lock = () => { setPhrase(""); setPhraseInput(""); setAddresses(null); setBackedUp(false); setShowPhrase(false); setSignedPayload(""); setNotice("Vault locked; in-memory secrets cleared from application state."); };

  const sign = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!phrase || !backedUp) { setError("Confirm the offline backup before signing"); return; }
    setBusy(true); setError(""); setNotice(""); setSignedPayload("");
    try {
      let signed: string;
      if (network === "ethereum") {
        signed = await signEvmTransaction(phrase, {
          to: transaction.to, value: parseUnits(transaction.value, 18), nonce: Number(transaction.nonce), chainId: BigInt(transaction.chainId), gasLimit: BigInt(transaction.gasLimit),
          maxFeePerGas: parseUnits(transaction.maxFee, "gwei"), maxPriorityFeePerGas: parseUnits(transaction.priorityFee, "gwei"), type: 2,
        });
      } else if (network === "solana") signed = signSolanaTransaction(phrase, rawPayload);
      else if (network === "bitcoin" || network === "litecoin") signed = signUtxoTransaction(phrase, rawPayload, network);
      else if (network === "xrp") signed = signXrpTransaction(phrase, JSON.parse(rawPayload) as Record<string, unknown>);
      else signed = `0x${signTronTransaction(phrase, rawPayload)}`;
      setSignedPayload(signed); setNotice("Transaction signed locally. Only signed bytes can be submitted for broadcast.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Local signing failed"); } finally { setBusy(false); }
  };

  const networkWallets = (wallets ?? []).filter((wallet) => wallet.network === network);
  const relayWallet = networkWallets.find((wallet) => wallet.id === selectedWallet) ?? networkWallets[0];
  const broadcast = async () => {
    if (!token || !relayWallet || !signedPayload) { setError("Register and select a public address for the signing network"); return; }
    setBusy(true); setError("");
    try {
      const ethereum = network === "ethereum";
      const resourceBudget = ethereum ? { chainId: transaction.chainId, gasLimit: transaction.gasLimit, maxFeePerGasGwei: transaction.maxFee, maxPriorityFeePerGasGwei: transaction.priorityFee } : { network };
      const networkFeeAtomic = ethereum ? (parseUnits(transaction.maxFee, "gwei") * BigInt(transaction.gasLimit)).toString() : "0";
      const result = await api.broadcastSigned(token, { walletId: relayWallet.id, signedPayload, networkFeeAtomic, nonce: ethereum ? transaction.nonce : "0", resourceBudget });
      setNotice(`Signed payload ${result.status}; no private key or recovery phrase was transmitted.`); setSignedPayload(""); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Broadcast failed"); } finally { setBusy(false); }
  };

  const updateBroadcast = async (action: () => Promise<unknown>, message: string) => {
    setBusy(true); setError(""); setNotice("");
    try { await action(); if (message) setNotice(message); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Wallet lifecycle update failed"); }
    finally { setBusy(false); }
  };
  const toggleEvents = async (id: string) => {
    if (events[id]) { setEvents((current) => { const next = { ...current }; delete next[id]; return next; }); return; }
    if (!token) return;
    try { const result = await api.broadcastEvents(token, id); setEvents((current) => ({ ...current, [id]: result.items })); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load immutable lifecycle events"); }
  };

  const registerAddress = async (event: React.FormEvent) => {
    event.preventDefault(); if (!token) return;
    setBusy(true); setError("");
    try {
      const nativeAssets: Record<string, string> = { bitcoin: "BTC", ethereum: "ETH", solana: "SOL", litecoin: "LTC", xrp: "XRP", tron: "TRX" };
      const asset = nativeAssets[watchNetwork] ?? "USDC";
      await api.createWallet(token, { label, asset, network: watchNetwork, address: watchAddress }); setShowWatchForm(false); setNotice("Public watch-only address registered."); await load();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Address registration failed"); } finally { setBusy(false); }
  };

  if (!wallets) return <Loading label="Loading wallet vault" />;
  return <div className="page-stack">
    <PageHeader title="Wallet vault & addresses" description="Generate or import BIP-39 keys locally, sign transactions on this device, and submit only signed payloads. Watch-only addresses remain available separately." action={phrase ? <button className="button secondary" onClick={lock}><Lock size={17} />Lock vault</button> : <button className="button primary" onClick={generate}><KeyRound size={17} />Generate recovery phrase</button>} />
    <div className="risk-note"><ShieldCheck size={20} /><span>Never share the recovery phrase. The backend never receives it or a private key. Browser vault state is memory-only and disappears when this tab is closed or locked.</span></div>
    {!phrase ? <section className="vault-unlock"><div><p className="section-label">LOCAL VAULT</p><h2>Import an existing phrase</h2><p>Paste a BIP-39 phrase to derive Bitcoin, Ethereum, Solana, Litecoin, XRP and TRON addresses. Generation uses the browser’s cryptographic random source.</p></div><form onSubmit={(event) => { event.preventDefault(); unlock(phraseInput); }}><label>Recovery phrase<textarea value={phraseInput} onChange={(event) => setPhraseInput(event.target.value)} placeholder="twelve words separated by spaces" autoComplete="off" spellCheck={false} required /></label><button className="button secondary" disabled={!phraseInput.trim()}><Unlock size={17} />Validate and unlock</button></form></section> : <>
      <section className="vault-addresses"><div className="section-heading"><div><p className="section-label">UNLOCKED IN MEMORY</p><h2>Derived public addresses</h2></div><button className="text-link" onClick={() => setShowPhrase(!showPhrase)}>{showPhrase ? "Hide" : "Reveal"} recovery phrase</button></div><div className="address-grid">{addresses && Object.entries(addresses).map(([chain, address]) => <div key={chain}><span>{chain}</span><code>{address}</code><button onClick={() => { setWatchNetwork(chain); setWatchAddress(address); setShowWatchForm(true); }}>Register public address</button></div>)}</div>{showPhrase && <div className="recovery-phrase"><strong>{phrase}</strong><p>Write this phrase down offline. Anyone with it can control the wallet.</p></div>}<label className="check-row backup-check"><input type="checkbox" checked={backedUp} onChange={(event) => setBackedUp(event.target.checked)} /><span>I stored the recovery phrase offline and understand it cannot be recovered by Anytime.</span></label></section>
      <div className="workspace-grid"><section className="workspace-main"><form className="rail-form signing-form" onSubmit={sign}><p className="section-label">LOCAL SIGNING</p><h2>Sign a transaction</h2><label>Network<select value={network} onChange={(event) => { setNetwork(event.target.value); setSignedPayload(""); }}><option value="bitcoin">Bitcoin</option><option value="ethereum">Ethereum / Sepolia</option><option value="solana">Solana</option><option value="litecoin">Litecoin</option><option value="xrp">XRP Ledger</option><option value="tron">TRON</option></select></label>{network === "ethereum" ? <><label>Destination<input value={transaction.to} onChange={(event) => setTransaction({ ...transaction, to: event.target.value })} required /></label><div className="field-grid"><label>Value (native token)<input inputMode="decimal" value={transaction.value} onChange={(event) => setTransaction({ ...transaction, value: event.target.value })} /></label><label>Nonce<input type="number" min="0" value={transaction.nonce} onChange={(event) => setTransaction({ ...transaction, nonce: event.target.value })} /></label></div><div className="field-grid"><label>Chain ID<input type="number" value={transaction.chainId} onChange={(event) => setTransaction({ ...transaction, chainId: event.target.value })} /></label><label>Gas limit<input type="number" value={transaction.gasLimit} onChange={(event) => setTransaction({ ...transaction, gasLimit: event.target.value })} /></label></div><div className="field-grid"><label>Max fee (gwei)<input inputMode="decimal" value={transaction.maxFee} onChange={(event) => setTransaction({ ...transaction, maxFee: event.target.value })} /></label><label>Priority fee (gwei)<input inputMode="decimal" value={transaction.priorityFee} onChange={(event) => setTransaction({ ...transaction, priorityFee: event.target.value })} /></label></div></> : <label>{network === "solana" ? "Serialized unsigned transaction (base64)" : network === "bitcoin" || network === "litecoin" ? "Unsigned PSBT (base64)" : network === "xrp" ? "Unsigned XRP transaction (JSON)" : "Raw transaction bytes (hex)"}<textarea value={rawPayload} onChange={(event) => setRawPayload(event.target.value)} required spellCheck={false} /></label>}<button className="button primary wide" disabled={busy || !backedUp}>Sign on this device</button>{signedPayload && <div className="signed-output"><p className="section-label">SIGNED PAYLOAD</p><code>{signedPayload}</code><label>Broadcast wallet<select value={selectedWallet} onChange={(event) => setSelectedWallet(event.target.value)}><option value="">Select matching address</option>{networkWallets.map((wallet) => <option key={wallet.id} value={wallet.id}>{wallet.label} · {wallet.address.slice(0, 12)}…</option>)}</select></label><button type="button" className="button secondary wide" onClick={() => void broadcast()} disabled={!selectedWallet || busy}><Download size={17} />Broadcast signed bytes</button></div>}</form></section><aside className="workspace-rail"><div className="rail-form"><p className="section-label">SECURITY BOUNDARY</p><h2>What leaves this tab?</h2><dl className="metric-list"><div><dt>Recovery phrase</dt><dd>Never</dd></div><div><dt>Private keys</dt><dd>Never</dd></div><div><dt>Public addresses</dt><dd>On registration</dd></div><div><dt>Signed transaction</dt><dd>On broadcast</dd></div></dl></div></aside></div>
    </>}
    <div className="section-heading section-spaced"><div><p className="section-label">PUBLIC ADDRESS BOOK</p><h2>Watch-only addresses</h2></div><button className="button secondary" onClick={() => setShowWatchForm(!showWatchForm)}><Plus size={17} />Add address</button></div>
    {showWatchForm && <form className="panel-form" onSubmit={registerAddress}><div className="field-grid"><label>Label<input value={label} onChange={(event) => setLabel(event.target.value)} required /></label><label>Network<select value={watchNetwork} onChange={(event) => setWatchNetwork(event.target.value)}><option value="bitcoin">Bitcoin</option><option value="ethereum">Ethereum</option><option value="solana">Solana</option><option value="litecoin">Litecoin</option><option value="xrp">XRP Ledger</option><option value="tron">TRON</option></select></label></div><label>Public address<input value={watchAddress} onChange={(event) => setWatchAddress(event.target.value)} required /></label><button className="button primary" disabled={busy}>Validate and register</button></form>}
    {wallets.length === 0 ? <EmptyState title="No public addresses" detail="Register a derived or external public address. No secret material is required." /> : <div className="wallet-list">{wallets.map((wallet) => <article className="wallet-row" key={wallet.id}><div className="wallet-icon"><Eye size={20} /></div><div><h3>{wallet.label}</h3><p>{wallet.asset} · {wallet.network}</p><code>{wallet.address}</code></div><div className="wallet-meta"><StatusPill status="watch only" /><span>{wallet.balanceAtomic} base units</span></div></article>)}</div>}
    <div className="section-heading section-spaced"><div><p className="section-label">RELAY HISTORY</p><h2>Signed broadcasts and finality</h2></div><button className="button secondary" disabled={busy || !token} onClick={() => token && void updateBroadcast(() => api.reconcileBroadcasts(token).then((summary) => setNotice(`Reconciled ${summary.examined} broadcasts: ${summary.updated} updated, ${summary.failed} failed.`)), "")}>Reconcile all</button></div>{broadcasts.length > 0 && <div className="data-table-wrap"><table className="data-table"><thead><tr><th>Transaction</th><th>Status</th><th>Finality</th><th>Actions</th></tr></thead><tbody>{broadcasts.map((item) => <Fragment key={item.id}><tr><td><strong>{item.transactionHash || "Awaiting relay"}</strong><small>{dateTime(item.createdAt)} · {item.providerReference}</small><small>Nonce {item.nonce} · fee {item.networkFeeAtomic} atomic · version {item.version}</small>{item.replacementHash && <small>Replacement {item.replacementHash}</small>}</td><td><StatusPill status={item.status} />{item.providerObservedAt && <small>Observed {dateTime(item.providerObservedAt)}</small>}</td><td>{item.confirmations} / {item.requiredConfirmations}<small>{item.confirmations >= item.requiredConfirmations && item.status === "confirmed" ? "Finality threshold reached" : "Awaiting finality"}</small></td><td><div className="table-actions"><button className="table-action" disabled={busy} onClick={() => token && void updateBroadcast(() => api.refreshBroadcast(token, item.id), "Provider observation refreshed.")}>Refresh</button><button className="table-action" aria-expanded={Boolean(events[item.id])} onClick={() => void toggleEvents(item.id)}>{events[item.id] ? "Hide events" : "Events"}</button>{["failed", "dropped", "reorged"].includes(item.status) && <button className="table-action" disabled={busy} onClick={() => token && void updateBroadcast(() => api.retryBroadcast(token, item.id), "Signed payload queued for rebroadcast.")}>Rebroadcast</button>}</div></td></tr>{events[item.id] && <tr><td colSpan={4}><strong>Immutable provider observations</strong>{events[item.id]?.length === 0 ? <small>No lifecycle events recorded.</small> : events[item.id]?.map((event) => <small key={event.id}>#{event.id} · {event.fromStatus || "created"} → {event.toStatus} · {event.confirmations} confirmations · {dateTime(event.createdAt)}{Object.keys(event.detail ?? {}).length ? ` · ${JSON.stringify(event.detail)}` : ""}</small>)}</td></tr>}</Fragment>)}</tbody></table></div>}
    {error && <InlineMessage tone="error">{error}</InlineMessage>}{notice && <InlineMessage tone="success">{notice}</InlineMessage>}
  </div>;
}
