import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { UserManager, WebStorageStateStore, type User as OIDCUser } from "oidc-client-ts";
import { startAuthentication, type PublicKeyCredentialRequestOptionsJSON } from "@simplewebauthn/browser";
import type { User } from "@anytime/contracts";
import { api } from "./api";

interface AuthValue {
  token: string | null;
  user: User | null;
  loading: boolean;
  login: () => Promise<void>;
  passkeyLogin: (email: string) => Promise<void>;
  logout: () => void;
}

const oidcSettings = {
  authority: (import.meta.env.VITE_OIDC_AUTHORITY as string | undefined) ?? "",
  client_id: (import.meta.env.VITE_OIDC_CLIENT_ID as string | undefined) ?? "",
  redirect_uri: (import.meta.env.VITE_OIDC_REDIRECT_URI as string | undefined) ?? window.location.origin,
};
const oidcEnabled = Boolean(oidcSettings.authority && oidcSettings.client_id);
export const applicationEnvironment = (import.meta.env.VITE_ENVIRONMENT as string | undefined) ?? (oidcEnabled ? "production" : "sandbox");
const manager = oidcEnabled ? new UserManager({
  ...oidcSettings,
  response_type: "code",
  scope: "openid profile email",
  userStore: new WebStorageStateStore({ store: window.sessionStorage }),
  automaticSilentRenew: true,
}) : null;
const AuthContext = createContext<AuthValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [token, setToken] = useState<string | null>(() => oidcEnabled ? null : localStorage.getItem("anytime_token"));
  const [user, setUser] = useState<User | null>(() => {
    if (oidcEnabled) return null;
    const saved = localStorage.getItem("anytime_user");
    return saved ? (JSON.parse(saved) as User) : null;
  });
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    if (!manager) { setLoading(false); return; }
    let active = true;
    const apply = (oidcUser: OIDCUser | null) => {
      if (active) setToken(oidcUser?.access_token ?? null);
    };
    const bootstrap = async () => {
      try {
        if (new URLSearchParams(window.location.search).has("code")) {
          const callback = await manager.signinRedirectCallback();
          window.history.replaceState({}, document.title, window.location.pathname);
          apply(callback);
        } else apply(await manager.getUser());
      } catch {
        await manager.removeUser();
        apply(null);
      } finally { if (active) setLoading(false); }
    };
    void bootstrap();
    const loaded = (oidcUser: OIDCUser) => apply(oidcUser);
    const unloaded = () => apply(null);
    manager.events.addUserLoaded(loaded);
    manager.events.addUserUnloaded(unloaded);
    return () => { active = false; manager.events.removeUserLoaded(loaded); manager.events.removeUserUnloaded(unloaded); };
  }, []);

  useEffect(() => {
    if (!token) { setUser(null); if (!manager) setLoading(false); return; }
    let active = true;
    setLoading(true);
    api.me(token).then((current) => {
      if (!active) return;
      setUser(current);
      if (!manager) localStorage.setItem("anytime_user", JSON.stringify(current));
    }).catch(() => {
      if (!active) return;
      setToken(null); setUser(null);
      if (manager) void manager.removeUser();
      localStorage.removeItem("anytime_token"); localStorage.removeItem("anytime_user");
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [token]);

  const value = useMemo<AuthValue>(() => ({
    token, user, loading,
    login: async () => {
      if (manager) { await manager.signinRedirect({ acr_values: "aal2" }); return; }
      setLoading(true);
      try {
        const session = await api.demoLogin();
        localStorage.setItem("anytime_token", session.token);
        localStorage.setItem("anytime_user", JSON.stringify(session.user));
        setUser(session.user); setToken(session.token);
      } finally { setLoading(false); }
    },
    passkeyLogin: async (email: string) => {
      setLoading(true);
      try {
        const begin = await api.beginPasskeyLogin(email);
        const credential = await startAuthentication({ optionsJSON: begin.options as PublicKeyCredentialRequestOptionsJSON });
        const session = await api.finishPasskeyLogin({ challengeId: begin.challengeId, userId: begin.userId, credential });
        localStorage.setItem("anytime_token", session.token);
        localStorage.setItem("anytime_user", JSON.stringify(session.user));
        setUser(session.user); setToken(session.token);
      } finally { setLoading(false); }
    },
    logout: () => {
      localStorage.removeItem("anytime_token"); localStorage.removeItem("anytime_user");
      setToken(null); setUser(null);
      if (manager) void manager.signoutRedirect();
    }
  }), [token, user, loading]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const value = useContext(AuthContext);
  if (!value) throw new Error("useAuth must be used inside AuthProvider");
  return value;
}
