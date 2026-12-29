import { useState } from "react";
import { Pressable, Text, TextInput, View } from "react-native";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Message, Screen } from "./components";
import { colors, styles } from "./theme";

interface ChatItem { direction: "inbound" | "outbound"; body: string; status?: string }

export function ChannelScreen() {
  const { token } = useAuth();
  const [code, setCode] = useState("");
  const [phone, setPhone] = useState("+15550001111");
  const [message, setMessage] = useState("HELP");
  const [items, setItems] = useState<ChatItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const createCode = async () => {
    if (!token) return; setBusy(true); setError("");
    try { setCode((await api.linkCode(token)).code); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create code"); } finally { setBusy(false); }
  };
  const send = async () => {
    if (!token) return; setBusy(true); setError("");
    try {
      const result = await api.simulateWhatsApp(token, { phoneNumber: phone, message });
      setItems((current) => [...current, { direction: "inbound", body: message }, ...result.replies.map((reply) => ({ direction: "outbound" as const, body: reply.body, status: reply.deliveryStatus }))]); setMessage("");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Simulation failed"); } finally { setBusy(false); }
  };
  return <Screen title="WhatsApp" description="Exercise the same Go handler used by the signed Cloud API webhook.">
    {error && <Message>{error}</Message>}<View style={styles.panel}><Text style={styles.sectionTitle}>Link a phone number</Text><Text style={styles.muted}>Generate a single-use, ten-minute code, then send it from WhatsApp.</Text><View style={{ height: 12 }} /><Button title="Generate link code" secondary onPress={createCode} disabled={busy} />{code && <Text style={{ fontFamily: "monospace", fontSize: 34, color: colors.royal, textAlign: "center", marginTop: 18, letterSpacing: 5 }}>{code}</Text>}</View>
    <View style={styles.panel}><Text style={styles.sectionTitle}>Sandbox conversation</Text><Text style={styles.inputLabel}>Phone number</Text><TextInput style={styles.input} value={phone} onChangeText={setPhone} autoCapitalize="none" />
      <View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap", marginBottom: 12 }]}>{["HELP", code ? `LINK ${code}` : "LINK <code>", "BALANCE", "HISTORY", "QUOTE 100 USDC ethereum"].map((command) => <Pressable key={command} onPress={() => setMessage(command)} style={{ padding: 8 }}><Text style={{ color: colors.royal, fontSize: 11, fontWeight: "700" }}>{command}</Text></Pressable>)}</View>
      <TextInput style={styles.input} value={message} onChangeText={setMessage} placeholder="Type a command" autoCapitalize="characters" /><Button title={busy ? "Processing…" : "Send simulated message"} onPress={send} disabled={busy} />
    </View>
    {items.map((item, index) => <View key={index} style={{ maxWidth: "90%", alignSelf: item.direction === "inbound" ? "flex-start" : "flex-end", backgroundColor: item.direction === "inbound" ? colors.surface : colors.royal, padding: 13, borderRadius: 14, marginBottom: 10 }}><Text style={{ color: item.direction === "inbound" ? colors.ink : colors.light, fontSize: 13 }}>{item.body}</Text>{item.status && <Text style={{ color: colors.light, fontSize: 10, marginTop: 4 }}>{item.status}</Text>}</View>)}
  </Screen>;
}
