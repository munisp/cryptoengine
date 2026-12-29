import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, CheckCircle2, Clock3, ShieldCheck, XCircle } from "lucide-react";
import type { Conversion, Quote, Wallet } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { InlineMessage, money, PageHeader } from "../components/UI";

function toMinor(value: string) {
  if (!/^\d+(\.\d{1,2})?$/.test(value)) throw new Error("Enter a positive USD amount with at most two decimals");
  const [whole = "0", fraction = ""] = value.split(".");
  const minor = Number(whole) * 100 + Number((fraction + "00").slice(0, 2));
  if (minor <= 0 || minor > 1_000_000_000) throw new Error("Amount must be between $0.01 and $10,000,000");
  return String(minor);
}

function receiptCopy(conversion: Conversion) {
  if (conversion.status === "pending") return {
    label: "PROVIDER EXECUTION PENDING",
    title: "Funds reserved. Awaiting settlement.",
    description: "The provider execution has started. Funds remain reserved until a signed provider callback confirms the outcome; no settlement is claimed yet.",
  };
  if (conversion.status === "failed") return {
    label: "CONVERSION FAILED",
    title: "The reservation was released.",
    description: "The provider reported failure. Append-only offset entries restored the reserved cash without changing ledger history.",
  };
  const simulated = conversion.providerMode === "simulator";
  return {
    label: simulated ? "SIMULATED SETTLEMENT COMPLETE" : "SETTLEMENT COMPLETE",
    title: "Conversion posted once.",
    description: "The ledger, risk decision, and outbox events were committed in one database transaction.",
  };
}

