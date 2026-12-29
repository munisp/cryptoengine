import { useEffect, useState } from "react";
import { Link2, MessageCircle, Send, ShieldCheck } from "lucide-react";
import type { WhatsAppReply } from "@anytime/contracts";
import { api } from "../api";
import { useAuth } from "../auth";
import { InlineMessage, PageHeader } from "../components/UI";

interface TranscriptItem { direction: "inbound" | "outbound"; body: string; status?: string }

export function WhatsAppPage() {
  const { token } = useAuth();
  const [status, setStatus] = useState<{ liveConfigured: boolean; webhookPath: string; graphVersion: string } | null>(null);
  const [code, setCode] = useState<{ code: string; expiresAt: string } | null>(null);
  const [phone, setPhone] = useState("+15550001111");
  const [message, setMessage] = useState("HELP");
  const [transcript, setTranscript] = useState<TranscriptItem[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (token) api.whatsAppStatus(token).then(setStatus).catch(() => undefined); }, [token]);
  const createCode = async () => {
    if (!token) return; setError(""); setBusy(true);
    try { setCode(await api.linkCode(token)); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create link code"); } finally { setBusy(false); }
  };
  const send = async (event?: React.FormEvent) => {
    event?.preventDefault(); if (!token) return;
    setError(""); setBusy(true);
    try {
      const result = await api.simulateWhatsApp(token, { phoneNumber: phone, message });
      setTranscript((current) => [...current, { direction: "inbound", body: message }, ...result.replies.map((reply: WhatsAppReply) => ({ direction: "outbound" as const, body: reply.body, status: reply.deliveryStatus }))]);
      setMessage("");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Simulation failed"); } finally { setBusy(false); }
  };
  const useCommand = (command: string) => setMessage(code && command === "LINK <code>" ? `LINK ${code.code}` : command);
  return <div className="page-stack"><PageHeader title="WhatsApp channel" description="The same Go command handler serves the signed Cloud API webhook and this deterministic sandbox simulator." />
    <section className="channel-status"><div><MessageCircle size={22} /><span><strong>{status?.liveConfigured ? "Live Cloud API configured" : "Sandbox recording mode"}</strong><small>{status?.liveConfigured ? `Graph ${status.graphVersion} · outbound delivery enabled` : "Replies are persisted, not sent to Meta"}</small></span></div><code>{status?.webhookPath ?? "/v1/whatsapp/webhook"}</code></section>
    <div className="channel-grid">
      <section className="link-panel"><p className="section-label">01 / LINK IDENTITY</p><h2>Connect a phone number</h2><p>Generate a single-use, ten-minute code. Send it from the WhatsApp number you want to link.</p><button className="button secondary" onClick={createCode} disabled={busy}><Link2 size={18} />Generate link code</button>{code && <div className="link-code"><span>ONE-TIME CODE</span><strong>{code.code}</strong><small>Expires {new Date(code.expiresAt).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })}</small></div>}<div className="risk-note"><ShieldCheck size={18} /><span>WhatsApp supports read-only balance/history and quote creation. It cannot execute conversions.</span></div></section>
      <section className="simulator-panel"><p className="section-label">02 / TEST THE REAL HANDLER</p><h2>Sandbox conversation</h2><form onSubmit={send}><label>Phone number<input value={phone} onChange={(event) => setPhone(event.target.value)} pattern="^\+[1-9][0-9]{7,14}$" required /></label><div className="command-chips">{["HELP", "LINK <code>", "BALANCE", "HISTORY", "QUOTE 100 USDC ethereum"].map((command) => <button type="button" key={command} onClick={() => useCommand(command)}>{command}</button>)}</div><div className="message-composer"><input value={message} onChange={(event) => setMessage(event.target.value)} placeholder="Type a WhatsApp command" aria-label="WhatsApp message" required /><button className="button primary" disabled={busy} aria-label="Send simulated message"><Send size={18} /></button></div></form>
        <div className="transcript" aria-live="polite">{transcript.length === 0 ? <p className="empty-transcript">Generate a code, select LINK &lt;code&gt;, then try BALANCE or a quote.</p> : transcript.map((item, index) => <div className={`chat-bubble ${item.direction}`} key={index}><p>{item.body}</p>{item.status && <small>{item.status}</small>}</div>)}</div>
      </section>
    </div>{error && <InlineMessage tone="error">{error}</InlineMessage>}
  </div>;
}
