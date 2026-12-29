import { useCallback, useEffect, useState } from "react";
import { Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import type { ExpenseReport, Invoice, MerchantCheckout, MerchantRefund } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen, money, toMinor } from "./components";
import { styles } from "./theme";

type Tab = "invoices" | "checkout" | "expenses";

export function BusinessScreen() {
  const { token } = useAuth();
  const [tab, setTab] = useState<Tab>("invoices");
  const [invoices, setInvoices] = useState<Invoice[] | null>(null);
  const [checkouts, setCheckouts] = useState<MerchantCheckout[]>([]);
  const [refunds, setRefunds] = useState<MerchantRefund[]>([]);
  const [report, setReport] = useState<ExpenseReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [customerName, setCustomerName] = useState("");
  const [customerEmail, setCustomerEmail] = useState("");
  const [description, setDescription] = useState("Professional services");
  const [quantity, setQuantity] = useState("1");
  const [unitAmount, setUnitAmount] = useState("250.00");
  const [invoiceTax, setInvoiceTax] = useState("0.00");
  const [recurrence, setRecurrence] = useState<"none" | "weekly" | "monthly" | "yearly">("none");
  const [asset, setAsset] = useState<"USDC" | "USDT">("USDC");
  const [network, setNetwork] = useState<"ethereum" | "solana" | "tron">("ethereum");
  const [checkoutAmount, setCheckoutAmount] = useState("100.00");
  const [depositAddress, setDepositAddress] = useState("0x1111111111111111111111111111111111111111");
  const [refundCheckoutId, setRefundCheckoutId] = useState("");
  const [refundAmount, setRefundAmount] = useState("10.00");
  const [refundReason, setRefundReason] = useState("Customer return");
  const [merchantName, setMerchantName] = useState("");
  const [category, setCategory] = useState("operations");
  const [expenseAmount, setExpenseAmount] = useState("50.00");
  const [expenseTax, setExpenseTax] = useState("0.00");
  const [notes, setNotes] = useState("");
  const [exportCSV, setExportCSV] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [invoiceResult, checkoutResult, expenseResult, refundResult] = await Promise.all([
        api.invoices(token), api.checkouts(token), api.expenses(token), api.refunds(token),
      ]);
      setInvoices(invoiceResult.items); setCheckouts(checkoutResult.items); setReport(expenseResult); setRefunds(refundResult.items);
      setRefundCheckoutId((current) => current || checkoutResult.items.find((item) => ["settled", "partially_refunded"].includes(item.status))?.id || "");
      setError("");
    } catch (cause) { setInvoices([]); setError(cause instanceof Error ? cause.message : "Could not load business data"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const run = async (action: () => Promise<string>) => {
    setBusy(true); setError(""); setNotice("");
    try { setNotice(await action()); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Request failed"); }
    finally { setBusy(false); }
  };

  const createInvoice = () => {
    if (!token) return;
    void run(async () => {
      const count = Number(quantity);
      if (!Number.isInteger(count) || count < 1) throw new Error("Quantity must be a positive integer");
      const result = await api.createInvoice(token, {
        customerName, customerEmail,
        items: [{ description, quantity: count, unitAmountMinor: toMinor(unitAmount), amountMinor: "0" }],
        taxMinor: toMinor(invoiceTax), recurrence, dueAt: new Date(Date.now() + 72 * 60 * 60 * 1000).toISOString(), publish: true,
      });
      setCustomerName(""); setCustomerEmail("");
      return `${result.invoiceNumber} published for ${money(result.totalMinor)}. The backend recalculated every line item.`;
    });
  };

  return <Screen title="Business workspace" description="Exact invoices, stablecoin checkout, merchant refunds, accounting exports and expense reporting.">
    <View style={[styles.row, { justifyContent: "flex-start", marginBottom: 18, flexWrap: "wrap" }]}>
      <Button title="Invoices" secondary={tab !== "invoices"} onPress={() => setTab("invoices")} />
      <Button title="Checkout" secondary={tab !== "checkout"} onPress={() => setTab("checkout")} />
      <Button title="Expenses" secondary={tab !== "expenses"} onPress={() => setTab("expenses")} />
    </View>
    <View style={{ marginBottom: 16 }}><Button title="Export accounting CSV" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => {
      const csv = await api.accountingExport(token); setExportCSV(csv);
      return `Accounting CSV generated with ${Math.max(0, csv.trim().split("\n").length - 1)} immutable entry rows.`;
    }); }} /></View>
    {exportCSV !== "" && <View style={styles.panel}><Text style={styles.sectionTitle}>Accounting CSV</Text><Text style={styles.muted}>Complete customer transactions with system-side entries included.</Text><TextInput style={[styles.input, { minHeight: 120, textAlignVertical: "top" }]} value={exportCSV} multiline editable={false} selectTextOnFocus /></View>}
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    {(!invoices || !report) ? <Loading /> : <>
      {tab === "invoices" && <>
        <View style={styles.panel}>
          <Text style={styles.sectionTitle}>Bill a customer</Text>
          <Text style={styles.inputLabel}>Customer name</Text><TextInput style={styles.input} value={customerName} onChangeText={setCustomerName} />
          <Text style={styles.inputLabel}>Email</Text><TextInput style={styles.input} value={customerEmail} onChangeText={setCustomerEmail} keyboardType="email-address" autoCapitalize="none" />
          <Text style={styles.inputLabel}>Line item</Text><TextInput style={styles.input} value={description} onChangeText={setDescription} />
          <Text style={styles.inputLabel}>Quantity</Text><TextInput style={styles.input} value={quantity} onChangeText={setQuantity} keyboardType="number-pad" />
          <Text style={styles.inputLabel}>Unit amount (USD)</Text><TextInput style={styles.input} value={unitAmount} onChangeText={setUnitAmount} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Tax (USD)</Text><TextInput style={styles.input} value={invoiceTax} onChangeText={setInvoiceTax} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Recurrence</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap", marginBottom: 14 }]}>{(["none", "weekly", "monthly", "yearly"] as const).map((item) => <Button key={item} title={item} secondary={recurrence !== item} onPress={() => setRecurrence(item)} />)}</View>
          <Button title="Publish invoice" disabled={busy} onPress={createInvoice} />
        </View>
        <Text style={styles.sectionTitle}>Invoice register</Text>
        {invoices.length === 0 ? <Text style={styles.muted}>No invoices yet.</Text> : invoices.map((item) => <View key={item.id} style={styles.panel}>
          <Text style={{ fontWeight: "800" }}>{item.invoiceNumber} · {item.customerName}</Text><Text style={styles.muted}>{item.status} · {item.recurrence} · due {new Date(item.dueAt).toLocaleDateString()}</Text>
          <Text style={{ fontSize: 22, fontWeight: "800", marginVertical: 8 }}>{money(item.totalMinor)}</Text><Text selectable style={styles.code}>Public token: {item.publicToken}</Text>
          {["open", "overdue"].includes(item.status) && <View style={{ marginTop: 12 }}><Button title="Simulate payment" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { const paid = await api.payInvoice(token, item.id); return `${paid.invoiceNumber} marked paid in the simulator.`; }); }} /></View>}
        </View>)}
      </>}
      {tab === "checkout" && <>
        <View style={styles.panel}>
          <Text style={styles.sectionTitle}>Accept stablecoins</Text>
          <Text style={styles.inputLabel}>Asset</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}><Button title="USDC" secondary={asset !== "USDC"} onPress={() => setAsset("USDC")} /><Button title="USDT" secondary={asset !== "USDT"} onPress={() => setAsset("USDT")} /></View>
          <Text style={styles.inputLabel}>Network</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}>{(["ethereum", "solana", "tron"] as const).map((item) => <Button key={item} title={item} secondary={network !== item} onPress={() => { setNetwork(item); setDepositAddress(item === "ethereum" ? "0x1111111111111111111111111111111111111111" : ""); }} />)}</View>
          <Text style={styles.inputLabel}>Amount (USD)</Text><TextInput style={styles.input} value={checkoutAmount} onChangeText={setCheckoutAmount} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Settlement address</Text><TextInput style={styles.input} value={depositAddress} onChangeText={setDepositAddress} autoCapitalize="none" autoCorrect={false} />
          <Button title="Open checkout" disabled={busy} onPress={() => { if (!token) return; void run(async () => { const result = await api.createCheckout(token, { asset, network, amountMinor: toMinor(checkoutAmount), depositAddress }); return `Checkout opened: ${money(result.netMinor)} net after ${money(result.feeMinor)} fee.`; }); }} />
        </View>
        <Text style={styles.sectionTitle}>Merchant checkouts</Text>
        {checkouts.length === 0 ? <Text style={styles.muted}>No checkouts yet.</Text> : checkouts.map((item) => <View key={item.id} style={styles.panel}>
          <Text style={{ fontWeight: "800" }}>{item.asset} · {item.network}</Text><Text style={styles.muted}>{item.status} · {item.providerReference}</Text>
          <Text style={{ fontSize: 20, fontWeight: "800", marginVertical: 8 }}>{money(item.amountMinor)} gross</Text><Text style={styles.muted}>Net {money(item.netMinor)} · fee {money(item.feeMinor)} · refunded {money(item.refundedAmountMinor)}</Text>
          {item.status === "open" && <View style={{ marginTop: 12 }}><Button title="Simulate settlement" secondary disabled={busy} onPress={() => { if (!token) return; void run(async () => { await api.settleCheckout(token, item.id); return "Settlement posted once with separate principal and fee entries."; }); }} /></View>}
          {["settled", "partially_refunded"].includes(item.status) && <View style={{ marginTop: 12 }}><Button title="Select for refund" secondary={refundCheckoutId !== item.id} disabled={busy} onPress={() => { setRefundCheckoutId(item.id); setRefundAmount(((Number(item.amountMinor) - Number(item.refundedAmountMinor)) / 100).toString()); }} /></View>}
        </View>)}
        <View style={styles.panel}>
          <Text style={styles.sectionTitle}>Refund a settled checkout</Text>
          <Text style={styles.muted}>Fee rebates use cumulative exact arithmetic. Live pending refunds reserve net cash until signed provider evidence.</Text>
          <Text style={styles.inputLabel}>Checkout</Text><Text selectable style={styles.code}>{refundCheckoutId || "Select a settled checkout above"}</Text>
          <Text style={styles.inputLabel}>Refund amount (USD)</Text><TextInput style={styles.input} value={refundAmount} onChangeText={setRefundAmount} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Reason</Text><TextInput style={styles.input} value={refundReason} onChangeText={setRefundReason} maxLength={500} />
          <Button title="Create refund" disabled={busy || !refundCheckoutId} onPress={() => { if (!token || !refundCheckoutId) return; void run(async () => {
            const result = await api.createRefund(token, { checkoutId: refundCheckoutId, amountMinor: toMinor(refundAmount), reason: refundReason, idempotencyKey: Crypto.randomUUID() });
            return result.status === "pending" ? "Refund pending. Net cash is reserved until signed provider evidence arrives." : `Simulated refund completed: ${money(result.netMinor)} net debit and ${money(result.feeRebateMinor)} fee rebate.`;
          }); }} />
        </View>
        <Text style={styles.sectionTitle}>Refund register</Text>
        {refunds.length === 0 ? <Text style={styles.muted}>No refunds yet.</Text> : refunds.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.reason}</Text><Text style={styles.muted}>{item.status} · {item.providerMode} · {item.provider}</Text><Text style={{ fontSize: 20, fontWeight: "800", marginVertical: 7 }}>{money(item.amountMinor)} gross</Text><Text style={styles.muted}>Net {money(item.netMinor)} · fee rebate {money(item.feeRebateMinor)}</Text><Text style={styles.muted}>{item.status === "pending" ? "Awaiting signed provider callback" : item.settlementReference || item.providerReference}</Text></View>)}
      </>}
      {tab === "expenses" && <>
        <View style={styles.panel}><Text style={styles.sectionTitle}>Expense report</Text><Text style={{ fontSize: 26, fontWeight: "800" }}>{money(report.totalMinor)}</Text><Text style={styles.muted}>Tax {money(report.taxMinor)} · {Object.keys(report.byCategory).length} categories</Text></View>
        <View style={styles.panel}>
          <Text style={styles.sectionTitle}>Record spend</Text>
          <Text style={styles.inputLabel}>Merchant</Text><TextInput style={styles.input} value={merchantName} onChangeText={setMerchantName} />
          <Text style={styles.inputLabel}>Category</Text><TextInput style={styles.input} value={category} onChangeText={setCategory} />
          <Text style={styles.inputLabel}>Amount (USD)</Text><TextInput style={styles.input} value={expenseAmount} onChangeText={setExpenseAmount} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Included tax (USD)</Text><TextInput style={styles.input} value={expenseTax} onChangeText={setExpenseTax} keyboardType="decimal-pad" />
          <Text style={styles.inputLabel}>Notes</Text><TextInput style={[styles.input, { minHeight: 80, textAlignVertical: "top" }]} value={notes} onChangeText={setNotes} multiline />
          <Button title="Record expense" disabled={busy} onPress={() => { if (!token) return; void run(async () => { const result = await api.createExpense(token, { merchantName, category, amountMinor: toMinor(expenseAmount), taxMinor: toMinor(expenseTax), notes, incurredAt: new Date().toISOString() }); setMerchantName(""); setNotes(""); return `${result.merchantName} expense recorded for ${money(result.amountMinor)}.`; }); }} />
        </View>
        {report.items.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.merchantName}</Text><Text style={styles.muted}>{item.category} · {new Date(item.incurredAt).toLocaleDateString()}</Text><Text style={{ fontSize: 20, fontWeight: "800", marginTop: 7 }}>{money(item.amountMinor)}</Text><Text style={styles.muted}>Included tax {money(item.taxMinor)}</Text>{item.notes && <Text style={styles.muted}>{item.notes}</Text>}</View>)}
      </>}
    </>}
  </Screen>;
}