export function ConvertPage() {
  const { token } = useAuth();
  const [amount, setAmount] = useState("100.00");
  const [asset, setAsset] = useState("USDC");
  const [network, setNetwork] = useState("ethereum");
  const [destination, setDestination] = useState("0x1111111111111111111111111111111111111111");
  const [wallets, setWallets] = useState<Wallet[]>([]);
  const [quote, setQuote] = useState<Quote | null>(null);
  const [conversion, setConversion] = useState<Conversion | null>(null);
  const [idempotencyKey, setIdempotencyKey] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [expired, setExpired] = useState(false);
  useEffect(() => { if (token) api.wallets(token).then((result) => setWallets(result.items)).catch(() => undefined); }, [token]);
  useEffect(() => {
    if (!quote) return;
    const timer = window.setInterval(() => setExpired(new Date(quote.expiresAt).getTime() <= Date.now()), 500);
    return () => window.clearInterval(timer);
  }, [quote]);
  const requestQuote = async (event: React.FormEvent) => {
    event.preventDefault();
    setError(""); setConversion(null); setBusy(true); setExpired(false);
    try {
      if (!token) return;
      const result = await api.createQuote(token, { asset, network, fundingAmountMinor: toMinor(amount) });
      setQuote(result);
      setIdempotencyKey(crypto.randomUUID());
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create quote"); } finally { setBusy(false); }
  };
  const confirm = async () => {
    if (!token || !quote) return;
    setError(""); setBusy(true);
    try {
      const result = await api.convert(token, { quoteId: quote.id, destinationAddress: destination, idempotencyKey });
      setConversion(result);
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Conversion failed"); } finally { setBusy(false); }
  };
  const reset = () => { setQuote(null); setConversion(null); setError(""); setExpired(false); };
  const receipt = conversion ? receiptCopy(conversion) : null;
  return <div className="page-stack narrow-page"><PageHeader title="Convert cash to stablecoins" description="Review every fee before an idempotent, risk-checked conversion." />
    {conversion && receipt ? <section className="success-receipt">{conversion.status === "pending" ? <Clock3 size={38} /> : conversion.status === "failed" ? <XCircle size={38} /> : <CheckCircle2 size={38} />}<p className="section-label">{receipt.label}</p><h2>{receipt.title}</h2><p>{receipt.description}</p><dl><div><dt>Conversion</dt><dd>{conversion.id}</dd></div><div><dt>Status</dt><dd>{conversion.status}</dd></div><div><dt>Provider</dt><dd>{conversion.provider} · {conversion.providerMode}</dd></div><div><dt>Routing strategy</dt><dd>{conversion.routingStrategy}{quote ? ` · ${quote.candidateCount} candidate${quote.candidateCount === 1 ? "" : "s"}` : ""}</dd></div><div><dt>Provider reference</dt><dd>{conversion.providerReference}</dd></div><div><dt>Settlement reference</dt><dd>{conversion.settlementReference || (conversion.status === "pending" ? "Awaiting signed provider callback" : "Not available")}</dd></div></dl><div className="button-row"><Link className="button primary" to="/activity">View activity<ArrowRight size={17} /></Link><button className="button secondary" onClick={reset}>New conversion</button></div></section> : <>
      <form className="conversion-form" onSubmit={requestQuote}>
        <div className="form-section"><span className="form-index">01</span><div><h2>Fund the quote</h2><p>Amounts are converted to integer USD minor units before calculation.</p></div></div>
        <label className="amount-field"><span>You fund</span><div><span>$</span><input value={amount} onChange={(event) => setAmount(event.target.value)} inputMode="decimal" aria-label="Funding amount in USD" required /><select aria-label="Funding currency" value="USD" disabled><option>USD</option></select></div></label>
        <div className="field-grid"><label>Asset<select value={asset} onChange={(event) => setAsset(event.target.value)}><option>USDC</option><option>USDT</option></select></label><label>Network<select value={network} onChange={(event) => { const value = event.target.value; setNetwork(value); if (value === "ethereum") setDestination("0x1111111111111111111111111111111111111111"); else setDestination(""); }}><option value="ethereum">Ethereum</option><option value="solana">Solana</option><option value="tron">TRON</option></select></label></div>
        <button className="button primary wide" disabled={busy}>{busy ? "Calculating exact fees…" : "Get all-in quote"}<ArrowRight size={18} /></button>
      </form>
      {error && <InlineMessage tone="error">{error}</InlineMessage>}
      {quote && <section className="quote-panel"><div className="section-heading"><div><p className="section-label">QUOTE / {quote.providerMode.toUpperCase()}</p><h2>Review the full cost</h2></div><span className={expired ? "status status-expired" : "status status-open"}>{expired ? "Expired" : "Open"}</span></div>
        <dl className="fee-table"><div><dt>Funding amount</dt><dd>{money(quote.fundingAmountMinor)}</dd></div><div><dt>Vendor fee</dt><dd>{money(quote.vendorFeeMinor)}</dd></div><div><dt>Platform fee</dt><dd>{money(quote.platformFeeMinor)}</dd></div><div><dt>Estimated network fee</dt><dd>{money(quote.networkFeeMinor)}</dd></div><div className="fee-total"><dt>Total fees</dt><dd>{money(quote.totalFeeMinor)}</dd></div><div className="payout-row"><dt>Estimated payout</dt><dd>{money(quote.payoutAmountMinor)} {quote.asset}<small>{quote.network} · {quote.assetDecimals} decimals</small></dd></div></dl>
        <p className="field-hint">Selected route: {quote.provider} · best total fee · {quote.candidateCount} candidate{quote.candidateCount === 1 ? "" : "s"}.</p>
        <div className="destination-section"><label>Destination address<input value={destination} onChange={(event) => setDestination(event.target.value)} minLength={8} maxLength={128} required /></label>{wallets.length > 0 && <label>Use a registered address<select value="" onChange={(event) => { if (event.target.value) setDestination(event.target.value); }}><option value="">Choose a wallet</option>{wallets.filter((wallet) => wallet.network === quote.network).map((wallet) => <option key={wallet.id} value={wallet.address}>{wallet.label} · {wallet.address.slice(0, 10)}…</option>)}</select></label>}<p className="field-hint">Rust validates network-specific syntax. {quote.providerMode === "simulator" ? "No blockchain transfer occurs in sandbox mode." : "Live execution remains pending until a signed provider callback confirms settlement."}</p></div>
        <div className="risk-note"><ShieldCheck size={20} /><span>Confirmation calls the Python risk service. Repeat submissions use the same idempotency key.</span></div>
        <div className="button-row"><button className="button primary" onClick={confirm} disabled={busy || expired || destination.length < 8}>{busy ? (quote.providerMode === "simulator" ? "Posting conversion…" : "Starting provider execution…") : expired ? "Quote expired" : quote.providerMode === "simulator" ? "Confirm sandbox conversion" : "Confirm conversion"}<ArrowRight size={17} /></button><button className="button secondary" onClick={reset} disabled={busy}>Cancel</button></div>
      </section>}
    </>}
  </div>;
}
