import { useState } from "react";
import { Pressable, Text, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { ActivityScreen } from "./ActivityScreen";
import { ChannelScreen } from "./ChannelScreen";
import { ConvertScreen } from "./ConvertScreen";
import { ServicesScreen } from "./ServicesScreen";
import { WalletsScreen } from "./WalletsScreen";
import { ExchangeScreen } from "./ExchangeScreen";
import { InstitutionalScreen } from "./InstitutionalScreen";
import { Screen } from "./components";
import { colors, styles } from "./theme";

type Destination = "menu" | "convert" | "activity" | "wallets" | "whatsapp" | "services" | "exchange" | "institutional";

const destinations: Array<{ key: Exclude<Destination, "menu">; title: string; detail: string }> = [
  { key: "exchange", title: "Exchange", detail: "Spot, execution algorithms and dated futures" },
  { key: "institutional", title: "Institutional", detail: "Unified margin, European options, RFQs and direct market data" },
  { key: "wallets", title: "Wallet vault", detail: "Secure local signing, public addresses and relay history" },
  { key: "convert", title: "Convert", detail: "Exact quotes and sandbox stablecoin conversion" },
  { key: "activity", title: "Activity", detail: "Ledger transaction history and status" },
  { key: "whatsapp", title: "WhatsApp", detail: "Channel linking and recorded sandbox replies" },
  { key: "services", title: "Account services", detail: "Notifications, identity screening and privacy export" },
];

export function MoreScreen() {
  const [destination, setDestination] = useState<Destination>("menu");
  if (destination === "menu") return <Screen title="More services" description="Reach conversion, activity, self-custody, messaging and account controls.">
    {destinations.map((item) => <Pressable accessibilityRole="button" key={item.key} onPress={() => setDestination(item.key)} style={({ pressed }) => [styles.panel, { minHeight: 76 }, pressed && { opacity: 0.72 }]}>
      <Text style={{ fontSize: 18, fontWeight: "800", color: colors.ink }}>{item.title}</Text><Text style={styles.muted}>{item.detail}</Text>
    </Pressable>)}
  </Screen>;
  const content = destination === "wallets" ? <WalletsScreen /> : destination === "exchange" ? <ExchangeScreen /> : destination === "institutional" ? <InstitutionalScreen /> : destination === "convert" ? <ConvertScreen /> : destination === "activity" ? <ActivityScreen /> : destination === "whatsapp" ? <ChannelScreen /> : <ServicesScreen />;
  return <SafeAreaView style={styles.safe}>
    <View style={{ paddingHorizontal: 20, paddingTop: 8 }}><Pressable accessibilityRole="button" onPress={() => setDestination("menu")} style={{ minHeight: 44, justifyContent: "center", alignSelf: "flex-start" }}><Text style={{ color: colors.royal, fontWeight: "800" }}>← All services</Text></Pressable></View>
    <View style={{ flex: 1 }}>{content}</View>
  </SafeAreaView>;
}
