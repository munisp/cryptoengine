import { useCallback, useEffect, useState } from "react";
import { Pressable, Text, View } from "react-native";
import { useNavigation } from "@react-navigation/native";
import type { Dashboard } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Loading, Message, money, Screen, signedMoney } from "./components";
import { colors, styles } from "./theme";

export function HomeScreen() {
  const { token } = useAuth();
  const navigation = useNavigation<any>();
  const [data, setData] = useState<Dashboard | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    if (token) {
      api.dashboard(token).then(setData).catch((cause) => setError(cause.message));
    }
  }, [token]);
  useEffect(load, [load]);
  return <Screen title={`Good to see you, ${data?.user.fullName.split(" ")[0] ?? "there"}.`} subtitle="Cash, public addresses, and settlement evidence in one open ledger.">
    {error && <Message>{error}</Message>}
    {!data ? <Loading /> : <>
      <View style={[styles.panel, { backgroundColor: colors.royal, borderColor: colors.royal, minHeight: 220, justifyContent: "space-between" }]}>
        <View style={styles.row}><Text style={[styles.label, { color: "#dbe4ff" }]}>AVAILABLE CASH / USD</Text><Text style={[styles.label, { color: "#dbe4ff" }]}>SIMULATED</Text></View>
        <Text style={{ color: colors.light, fontSize: 43, fontWeight: "800", letterSpacing: -2 }}>{money(data.accounts[0]?.balanceMinor ?? "0")}</Text>
        <Text style={{ color: "#dbe4ff", fontSize: 12 }}>Sponsor-bank mirror in the sandbox ledger</Text>
      </View>
      <Pressable style={[styles.button, { marginBottom: 20 }]} onPress={() => navigation.navigate("Convert")}><Text style={styles.buttonText}>New conversion</Text></Pressable>
      <View style={styles.panel}><Text style={styles.sectionTitle}>Ledger integrity</Text>
        <View style={styles.row}><Text style={styles.muted}>Double-entry status</Text><Text style={{ color: data.reconciliation.ledgerBalanced ? colors.positive : colors.negative, fontWeight: "800" }}>{data.reconciliation.ledgerBalanced ? "Balanced" : "Break detected"}</Text></View><View style={styles.divider} />
        <View style={styles.row}><Text style={styles.muted}>Open breaks</Text><Text>{data.reconciliation.unreconciledBreaks}</Text></View><View style={styles.divider} />
        <View style={styles.row}><Text style={styles.muted}>Pending outbox events</Text><Text>{data.reconciliation.pendingOutbox}</Text></View>
      </View>
      <Text style={styles.sectionTitle}>Recent activity</Text>
      {data.recentActivity.map((item) => <View key={`${item.id}-${item.reference}`} style={{ borderBottomColor: colors.line, borderBottomWidth: 1, paddingVertical: 13 }}><View style={styles.row}><View style={{ flex: 1 }}><Text style={{ fontWeight: "700", textTransform: "capitalize" }}>{item.description}</Text><Text style={styles.muted}>{new Date(item.createdAt).toLocaleString()}</Text></View><Text style={{ color: item.amountMinor.startsWith("-") ? colors.ink : colors.positive, fontWeight: "800" }}>{signedMoney(item.amountMinor)}</Text></View></View>)}
    </>}
  </Screen>;
}
