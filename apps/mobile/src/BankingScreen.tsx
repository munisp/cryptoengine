import { useCallback, useEffect, useState } from "react";
import { Pressable, Switch, Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import type { BankAccount, BankTransfer, MojaloopTransfer } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen, money, toMinor } from "./components";
import { colors, styles } from "./theme";

type Rail = "ach" | "wire" | "rtp";

export function BankingScreen() {
  const { token, user } = useAuth();
  const [accounts, setAccounts] = useState<BankAccount[] | null>(null);
  const [transfers, setTransfers] = useState<BankTransfer[]>([]);
  const [payouts, setPayouts] = useState<BankTransfer[]>([]);
  const [mojaloopTransfers, setMojaloopTransfers] = useState<MojaloopTransfer[]>([]);
  const [payeeFspId, setPayeeFspId] = useState("dfsp-example");
  const [payeePartyId, setPayeePartyId] = useState("+2348012345678");
  const [mojaloopAmount, setMojaloopAmount] = useState("100.00");
  const [selectedAccount, setSelectedAccount] = useState("");
  const [rail, setRail] = useState<Rail>("ach");
  const [direction, setDirection] = useState<"push" | "pull">("push");
  const [counterpartyName, setCounterpartyName] = useState("");
  const [counterpartyAccountRef, setCounterpartyAccountRef] = useState("");
  const [amount, setAmount] = useState("250.00");
  const [earlyAvailable, setEarlyAvailable] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [accountResult, transferResult, mojaloopResult, payoutResult] = await Promise.all([api.bankAccounts(token), api.bankTransfers(token), api.mojaloopTransfers(token), api.payouts(token)]);
      setAccounts(accountResult.items);
      setTransfers(transferResult.items);
      setPayouts(payoutResult.items);
      setMojaloopTransfers(mojaloopResult.items);
      setSelectedAccount((current) => current || accountResult.items[0]?.id || "");
      setError("");
    } catch (cause) {
      setAccounts([]);
      setError(cause instanceof Error ? cause.message : "Could not load banking data");
    }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const run = async (action: () => Promise<string>) => {
    setBusy(true); setError(""); setNotice("");
    try { setNotice(await action()); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Request failed"); }
    finally { setBusy(false); }
  };

  const submit = () => {
    if (!token || !selectedAccount) { setError("Open and select a sponsor account first"); return; }
    void run(async () => {
      const instruction = {
        bankAccountId: selectedAccount, rail, counterpartyName, counterpartyAccountRef,
        amountMinor: toMinor(amount), idempotencyKey: Crypto.randomUUID(),
      };
      const transfer = direction === "push"
        ? await api.createPayout(token, instruction)
        : await api.createBankTransfer(token, { ...instruction, direction, earlyAvailable });
      setCounterpartyName(""); setCounterpartyAccountRef("");
      return `${transfer.rail.toUpperCase()} ${transfer.direction} recorded as ${transfer.status}. No real funds moved in sandbox.`;
    });
  };

  return <Screen title="Banking & transfers" description="Sponsor accounts, ACH, wire and RTP with explicit pending availability and settlement corrections.">
    <Text style={styles.note}>All provider activity is simulated. Balances and settlement references do not represent real funds.</Text>
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    <View style={styles.panel}>
      <View style={styles.row}><Text style={styles.sectionTitle}>Sponsor accounts</Text><Button title="Open" onPress={() => void run(async () => {
        if (!token) throw new Error("Sign in first");
        const account = await api.openBankAccount(token); setSelectedAccount(account.id);
        return `Simulated account ending ${account.accountNumberLast4} is ready.`;
      })} disabled={busy || user?.kycStatus !== "approved"} /></View>
      {user?.kycStatus !== "approved" && <Text style={styles.muted}>Approved identity verification is required before opening an account.</Text>}
      {!accounts ? <Loading /> : accounts.length === 0 ? <Text style={styles.muted}>No bank account yet.</Text> : accounts.map((account) => <Pressable key={account.id} onPress={() => setSelectedAccount(account.id)} style={{ paddingVertical: 12, borderBottomWidth: 1, borderBottomColor: colors.line }}>
        <Text style={{ fontWeight: "800", color: selectedAccount === account.id ? colors.royal : colors.ink }}>{account.provider} ···· {account.accountNumberLast4}</Text>
        <Text style={styles.muted}>{account.currency} · {account.status} · {account.providerMode}</Text>
      </Pressable>)}
    </View>
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Move money</Text>
      <Text style={styles.inputLabel}>Direction</Text>
      <View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}>
        <Button title="Push" secondary={direction !== "push"} onPress={() => { setDirection("push"); setEarlyAvailable(false); }} />
        <Button title="Pull (ACH)" secondary={direction !== "pull"} onPress={() => { setDirection("pull"); setRail("ach"); }} />
      </View>
      <Text style={styles.inputLabel}>Rail</Text>
      <View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}>
        {(["ach", "wire", "rtp"] as Rail[]).map((item) => <Button key={item} title={item.toUpperCase()} secondary={rail !== item} disabled={direction === "pull" && item !== "ach"} onPress={() => { setRail(item); setEarlyAvailable(false); }} />)}
      </View>
      <Text style={styles.inputLabel}>Counterparty</Text><TextInput style={styles.input} value={counterpartyName} onChangeText={setCounterpartyName} placeholder="Recipient or originator" />
      <Text style={styles.inputLabel}>External account reference</Text><TextInput style={styles.input} value={counterpartyAccountRef} onChangeText={setCounterpartyAccountRef} autoCapitalize="none" placeholder="Sandbox external reference" />
      <Text style={styles.inputLabel}>Amount (USD)</Text><TextInput style={styles.input} value={amount} onChangeText={setAmount} keyboardType="decimal-pad" />
      {direction === "pull" && <View style={[styles.row, { marginBottom: 16 }]}><Text style={{ flex: 1, color: colors.ink }}>Make funds available before settlement</Text><Switch value={earlyAvailable} onValueChange={setEarlyAvailable} trackColor={{ true: colors.royal }} /></View>}
      <Button title={busy ? "Recording…" : direction === "push" ? "Create payout" : "Initiate transfer"} onPress={submit} disabled={busy || !selectedAccount} />
    </View>
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Mojaloop transfer</Text>
      <Text style={styles.muted}>Prepare a quote and reserve funds. Only an authenticated switch callback can commit or abort settlement.</Text>
      <Text style={styles.inputLabel}>Payee FSP</Text><TextInput style={styles.input} value={payeeFspId} onChangeText={setPayeeFspId} autoCapitalize="none" />
      <Text style={styles.inputLabel}>Payee party</Text><TextInput style={styles.input} value={payeePartyId} onChangeText={setPayeePartyId} autoCapitalize="none" />
      <Text style={styles.inputLabel}>Amount (USD)</Text><TextInput style={styles.input} value={mojaloopAmount} onChangeText={setMojaloopAmount} keyboardType="decimal-pad" />
      <Button title="Prepare Mojaloop transfer" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => {
        const result = await api.createMojaloopTransfer(token, { payeeFspId, payeePartyId, amountMinor: toMinor(mojaloopAmount), currency: "USD", idempotencyKey: Crypto.randomUUID() });
        return `Mojaloop transfer ${result.id.slice(0, 8)} is ${result.state}.`;
      }); }} />
      {mojaloopTransfers.map((item) => <View key={item.id} style={{ marginTop: 12, paddingTop: 12, borderTopWidth: 1, borderTopColor: colors.line }}><Text style={{ fontWeight: "800" }}>{item.payeeFspId} · {item.payeePartyId}</Text><Text style={styles.muted}>{money(item.amountMinor)} · {item.state}{item.failureCode ? ` · ${item.failureCode}` : ""}</Text></View>)}
    </View>
    <Text style={styles.sectionTitle}>Payout register</Text>
    {payouts.length === 0 ? <Text style={styles.muted}>No payouts recorded. Push instructions use the same reservation, settlement, return, and idempotency lifecycle as bank transfers.</Text> : payouts.map((payout) => <View key={payout.id} style={styles.panel}>
      <Text style={{ fontWeight: "800" }}>{payout.counterpartyName}</Text>
      <Text style={styles.muted}>{payout.rail.toUpperCase()} · {payout.status} · {payout.providerMode}</Text>
      <Text style={{ fontSize: 20, fontWeight: "800", marginTop: 7 }}>{money(payout.amountMinor)}</Text>
      <Text style={styles.muted}>Provider reference: {payout.providerReference}</Text>
      {payout.failureCode && <Text style={styles.muted}>Reason: {payout.failureCode}</Text>}
    </View>)}
    <Text style={styles.sectionTitle}>Transfer ledger</Text>
    {transfers.length === 0 ? <Text style={styles.muted}>No transfers recorded.</Text> : transfers.map((transfer) => <View key={transfer.id} style={styles.panel}>
      <Text style={{ fontWeight: "800" }}>{transfer.counterpartyName}</Text>
      <Text style={styles.muted}>{transfer.rail.toUpperCase()} · {transfer.direction} · {transfer.status}{transfer.earlyAvailable ? " · early availability" : ""}</Text>
      <Text style={{ fontSize: 22, fontWeight: "800", marginVertical: 8 }}>{money(transfer.amountMinor)}</Text>
      {transfer.failureCode && <Text style={styles.muted}>Reason: {transfer.failureCode}</Text>}
      {transfer.providerMode === "simulator" && ["pending", "initiated"].includes(transfer.status) && <View style={[styles.row, { justifyContent: "flex-start" }]}><Button title="Settle" disabled={busy} onPress={() => void run(async () => { if (!token) return ""; await api.sandboxBankResult(token, transfer.id, "settled"); return "Simulator settled the transfer and applied ledger availability rules."; })} /><Button title="Return" secondary disabled={busy} onPress={() => void run(async () => { if (!token) return ""; await api.sandboxBankResult(token, transfer.id, "returned"); return "Simulator returned the transfer and posted any required compensation."; })} /></View>}
    </View>)}
  </Screen>;
}
