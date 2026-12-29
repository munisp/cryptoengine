import type { ReactNode } from "react";
import { ActivityIndicator, Pressable, ScrollView, Text, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { colors, styles } from "./theme";

export function Screen({ title, subtitle, description, children }: { title: string; subtitle?: string; description?: string; children: ReactNode }) {
  return <SafeAreaView style={styles.safe}><ScrollView contentContainerStyle={styles.scroll} keyboardShouldPersistTaps="handled"><Text style={styles.label}>ANYTIME / SANDBOX</Text><Text style={styles.title}>{title}</Text><Text style={styles.subtitle}>{subtitle ?? description}</Text>{children}</ScrollView></SafeAreaView>;
}

export function Button({ title, onPress, disabled = false, secondary = false }: { title: string; onPress: () => void; disabled?: boolean; secondary?: boolean }) {
  return <Pressable accessibilityRole="button" onPress={onPress} disabled={disabled} style={({ pressed }) => [styles.button, secondary && styles.secondaryButton, disabled && styles.disabled, pressed && !disabled && { opacity: 0.82 }]}><Text style={[styles.buttonText, secondary && styles.secondaryButtonText]}>{title}</Text></Pressable>;
}

export function Message({ children }: { children: ReactNode }) {
  return <Text style={styles.message}>{children}</Text>;
}

export function Loading() {
  return <View style={{ padding: 40, alignItems: "center" }}><ActivityIndicator color={colors.royal} /><Text style={[styles.muted, { marginTop: 10 }]}>Loading account data</Text></View>;
}

export function money(minor: string) {
  return new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(Number(minor) / 100);
}

export function signedMoney(minor: string) {
  const value = Number(minor);
  return `${value >= 0 ? "+" : "−"}${money(String(Math.abs(value)))}`;
}
