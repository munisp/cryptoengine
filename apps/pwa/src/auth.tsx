import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import type { User } from "@anytime/contracts";
import { api } from "./api";

interface AuthValue {
  token: string | null;
  user: User | null;
  loading: boolean;
  login: () => Promise<void>;
  logout: () => void;
}

const AuthContext = createContext<AuthValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [token, setToken] = useState<string | null>(() => localStorage.getItem("anytime_token"));
  const [user, setUser] = useState<User | null>(() => {
    const saved = localStorage.getItem("anytime_user");
    return saved ? (JSON.parse(saved) as User) : null;
  });
  const [loading, setLoading] = useState(Boolean(token));

  useEffect(() => {
    if (!token) {
      setLoading(false);
      return;
    }
    api.me(token)
      .then((current) => {
        setUser(current);
        localStorage.setItem("anytime_user", JSON.stringify(current));
      })
      .catch(() => {
        setToken(null);
        setUser(null);
        localStorage.removeItem("anytime_token");
        localStorage.removeItem("anytime_user");
      })
      .finally(() => setLoading(false));
  }, [token]);

  const value = useMemo<AuthValue>(() => ({
    token,
    user,
    loading,
    login: async () => {
      setLoading(true);
      try {
        const session = await api.demoLogin();
        localStorage.setItem("anytime_token", session.token);
        localStorage.setItem("anytime_user", JSON.stringify(session.user));
        setUser(session.user);
        setToken(session.token);
      } finally {
        setLoading(false);
      }
    },
    logout: () => {
      localStorage.removeItem("anytime_token");
      localStorage.removeItem("anytime_user");
      setToken(null);
      setUser(null);
    }
  }), [token, user, loading]);

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const value = useContext(AuthContext);
  if (!value) throw new Error("useAuth must be used inside AuthProvider");
  return value;
}
