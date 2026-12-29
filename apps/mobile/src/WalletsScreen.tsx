import { useCallback, useEffect, useState } from "react";
import { Text, TextInput, View } from "react-native";
import type { Wallet } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Screen } from "./components";
import { styles } from "./theme";

export function WalletsScreen() {
  const { token } = useAuth();
  const [items, setItems] = useState<Wallet[] | null>(null);
  const [label, setLabel] = useState("My USDC address");
  const [network, setNetwork] = useState("ethereum");
  const [address, setAddress] = useState("0x1111111111111111111111111111111111111111");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    if (token) {
      api.wallets(token).then((result) => setItems(result.items)).catch((cause) => setError(cause.message));
    }
  }, [token]);
  useEffect(load, [load]);
  const add = async () => {
    if (!token) return; setBusy(true); setError("");
    try { await api.createWallet(token, { label, asset: "USDC", network, address }); setAddress(""); load(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not register address"); } finally { setBusy(false); }
  };
  return <Screen title="Self-custody" description="Public watch-only addresses only. Private keys are never sent to this backend.">
    <Text style={styles.note}>Seed import, signing, and live chain synchronization remain disabled pending independent wallet security review.</Text>{error && <Message>{error}</Message>}
    <View style={styles.panel}><Text style={styles.sectionTitle}>Register an address</Text><Text style={styles.inputLabel}>Label</Text><TextInput style={styles.input} value={label} onChangeText={setLabel} /><Text style={styles.inputLabel}>Network: {network}</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 12 }]}><Button title="Ethereum" secondary={network !== "ethereum"} onPress={() => { setNetwork("ethereum"); setAddress("0x1111111111111111111111111111111111111111"); }} /><Button title="Solana" secondary={network !== "solana"} onPress={() => setNetwork("solana")} /></View><Text style={styles.inputLabel}>Public address</Text><TextInput style={styles.input} value={address} onChangeText={setAddress} autoCapitalize="none" autoCorrect={false} /><Button title={busy ? "Validating…" : "Validate and register"} onPress={add} disabled={busy} /></View>
    {!items ? <Loading /> : items.map((wallet) => <View key={wallet.id} style={{ borderBottomColor: styles.divider.backgroundColor, borderBottomWidth: 1, paddingVertical: 16 }}><Text style={{ fontWeight: "800" }}>{wallet.label}</Text><Text style={styles.muted}>{wallet.asset} · {wallet.network} · watch-only</Text><Text style={styles.code}>{wallet.address}</Text></View>)}
  </Screen>;
}
