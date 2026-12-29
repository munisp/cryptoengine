import { useEffect, useState } from "react";
import { Pressable, Text, View } from "react-native";
import type { ActivityItem } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Loading, Message, Screen, signedMoney } from "./components";
import { colors, styles } from "./theme";

export function ActivityScreen() {
  const { token } = useAuth();
  const [items, setItems] = useState<ActivityItem[] | null>(null);
  const [filter, setFilter] = useState("all");
  const [expanded, setExpanded] = useState<string | null>(null);
  const [error, setError] = useState("");
  useEffect(() => { if (token) api.activity(token).then((result) => setItems(result.items)).catch((cause) => setError(cause.message)); }, [token]);
  const visible = (items ?? []).filter((item) => filter === "all" || (filter === "credit" ? !item.amountMinor.startsWith("-") : item.amountMinor.startsWith("-")));
  return <Screen title="Activity" description="Every customer-balance movement, linked to its immutable ledger transaction.">
    <View style={[styles.row, { justifyContent: "flex-start", marginBottom: 16 }]}>{[["all", "All"], ["credit", "Money in"], ["debit", "Money out"]].map(([value, label]) => <Pressable key={value} onPress={() => setFilter(value ?? "all")} style={{ paddingVertical: 10, paddingHorizontal: 12, borderBottomWidth: value === filter ? 2 : 0, borderBottomColor: colors.royal }}><Text style={{ color: value === filter ? colors.royal : colors.muted, fontWeight: "700", fontSize: 12 }}>{label}</Text></Pressable>)}</View>
    {error && <Message>{error}</Message>}{!items ? <Loading /> : visible.map((item) => {
      const open = expanded === item.id;
      return <View key={`${item.id}-${item.reference}`} style={{ borderBottomColor: colors.line, borderBottomWidth: 1 }}><Pressable onPress={() => setExpanded(open ? null : item.id)} style={[styles.row, { paddingVertical: 16 }]}><View style={{ flex: 1 }}><Text style={{ fontWeight: "700", textTransform: "capitalize" }}>{item.description}</Text><Text style={styles.muted}>{new Date(item.createdAt).toLocaleDateString()}</Text></View><View><Text style={{ textAlign: "right", fontWeight: "800", color: item.amountMinor.startsWith("-") ? colors.ink : colors.positive }}>{signedMoney(item.amountMinor)}</Text><Text style={[styles.muted, { textAlign: "right" }]}>{item.status}</Text></View></Pressable>{open && <View style={{ paddingBottom: 16 }}><Text style={styles.code}>{item.reference}</Text><Text style={styles.code}>{item.id}</Text>{item.providerMode && <Text style={styles.code}>Partner mode: {item.providerMode}</Text>}</View>}</View>;
    })}
  </Screen>;
}
