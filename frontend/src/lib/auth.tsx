import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, token, type Me } from "./api";

type Ctx = { me: Me | null; loading: boolean; signIn: (t: string) => Promise<Me>; signOut: () => Promise<void>; setToken: (t: string) => void; isAdmin: boolean; isRequester: boolean; can: (scope: string) => boolean };
const C = createContext<Ctx>(null as never);
export const useAuth = () => useContext(C);

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient();
  const [me, setMe] = useState<Me | null>(null);
  const [loading, setLoading] = useState(!!token.get());

  const load = async () => {
    try { setMe(await api<Me>("/api/v1/me", { noAuthRedirect: true })); } catch { token.clear(); setMe(null); } finally { setLoading(false); }
  };
  useEffect(() => { if (token.get()) load(); }, []);
  useEffect(() => {
    const f = () => { setMe(null); qc.clear(); };
    window.addEventListener("provost:signed-out", f);
    return () => window.removeEventListener("provost:signed-out", f);
  }, [qc]);

  const value: Ctx = {
    me, loading,
    isAdmin: !!me?.scopes?.includes("admin"),
    isRequester: me?.user?.role === "requester",
    can: (scope) => !!me?.scopes?.includes("admin") || !!me?.scopes?.includes(scope),
    setToken: (t) => { token.set(t); setLoading(true); load(); },
    signIn: async (t) => {
      token.set(t);
      try { const m = await api<Me>("/api/v1/me", { noAuthRedirect: true }); setMe(m); return m; } catch (e) { token.clear(); throw e; }
    },
    signOut: async () => {
      try { await api("/api/v1/auth/logout", { method: "POST", noAuthRedirect: true }); } catch { /* PATs are not sessions */ }
      token.clear(); setMe(null); qc.clear();
    },
  };
  return <C.Provider value={value}>{children}</C.Provider>;
}
