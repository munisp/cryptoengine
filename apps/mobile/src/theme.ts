import { StyleSheet } from "react-native";

export const colors = {
  royal: "#033399",
  royalDark: "#022875",
  tint: "#e5ecff",
  ink: "#1a1c22",
  muted: "#65656c",
  line: "#dfe2ea",
  surface: "#f4f6fa",
  background: "#fafafb",
  light: "#f4f4f0",
  positive: "#126b47",
  negative: "#a32936"
};

export const styles = StyleSheet.create({
  safe: { flex: 1, backgroundColor: colors.background },
  scroll: { padding: 20, paddingBottom: 42 },
  label: { fontFamily: "monospace", fontSize: 10, letterSpacing: 1.1, color: colors.muted, marginBottom: 8 },
  title: { fontSize: 31, lineHeight: 36, letterSpacing: -1.1, fontWeight: "800", color: colors.ink, marginBottom: 8 },
  subtitle: { fontSize: 15, lineHeight: 23, color: colors.muted, marginBottom: 24 },
  sectionTitle: { fontSize: 20, fontWeight: "800", color: colors.ink, marginBottom: 12 },
  panel: { backgroundColor: colors.surface, borderColor: colors.line, borderWidth: 1, borderRadius: 18, padding: 18, marginBottom: 16 },
  row: { flexDirection: "row", alignItems: "center", justifyContent: "space-between", gap: 12 },
  button: { minHeight: 48, borderRadius: 24, paddingHorizontal: 20, backgroundColor: colors.royal, alignItems: "center", justifyContent: "center" },
  buttonText: { color: colors.light, fontWeight: "800", fontSize: 14 },
  secondaryButton: { backgroundColor: "transparent", borderColor: "#9baedc", borderWidth: 1 },
  secondaryButtonText: { color: colors.royal },
  disabled: { opacity: 0.5 },
  input: { minHeight: 50, borderColor: "#cfd4df", borderWidth: 1, borderRadius: 10, backgroundColor: colors.background, paddingHorizontal: 13, color: colors.ink, fontSize: 16, marginBottom: 14 },
  inputLabel: { color: colors.muted, fontSize: 12, fontWeight: "700", marginBottom: 7 },
  message: { padding: 13, borderRadius: 10, backgroundColor: "#f8e7e9", color: colors.negative, marginBottom: 14, fontSize: 13 },
  note: { padding: 13, borderRadius: 10, backgroundColor: colors.tint, color: "#17326f", marginBottom: 16, fontSize: 12, lineHeight: 19 },
  divider: { height: 1, backgroundColor: colors.line, marginVertical: 12 },
  muted: { color: colors.muted, fontSize: 12, lineHeight: 19 },
  code: { fontFamily: "monospace", fontSize: 11, color: colors.muted }
});
