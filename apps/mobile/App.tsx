import { useState } from "react";
import { Pressable, Text, View } from "react-native";
import { NavigationContainer } from "@react-navigation/native";
import { createBottomTabNavigator } from "@react-navigation/bottom-tabs";
import { SafeAreaProvider } from "react-native-safe-area-context";
import { StatusBar } from "expo-status-bar";
import { AuthProvider, useAuth } from "./src/auth";
import { Button, Loading, Message } from "./src/components";
import { HomeScreen } from "./src/HomeScreen";
import { ConvertScreen } from "./src/ConvertScreen";
import { ActivityScreen } from "./src/ActivityScreen";
import { WalletsScreen } from "./src/WalletsScreen";
import { ChannelScreen } from "./src/ChannelScreen";
import { colors, styles } from "./src/theme";

const Tabs = createBottomTabNavigator();

function Application() {
  const { token, loading, login, logout } = useAuth();
  const [error, setError] = useState("");
  if (loading) return <View style={[styles.safe, { justifyContent: "center" }]}><Loading /></View>;
  if (!token) return <View style={[styles.safe, { backgroundColor: colors.royal, padding: 28, justifyContent: "space-between" }]}>
    <Text style={{ color: colors.light, fontFamily: "monospace", fontSize: 15, letterSpacing: 2 }}>A / ANYTIME</Text>
    <View><Text style={[styles.label, { color: "#c4d1f3" }]}>CONTROLLED SANDBOX</Text><Text style={{ color: colors.light, fontSize: 48, lineHeight: 52, fontWeight: "800", letterSpacing: -2, marginBottom: 18 }}>Money, without the mystery.</Text><Text style={{ color: "#dbe4ff", fontSize: 16, lineHeight: 25 }}>Explore the working ledger, conversions, public wallet addresses, and WhatsApp channel. No real funds move.</Text></View>
    <View>{error && <Message>{error}</Message>}<Button title="Enter sandbox" onPress={async () => { setError(""); try { await login(); } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not start sandbox"); } }} /><Text style={{ color: "#c4d1f3", fontSize: 11, textAlign: "center", marginTop: 14 }}>All balances and settlement references are simulated.</Text></View>
  </View>;
  return <>
    <NavigationContainer><Tabs.Navigator screenOptions={{ headerShown: false, tabBarActiveTintColor: colors.royal, tabBarInactiveTintColor: colors.muted, tabBarStyle: { minHeight: 64, paddingBottom: 7, paddingTop: 5 }, tabBarLabelStyle: { fontSize: 10, fontWeight: "700" } }}>
      <Tabs.Screen name="Home" component={HomeScreen} />
      <Tabs.Screen name="Convert" component={ConvertScreen} />
      <Tabs.Screen name="Activity" component={ActivityScreen} />
      <Tabs.Screen name="Wallets" component={WalletsScreen} />
      <Tabs.Screen name="WhatsApp" component={ChannelScreen} />
    </Tabs.Navigator></NavigationContainer>
    <Pressable onPress={logout} style={{ position: "absolute", top: 50, right: 14, padding: 8 }}><Text style={{ color: colors.muted, fontSize: 11 }}>Sign out</Text></Pressable>
  </>;
}

export default function App() {
  return <SafeAreaProvider><StatusBar style="dark" /><AuthProvider><Application /></AuthProvider></SafeAreaProvider>;
}
