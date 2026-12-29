import { useCallback, useEffect, useState } from "react";
import { Alert, Pressable, Switch, Text, TextInput, View } from "react-native";
import * as Crypto from "expo-crypto";
import * as SecureStore from "expo-secure-store";
import { parseUnits } from "ethers";
import type { Wallet, WalletBroadcast, WalletBroadcastEvent } from "@anytime/contracts";
import { createRecoveryPhrase, isRecoveryPhraseValid, signEvmTransaction, signSolanaTransaction, signTronTransaction, signUtxoTransaction, signXrpTransaction, vaultAddresses, type VaultAddresses } from "@anytime/wallet";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Loading, Message, Notice, Screen } from "./components";
import { colors, styles } from "./theme";

const VAULT_KEY = "anytime_wallet_vault";
const VAULT_FLAG = "anytime_wallet_vault_present";
type Network = "bitcoin" | "ethereum" | "solana" | "litecoin" | "xrp" | "tron";
const networks: Network[] = ["bitcoin", "ethereum", "solana", "litecoin", "xrp", "tron"];
const nativeAssets = { bitcoin: "BTC", ethereum: "ETH", solana: "SOL", litecoin: "LTC", xrp: "XRP", tron: "TRX" } as const;

export function WalletsScreen() {
  const { token } = useAuth();
  const [wallets, setWallets] = useState<Wallet[] | null>(null);
  const [broadcasts, setBroadcasts] = useState<WalletBroadcast[]>([]);
  const [events, setEvents] = useState<Record<string, WalletBroadcastEvent[]>>({});
  const [phrase, setPhrase] = useState("");
  const [phraseInput, setPhraseInput] = useState("");
  const [addresses, setAddresses] = useState<VaultAddresses | null>(null);
  const [hasStoredVault, setHasStoredVault] = useState(false);
  const [showPhrase, setShowPhrase] = useState(false);
  const [backedUp, setBackedUp] = useState(false);
  const [network, setNetwork] = useState<Network>("ethereum");
  const [destination, setDestination] = useState("0x2222222222222222222222222222222222222222");
  const [value, setValue] = useState("0.001");
  const [nonce, setNonce] = useState("0");
  const [chainId, setChainId] = useState("11155111");
  const [gasLimit, setGasLimit] = useState("21000");
  const [maxFee, setMaxFee] = useState("20");
  const [priorityFee, setPriorityFee] = useState("1");
  const [rawPayload, setRawPayload] = useState("");
  const [signedPayload, setSignedPayload] = useState("");
  const [selectedWallet, setSelectedWallet] = useState("");
  const [watchLabel, setWatchLabel] = useState("My public address");
  const [watchNetwork, setWatchNetwork] = useState<Network>("ethereum");
  const [watchAddress, setWatchAddress] = useState("0x1111111111111111111111111111111111111111");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const [walletResult, broadcastResult, vaultFlag] = await Promise.all([
        api.wallets(token), api.walletBroadcasts(token), SecureStore.getItemAsync(VAULT_FLAG),
      ]);
      setWallets(walletResult.items); setBroadcasts(broadcastResult.items); setHasStoredVault(vaultFlag === "1"); setError("");
    } catch (cause) { setWallets([]); setError(cause instanceof Error ? cause.message : "Could not load wallets"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const saveAndUnlock = async (nextPhrase: string) => {
    if (!isRecoveryPhraseValid(nextPhrase)) throw new Error("Enter a valid BIP-39 recovery phrase");
    if (!await SecureStore.isAvailableAsync()) throw new Error("Secure device storage is unavailable");
    const normalized = nextPhrase.trim().toLowerCase().split(/\s+/).join(" ");
    await SecureStore.setItemAsync(VAULT_KEY, normalized, {
      requireAuthentication: true,
      authenticationPrompt: "Authenticate to protect your Anytime wallet vault",
      keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY,
    });
    await SecureStore.setItemAsync(VAULT_FLAG, "1");
    setPhrase(normalized); setAddresses(vaultAddresses(normalized)); setHasStoredVault(true);
    setBackedUp(false); setSignedPayload(""); setPhraseInput("");
    setNotice("Vault saved with device authentication and unlocked in memory. No secret material was sent to the backend.");
  };

  const generate = async () => {
    setBusy(true); setError(""); setNotice("");
    try { const entropy = await Crypto.getRandomBytesAsync(16); await saveAndUnlock(createRecoveryPhrase(new Uint8Array(entropy))); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Vault generation failed"); }
    finally { setBusy(false); }
  };

  const unlockSaved = async () => {
    setBusy(true); setError(""); setNotice("");
    try {
      const saved = await SecureStore.getItemAsync(VAULT_KEY, { requireAuthentication: true, authenticationPrompt: "Authenticate to unlock your Anytime wallet vault" });
      if (!saved) throw new Error("No saved vault was found on this device");
      setPhrase(saved); setAddresses(vaultAddresses(saved)); setBackedUp(true); setSignedPayload("");
      setNotice("Vault unlocked after device authentication. The recovery phrase remains off the API.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Vault could not be unlocked"); }
    finally { setBusy(false); }
  };

  const lock = () => {
    setPhrase(""); setPhraseInput(""); setAddresses(null); setBackedUp(false); setShowPhrase(false); setSignedPayload("");
    setNotice("Vault locked and in-memory secrets cleared. The encrypted device copy remains available.");
  };

  const deleteVault = () => {
    Alert.alert("Delete saved vault?", "This removes the recovery phrase from this device. Your offline backup is the only way to restore it.", [
      { text: "Cancel", style: "cancel" },
      { text: "Delete", style: "destructive", onPress: () => {
        void Promise.all([SecureStore.deleteItemAsync(VAULT_KEY), SecureStore.deleteItemAsync(VAULT_FLAG)]).then(() => {
          lock(); setHasStoredVault(false); setNotice("Saved vault deleted from this device.");
        }).catch(() => setError("Could not delete the saved vault"));
      } },
    ]);
  };

  const sign = async () => {
    if (!phrase || !backedUp) { setError("Unlock the vault and confirm the offline backup before signing"); return; }
    setBusy(true); setError(""); setNotice(""); setSignedPayload("");
    try {
      let signed: string;
      if (network === "ethereum") {
        signed = await signEvmTransaction(phrase, {
          to: destination, value: parseUnits(value, 18), nonce: Number(nonce), chainId: BigInt(chainId), gasLimit: BigInt(gasLimit),
          maxFeePerGas: parseUnits(maxFee, "gwei"), maxPriorityFeePerGas: parseUnits(priorityFee, "gwei"), type: 2,
        });
      } else if (network === "solana") signed = signSolanaTransaction(phrase, rawPayload);
      else if (network === "bitcoin" || network === "litecoin") signed = signUtxoTransaction(phrase, rawPayload, network);
      else if (network === "xrp") signed = signXrpTransaction(phrase, JSON.parse(rawPayload) as Record<string, unknown>);
      else signed = `0x${signTronTransaction(phrase, rawPayload)}`;
      setSignedPayload(signed); setNotice("Transaction signed locally. Only signed bytes can be submitted for relay.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Local signing failed"); }
    finally { setBusy(false); }
  };

  const register = async (label: string, targetNetwork: Network, address: string) => {
    if (!token) return;
    setBusy(true); setError("");
    try { await api.createWallet(token, { label, asset: nativeAssets[targetNetwork], network: targetNetwork, address }); setNotice("Public watch-only address registered. No secret material was transmitted."); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Address registration failed"); }
    finally { setBusy(false); }
  };

  const networkWallets = (wallets ?? []).filter((wallet) => wallet.network === network);
  const relayWallet = networkWallets.find((wallet) => wallet.id === selectedWallet) ?? networkWallets[0];
  const broadcast = async () => {
    if (!token || !relayWallet || !signedPayload) { setError("Select a registered public address and sign a transaction first"); return; }
    setBusy(true); setError("");
    try {
      const ethereum = network === "ethereum";
      const resourceBudget = ethereum ? { chainId, gasLimit, maxFeePerGasGwei: maxFee, maxPriorityFeePerGasGwei: priorityFee } : { network };
      const networkFeeAtomic = ethereum ? (parseUnits(maxFee, "gwei") * BigInt(gasLimit)).toString() : "0";
      const result = await api.broadcastSigned(token, { walletId: relayWallet.id, signedPayload, networkFeeAtomic, nonce: ethereum ? nonce : "0", resourceBudget });
      setSignedPayload(""); setNotice(`Signed payload ${result.status}; no private key or recovery phrase was transmitted.`); await load();
    }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Broadcast failed"); }
    finally { setBusy(false); }
  };

  const updateBroadcast = async (action: () => Promise<unknown>, message: string) => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try { await action(); setNotice(message); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Wallet lifecycle update failed"); }
    finally { setBusy(false); }
  };
  const toggleEvents = async (id: string) => {
    if (events[id]) { setEvents((current) => { const next = { ...current }; delete next[id]; return next; }); return; }
    if (!token) return;
    try { const result = await api.broadcastEvents(token, id); setEvents((current) => ({ ...current, [id]: result.items })); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load immutable lifecycle events"); }
  };
  const reconcile = async () => {
    if (!token) return;
    setBusy(true); setError("");
    try { const summary = await api.reconcileBroadcasts(token); setNotice(`Reconciled ${summary.examined}: ${summary.updated} updated, ${summary.failed} failed.`); await load(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Reconciliation failed"); }
    finally { setBusy(false); }
  };

  return <Screen title="Wallet vault" description="Secure on-device BIP-39 storage, public address derivation and local transaction signing.">
    <Text style={styles.note}>Never share a recovery phrase. Secrets stay in device-authenticated secure storage and are never sent to Anytime. Relay submissions contain signed payloads only.</Text>
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Local vault</Text>
      {!phrase ? <>
        {hasStoredVault && <View style={{ marginBottom: 12 }}><Button title={busy ? "Unlocking…" : "Authenticate and unlock"} onPress={() => void unlockSaved()} disabled={busy} /></View>}
        <Button title="Generate secure recovery phrase" secondary={hasStoredVault} onPress={() => void generate()} disabled={busy} />
        <Text style={[styles.inputLabel, { marginTop: 20 }]}>Or import an existing phrase</Text>
        <TextInput style={[styles.input, { minHeight: 100, textAlignVertical: "top" }]} value={phraseInput} onChangeText={setPhraseInput} multiline autoCapitalize="none" autoCorrect={false} secureTextEntry placeholder="Twelve or twenty-four words" />
        <Button title="Validate, encrypt and unlock" secondary disabled={busy || !phraseInput.trim()} onPress={() => { setError(""); void saveAndUnlock(phraseInput).catch((cause) => setError(cause instanceof Error ? cause.message : "Vault import failed")); }} />
      </> : <>
        <Text style={styles.muted}>Unlocked in memory</Text>
        {addresses && (Object.entries(addresses) as Array<[Network, string]>).map(([chain, address]) => <View key={chain} style={{ paddingVertical: 12, borderBottomWidth: 1, borderBottomColor: colors.line }}>
          <Text style={{ fontWeight: "800", textTransform: "capitalize" }}>{chain}</Text><Text selectable style={styles.code}>{address}</Text>
          <View style={{ marginTop: 9 }}><Button title="Register public address" secondary disabled={busy} onPress={() => void register(`Anytime ${chain} vault`, chain, address)} /></View>
        </View>)}
        <View style={[styles.row, { marginVertical: 14 }]}><Text style={{ flex: 1 }}>I stored the recovery phrase offline and understand Anytime cannot recover it.</Text><Switch value={backedUp} onValueChange={setBackedUp} trackColor={{ true: colors.royal }} /></View>
        <Button title={showPhrase ? "Hide recovery phrase" : "Reveal recovery phrase"} secondary onPress={() => setShowPhrase(!showPhrase)} />
        {showPhrase && <Text selectable style={[styles.note, { marginTop: 12, marginBottom: 0 }]}>{phrase}</Text>}
        <View style={[styles.row, { justifyContent: "flex-start", marginTop: 14 }]}><Button title="Lock vault" secondary onPress={lock} /><Button title="Delete saved vault" secondary onPress={deleteVault} /></View>
      </>}
    </View>
    {phrase && <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Sign locally</Text>
      <Text style={styles.inputLabel}>Network</Text><View style={[styles.row, { justifyContent: "flex-start", flexWrap: "wrap", marginBottom: 14 }]}>{networks.map((item) => <Button key={item} title={item} secondary={network !== item} onPress={() => { setNetwork(item); setSignedPayload(""); }} />)}</View>
      {network === "ethereum" ? <>
        <Text style={styles.inputLabel}>Destination</Text><TextInput style={styles.input} value={destination} onChangeText={setDestination} autoCapitalize="none" autoCorrect={false} />
        <Text style={styles.inputLabel}>Value (native token)</Text><TextInput style={styles.input} value={value} onChangeText={setValue} keyboardType="decimal-pad" />
        <Text style={styles.inputLabel}>Nonce</Text><TextInput style={styles.input} value={nonce} onChangeText={setNonce} keyboardType="number-pad" />
        <Text style={styles.inputLabel}>Chain ID</Text><TextInput style={styles.input} value={chainId} onChangeText={setChainId} keyboardType="number-pad" />
        <Text style={styles.inputLabel}>Gas limit</Text><TextInput style={styles.input} value={gasLimit} onChangeText={setGasLimit} keyboardType="number-pad" />
        <Text style={styles.inputLabel}>Max fee (gwei)</Text><TextInput style={styles.input} value={maxFee} onChangeText={setMaxFee} keyboardType="decimal-pad" />
        <Text style={styles.inputLabel}>Priority fee (gwei)</Text><TextInput style={styles.input} value={priorityFee} onChangeText={setPriorityFee} keyboardType="decimal-pad" />
      </> : <><Text style={styles.inputLabel}>{network === "solana" ? "Serialized unsigned transaction (base64)" : network === "bitcoin" || network === "litecoin" ? "Unsigned PSBT (base64)" : network === "xrp" ? "Unsigned XRP transaction (JSON)" : "Raw transaction bytes (hex)"}</Text><TextInput style={[styles.input, { minHeight: 100, textAlignVertical: "top" }]} value={rawPayload} onChangeText={setRawPayload} multiline autoCapitalize="none" autoCorrect={false} /></>}
      <Button title={busy ? "Signing…" : "Sign on this device"} disabled={busy || !backedUp} onPress={() => void sign()} />
      {signedPayload && <><Text selectable style={[styles.code, { marginVertical: 14 }]}>{signedPayload}</Text><Text style={styles.inputLabel}>Relay from a registered {network} address</Text>{networkWallets.length === 0 ? <Text style={styles.muted}>Register the derived public address above before relaying.</Text> : networkWallets.map((wallet) => <Pressable key={wallet.id} onPress={() => setSelectedWallet(wallet.id)} style={{ paddingVertical: 8 }}><Text style={{ color: relayWallet?.id === wallet.id ? colors.royal : colors.ink, fontWeight: "700" }}>{wallet.label}</Text><Text style={styles.code}>{wallet.address}</Text></Pressable>)}<View style={{ marginTop: 12 }}><Button title="Submit signed payload only" disabled={busy || !relayWallet} onPress={() => void broadcast()} /></View></>}
    </View>}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>Add a watch-only address</Text>
      <Text style={styles.inputLabel}>Label</Text><TextInput style={styles.input} value={watchLabel} onChangeText={setWatchLabel} />
      <Text style={styles.inputLabel}>Network</Text><View style={[styles.row, { justifyContent: "flex-start", marginBottom: 14 }]}>{networks.map((item) => <Button key={item} title={item} secondary={watchNetwork !== item} onPress={() => setWatchNetwork(item)} />)}</View>
      <Text style={styles.inputLabel}>Public address</Text><TextInput style={styles.input} value={watchAddress} onChangeText={setWatchAddress} autoCapitalize="none" autoCorrect={false} />
      <Button title="Validate and register" secondary disabled={busy} onPress={() => void register(watchLabel, watchNetwork, watchAddress)} />
    </View>
    <Text style={styles.sectionTitle}>Public address book</Text>
    {!wallets ? <Loading /> : wallets.length === 0 ? <Text style={styles.muted}>No public addresses registered.</Text> : wallets.map((wallet) => <View key={wallet.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{wallet.label}</Text><Text style={styles.muted}>{wallet.asset} · {wallet.network} · watch-only</Text><Text selectable style={styles.code}>{wallet.address}</Text></View>)}
    <Text style={styles.sectionTitle}>Signed relay history and finality</Text>
    <View style={styles.panel}><Button title="Reconcile all broadcasts" secondary disabled={busy} onPress={() => void reconcile()} /></View>
    {broadcasts.length === 0 ? <Text style={styles.muted}>No signed broadcasts yet.</Text> : broadcasts.map((item) => <View key={item.id} style={styles.panel}><Text style={{ fontWeight: "800" }}>{item.transactionHash || "Awaiting relay"}</Text><Text style={styles.muted}>{item.status} · {item.confirmations} / {item.requiredConfirmations} confirmations</Text><Text style={styles.muted}>Nonce {item.nonce} · fee {item.networkFeeAtomic} atomic · version {item.version}</Text>{item.replacementHash && <Text selectable style={styles.code}>Replacement {item.replacementHash}</Text>}{item.providerObservedAt && <Text style={styles.muted}>Observed {new Date(item.providerObservedAt).toLocaleString()}</Text>}<Text style={styles.code}>{item.providerReference}</Text>{item.failureReason && <Message>{item.failureReason}</Message>}<View style={[styles.row, { justifyContent: "flex-start", marginTop: 12 }]}><Button title="Refresh confirmation" secondary disabled={busy} onPress={() => token && void updateBroadcast(() => api.refreshBroadcast(token, item.id), "Provider observation refreshed.")} /><Button title={events[item.id] ? "Hide events" : "Immutable events"} secondary onPress={() => void toggleEvents(item.id)} />{["failed", "dropped", "reorged"].includes(item.status) && <Button title="Rebroadcast" secondary disabled={busy} onPress={() => token && void updateBroadcast(() => api.retryBroadcast(token, item.id), "Signed payload queued for rebroadcast.")} />}</View>{events[item.id]?.map((event) => <View key={event.id} style={{ marginTop: 10, paddingTop: 10, borderTopWidth: 1, borderTopColor: colors.line }}><Text style={{ fontWeight: "700" }}>#{event.id} · {event.fromStatus || "created"} → {event.toStatus}</Text><Text style={styles.muted}>{event.confirmations} confirmations · {new Date(event.createdAt).toLocaleString()}</Text>{Object.keys(event.detail ?? {}).length > 0 && <Text selectable style={styles.code}>{JSON.stringify(event.detail)}</Text>}</View>)}</View>)}
  </Screen>;
}
