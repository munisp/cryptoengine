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

export function Notice({ children }: { children: ReactNode }) {
  return <Text style={styles.note}>{children}</Text>;
}

export function Loading() {
  return <View style={{ padding: 40, alignItems: "center" }}><ActivityIndicator color={colors.royal} /><Text style={[styles.muted, { marginTop: 10 }]}>Loading account data</Text></View>;
}

export function money(minor: string) {
  const negative = minor.startsWith("-");
  const digits = (negative ? minor.slice(1) : minor).padStart(3, "0");
  const major = (digits.slice(0, -2) || "0").replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${negative ? "−" : ""}$${major}.${digits.slice(-2)}`;
}

export function signedMoney(minor: string) {
  return `${minor.startsWith("-") ? "" : "+"}${money(minor)}`;
}

export function toMinor(value: string) {
  const normalized = value.trim();
  if (!/^\d+(\.\d{0,2})?$/.test(normalized)) throw new Error("Enter a valid amount with no more than two decimal places");
  const [major = "0", fraction = ""] = normalized.split(".");
  return (BigInt(major) * 100n + BigInt(fraction.padEnd(2, "0") || "0")).toString();
}
