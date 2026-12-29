import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import * as SecureStore from "expo-secure-store";
import type { User } from "@anytime/contracts";
import { api } from "./api";

interface AuthValue {
  token: string | null;
  user: User | null;
  loading: boolean;
  login: () => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [token, setToken] = useState<string | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    SecureStore.getItemAsync("anytime_token").then(async (saved) => {
      if (!saved) { setLoading(false); return; }
      try {
        const current = await api.me(saved);
        setUser(current); setToken(saved);
      } catch { await SecureStore.deleteItemAsync("anytime_token"); }
      setLoading(false);
    }).catch(() => setLoading(false));
  }, []);
  const value = useMemo<AuthValue>(() => ({
    token, user, loading,
    login: async () => {
      setLoading(true);
      try {
        const session = await api.demoLogin();
        await SecureStore.setItemAsync("anytime_token", session.token);
        setUser(session.user); setToken(session.token);
      } finally { setLoading(false); }
    },
    logout: async () => {
      await SecureStore.deleteItemAsync("anytime_token");
      setToken(null); setUser(null);
    }
  }), [token, user, loading]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const value = useContext(AuthContext);
  if (!value) throw new Error("AuthProvider missing");
  return value;
}
