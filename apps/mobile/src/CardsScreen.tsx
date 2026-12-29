import { useCallback, useEffect, useState } from "react";
import { Pressable, Switch, Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import type { Card, CardAuthorization, CardControls, CardDispute } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen, money, toMinor } from "./components";
import { colors, styles } from "./theme";

export function CardsScreen() {
  const { token, user } = useAuth();
  const [cards, setCards] = useState<Card[] | null>(null);
  const [authorizations, setAuthorizations] = useState<CardAuthorization[]>([]);
  const [disputes, setDisputes] = useState<CardDispute[]>([]);
  const [selected, setSelected] = useState("");
  const [kind, setKind] = useState<"virtual" | "physical">("virtual");
  const [network, setNetwork] = useState<"visa" | "mastercard">("visa");
  const [spend, setSpend] = useState("100.00");
  const [daily, setDaily] = useState("500.00");
  const [merchant, setMerchant] = useState("Sandbox Market");
  const [category, setCategory] = useState("5411");
  const [authAmount, setAuthAmount] = useState("25.00");
  const [authOnline, setAuthOnline] = useState(true);
  const [disputeAuthorizationId, setDisputeAuthorizationId] = useState("");
  const [disputeAmount, setDisputeAmount] = useState("25.00");
  const [disputeReason, setDisputeReason] = useState("Goods or services not received");
  const [provisionalCredit, setProvisionalCredit] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [cardResult, authResult, disputeResult] = await Promise.all([api.cards(token), api.cardAuthorizations(token), api.cardDisputes(token)]);
      setCards(cardResult.items); setAuthorizations(authResult.items); setDisputes(disputeResult.items);
      setSelected((current) => current || cardResult.items[0]?.id || "");
      setDisputeAuthorizationId((current) => current || authResult.items.find((item) => item.status === "cleared")?.id || "");
      setError("");
    } catch (cause) { setCards([]); setError(cause instanceof Error ? cause.message : "Could not load cards"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);
  const card = cards?.find((item) => item.id === selected);
  const cleared = authorizations.filter((item) => item.status === "cleared");
  const treasury = user?.roles.some((role) => role === "treasury" || role === "ops_admin");

  const run = async (action: () => Promise<string>) => {
    setBusy(true); setError(""); setNotice("");
    try { setNotice(await action()); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Request failed"); }
    finally { setBusy(false); }
  };

  const saveControls = (changes: Partial<CardControls>) => {
    if (!token || !card) return;
    const status: CardControls["status"] = card.status === "frozen" || card.status === "cancelled" ? card.status : "active";
    void run(async () => {
      await api.updateCardControls(token, card.id, {
        status: changes.status ?? status,
        spendLimitMinor: card.spendLimitMinor, dailyLimitMinor: card.dailyLimitMinor,
        atmEnabled: changes.atmEnabled ?? card.atmEnabled,
        onlineEnabled: changes.onlineEnabled ?? card.onlineEnabled,
        internationalEnabled: changes.internationalEnabled ?? card.internationalEnabled,
      });
      return "Issuer controls and local card policy were updated.";
    });
  };

  return <Screen title="Cards & controls" description="Issue cards, enforce channel policy, and exercise exact ledger holds in the authorization simulator.">
    <Text style={styles.note}>Only provider references and the last four digits are stored. No PAN is collected or persisted.</Text>
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Issue a card</Text>
      <Text style={styles.inputLabel}>Form factor</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}><Button title="Virtual" secondary={kind !== "virtual"} onPress={() => setKind("virtual")} /><Button title="Physical" secondary={kind !== "physical"} onPress={() => setKind("physical")} /></View>
      <Text style={styles.inputLabel}>Network</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}><Button title="Visa" secondary={network !== "visa"} onPress={() => setNetwork("visa")} /><Button title="Mastercard" secondary={network !== "mastercard"} onPress={() => setNetwork("mastercard")} /></View>
      <Text style={styles.inputLabel}>Transaction limit (USD)</Text><TextInput style={styles.input} value={spend} onChangeText={setSpend} keyboardType="decimal-pad" />
      <Text style={styles.inputLabel}>Daily limit (USD)</Text><TextInput style={styles.input} value={daily} onChangeText={setDaily} keyboardType="decimal-pad" />
      <Button title="Issue card" disabled={busy || user?.kycStatus !== "approved"} onPress={() => { if (!token) return; void run(async () => {
        const issued = await api.issueCard(token, { kind, network, spendLimitMinor: toMinor(spend), dailyLimitMinor: toMinor(daily), idempotencyKey: Crypto.randomUUID() });
        setSelected(issued.id); return `Simulated ${issued.kind} card ending ${issued.last4} issued.`;
      }); }} />
      {user?.kycStatus !== "approved" && <Text style={styles.muted}>Approved identity verification is required.</Text>}
    </View>
    <Text style={styles.sectionTitle}>Issued cards</Text>
    {!cards ? <Loading /> : cards.length === 0 ? <Text style={styles.muted}>No cards issued.</Text> : cards.map((item) => <Pressable key={item.id} onPress={() => setSelected(item.id)} style={[styles.panel, selected === item.id && { borderColor: colors.royal, borderWidth: 2 }]}>
      <Text style={{ fontWeight: "800", fontSize: 17 }}>{item.kind} {item.network} ···· {item.last4}</Text>
      <Text style={styles.muted}>{item.status} · {item.providerMode}</Text><Text style={styles.muted}>{money(item.spendLimitMinor)} per transaction · {money(item.dailyLimitMinor)} daily</Text>
    </Pressable>)}
    {card && <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Controls for ···· {card.last4}</Text>
      <View style={styles.row}><Text>ATM withdrawals</Text><Switch value={card.atmEnabled} disabled={busy} onValueChange={(value) => saveControls({ atmEnabled: value })} trackColor={{ true: colors.royal }} /></View>
      <View style={styles.row}><Text>Online payments</Text><Switch value={card.onlineEnabled} disabled={busy} onValueChange={(value) => saveControls({ onlineEnabled: value })} trackColor={{ true: colors.royal }} /></View>
      <View style={[styles.row, { marginBottom: 16 }]}><Text>International payments</Text><Switch value={card.internationalEnabled} disabled={busy} onValueChange={(value) => saveControls({ internationalEnabled: value })} trackColor={{ true: colors.royal }} /></View>
      <Button title={card.status === "frozen" ? "Unfreeze card" : "Freeze card"} secondary disabled={busy || card.status === "cancelled"} onPress={() => saveControls({ status: card.status === "frozen" ? "active" : "frozen" })} />
    </View>}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Test authorization</Text>
      <Text style={styles.inputLabel}>Merchant</Text><TextInput style={styles.input} value={merchant} onChangeText={setMerchant} />
      <Text style={styles.inputLabel}>Category (MCC)</Text><TextInput style={styles.input} value={category} onChangeText={setCategory} keyboardType="number-pad" maxLength={4} />
      <Text style={styles.inputLabel}>Amount (USD)</Text><TextInput style={styles.input} value={authAmount} onChangeText={setAuthAmount} keyboardType="decimal-pad" />
      <View style={[styles.row, { marginBottom: 16 }]}><Text>Online transaction</Text><Switch value={authOnline} onValueChange={setAuthOnline} trackColor={{ true: colors.royal }} /></View>
      <Button title="Run simulator" secondary disabled={busy || !card} onPress={() => { if (!token || !card) return; void run(async () => {
        const result = await api.authorizeCard(token, card.id, { merchantName: merchant, merchantCategory: category, amountMinor: toMinor(authAmount), online: authOnline, atm: false, international: false, idempotencyKey: Crypto.randomUUID() });
        return result.status === "approved" ? `Approved ${money(result.amountMinor)} with an exact ledger hold.` : `Declined: ${result.declineReason ?? "policy check"}. No hold was posted.`;
      }); }} />
    </View>
    <Text style={styles.sectionTitle}>Authorization ledger</Text>
    {authorizations.length === 0 ? <Text style={styles.muted}>No authorizations yet.</Text> : authorizations.map((item) => <View key={item.id} style={styles.panel}>
      <Text style={{ fontWeight: "800" }}>{item.merchantName}</Text>
      <Text style={styles.muted}>MCC {item.merchantCategory} · {item.status}</Text>
      <Text style={{ fontSize: 20, fontWeight: "800", marginTop: 7 }}>{money(item.amountMinor)}</Text>
      {item.declineReason && <Text style={styles.muted}>{item.declineReason}</Text>}
      {item.status === "approved" && (treasury ? <View style={[styles.row, { justifyContent: "flex-start", marginTop: 10 }]}>
        <Button title="Clear" disabled={busy} onPress={() => { if (!token) return; void run(async () => { await api.finalizeCardAuthorization(token, item.id, "cleared"); return "Authorization cleared; the original hold remains immutable."; }); }} />
        <Button title="Reverse" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { await api.finalizeCardAuthorization(token, item.id, "reversed"); return "Authorization reversed; the original hold remains immutable."; }); }} />
        <Button title="Expire" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { await api.finalizeCardAuthorization(token, item.id, "expired"); return "Authorization expired; the original hold remains immutable."; }); }} />
      </View> : <Text style={styles.muted}>Treasury authorization is required to finalize this hold.</Text>)}
    </View>)}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Challenge a cleared charge</Text>
      <Text style={styles.muted}>One full or partial dispute is allowed per cleared authorization. Provisional credit is reversed only when sufficient available cash remains.</Text>
      <Text style={styles.inputLabel}>Cleared authorization</Text>
      {cleared.length === 0 ? <Text style={styles.muted}>No cleared authorization is available. Treasury must clear an approved authorization first.</Text> : cleared.map((item) => <Pressable key={item.id} onPress={() => { setDisputeAuthorizationId(item.id); setDisputeAmount((Number(item.amountMinor) / 100).toFixed(2)); }} style={{ paddingVertical: 12, paddingHorizontal: 10, marginBottom: 8, borderWidth: 1, borderColor: disputeAuthorizationId === item.id ? colors.royal : colors.line, borderRadius: 8 }}>
        <Text style={{ fontWeight: "800", color: disputeAuthorizationId === item.id ? colors.royal : colors.ink }}>{item.merchantName} · {money(item.amountMinor)}</Text>
        <Text style={styles.muted}>{item.id.slice(0, 8)} · cleared</Text>
      </Pressable>)}
      <Text style={styles.inputLabel}>Dispute amount (USD)</Text>
      <TextInput style={styles.input} value={disputeAmount} onChangeText={setDisputeAmount} keyboardType="decimal-pad" />
      <Text style={styles.inputLabel}>Reason</Text>
      <TextInput style={styles.input} value={disputeReason} onChangeText={setDisputeReason} maxLength={500} />
      <View style={[styles.row, { marginBottom: 16 }]}><Text style={{ flex: 1, color: colors.ink }}>Issue provisional credit now</Text><Switch value={provisionalCredit} onValueChange={setProvisionalCredit} trackColor={{ true: colors.royal }} /></View>
      <Button title="Open dispute" secondary disabled={busy || !disputeAuthorizationId} onPress={() => { if (!token || !disputeAuthorizationId) return; void run(async () => {
        const result = await api.createCardDispute(token, { authorizationId: disputeAuthorizationId, amountMinor: toMinor(disputeAmount), reason: disputeReason, provisionalCredit, idempotencyKey: Crypto.randomUUID() });
        return `Dispute ${result.id.slice(0, 8)} opened for ${money(result.amountMinor)}${result.provisionalCredit ? " with provisional credit" : " without an immediate credit"}.`;
      }); }} />
    </View>
    <Text style={styles.sectionTitle}>Dispute register</Text>
    {disputes.length === 0 ? <Text style={styles.muted}>No disputes opened.</Text> : disputes.map((item) => <View key={item.id} style={styles.panel}>
      <Text style={{ fontWeight: "800" }}>{item.reason}</Text>
      <Text style={styles.muted}>{item.id.slice(0, 8)} · {item.status} · {item.provisionalCredit ? "provisional credit" : "credit on resolution"}</Text>
      <Text style={{ fontSize: 20, fontWeight: "800", marginTop: 7 }}>{money(item.amountMinor)}</Text>
      {item.resolvedAt && <Text style={styles.muted}>Resolved {item.resolvedAt}</Text>}
      {item.status === "open" && (treasury ? <View style={[styles.row, { justifyContent: "flex-start", marginTop: 10 }]}>
        <Button title="Won" disabled={busy} onPress={() => { if (!token) return; void run(async () => { const result = await api.resolveCardDispute(token, item.id, "won"); return `Dispute marked ${result.status}; any required credit was posted without mutating history.`; }); }} />
        <Button title="Lost" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { const result = await api.resolveCardDispute(token, item.id, "lost"); return `Dispute marked ${result.status}; any provisional-credit correction was posted without mutating history.`; }); }} />
        <Button title="Withdraw" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { const result = await api.resolveCardDispute(token, item.id, "withdrawn"); return `Dispute marked ${result.status}; any provisional-credit correction was posted without mutating history.`; }); }} />
      </View> : <Text style={styles.muted}>Treasury authorization is required to resolve this dispute.</Text>)}
    </View>)}
  </Screen>;
}
