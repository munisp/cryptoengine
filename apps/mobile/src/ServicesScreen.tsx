import { useCallback, useEffect, useState } from "react";
import { Share, Text, View } from "react-native";
import type { Notification } from "@anytime/contracts";
import { api } from "./api";
import { useAuth } from "./auth";
import { Button, Message, Notice, Screen } from "./components";
import { styles } from "./theme";

export function ServicesScreen() {
  const { token, user } = useAuth();
  const [notifications, setNotifications] = useState<Notification[]>([]);
  const [exportData, setExportData] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try { const result = await api.notifications(token); setNotifications(result.items); setError(""); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "Could not load notifications"); }
  }, [token]);
  useEffect(() => { void load(); }, [load]);

  const exportPrivacy = async () => {
    if (!token) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const data = await api.privacyExport(token);
      setExportData(data);
      await Share.share({ title: "Anytime privacy export", message: data });
      setNotice("Portable privacy export prepared. Sessions, wallet secrets and full account numbers are excluded.");
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Export failed"); }
    finally { setBusy(false); }
  };

  return <Screen title="Account services" description="Notifications, identity review and a portable privacy export.">
    {error && <Message>{error}</Message>}{notice && <Notice>{notice}</Notice>}
    <View style={styles.panel}>
      <Text style={styles.sectionTitle}>{user?.fullName}</Text><Text style={styles.muted}>{user?.email}</Text><Text style={styles.muted}>Identity status: {user?.kycStatus}</Text>
      {user?.kycStatus !== "approved" && <View style={{ marginTop: 14 }}><Button title="Start identity screening" secondary disabled={busy} onPress={() => {
        if (!token) return; setBusy(true); setError("");
        void api.startScreening(token).then((result) => setNotice(`Identity case ${result.id.slice(0, 8)} is ${result.status}. An authorized analyst must complete review.`)).catch((cause) => setError(cause instanceof Error ? cause.message : "Screening failed")).finally(() => setBusy(false));
      }} /></View>}
      <View style={{ marginTop: 14 }}><Button title={busy ? "Preparing…" : "Export my data"} onPress={() => void exportPrivacy()} disabled={busy} /></View>
      {exportData && <Text selectable style={[styles.code, { marginTop: 14, maxHeight: 180 }]}>{exportData}</Text>}
    </View>
    <Text style={styles.sectionTitle}>Notifications</Text>
    {notifications.length === 0 ? <Text style={styles.muted}>No notifications yet.</Text> : notifications.map((item) => <View key={item.id} style={[styles.panel, item.readAt ? { opacity: 0.68 } : null]}>
      <Text style={{ fontWeight: "800" }}>{item.title}</Text><Text style={styles.muted}>{item.body}</Text><Text style={styles.muted}>{new Date(item.createdAt).toLocaleString()}</Text>
      {!item.readAt && <View style={{ marginTop: 12 }}><Button title="Mark read" secondary onPress={() => { if (token) void api.readNotification(token, item.id).then(load).catch((cause) => setError(cause instanceof Error ? cause.message : "Could not update notification")); }} /></View>}
    </View>)}
  </Screen>;
}
