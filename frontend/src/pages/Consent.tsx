import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, token } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Button } from "@/components/ui/button";
import { Loading } from "@/components/ui/page";
import { Logo } from "@/components/Logo";
import type { ReactNode } from "react";

function Card({ children }: { children: ReactNode }) {
  return (
    <main className="flex min-h-full flex-col items-center justify-center bg-paper px-5 py-12">
      <div className="mb-6 flex items-center gap-2"><Logo className="h-6 w-6 text-navy" /><span className="text-[15px] font-bold">Provost</span></div>
      <div className="w-full max-w-md rounded-xl border border-line bg-white p-6">{children}</div>
    </main>
  );
}

// OAuth 2.1 consent screen that MCP clients are sent to. Must stay at /oauth/consent.
export default function Consent() {
  const { me, loading } = useAuth();
  const q = new URLSearchParams(location.search);
  const p = Object.fromEntries(["client_id", "redirect_uri", "code_challenge", "code_challenge_method", "scope", "state"].map((k) => [k, q.get(k) ?? ""]));
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!token.get()) {
      try { sessionStorage.setItem("provost.after", location.pathname + location.search); } catch { /* ignore */ }
      location.href = "/login";
    }
  }, []);
  const client = useQuery({
    queryKey: ["oauth-client", p.client_id],
    queryFn: async () => { const r = await fetch("/oauth/clients/" + encodeURIComponent(p.client_id)); return r.ok ? r.json() : null; },
    enabled: !!token.get(),
  });
  if (loading || client.isPending || !me) return <Loading className="p-6" />;
  if (!client.data || !client.data.redirect_uris.includes(p.redirect_uri)) {
    return <Card><h1 className="mb-2 text-lg font-bold">Invalid request</h1><p className="text-red">This application or its redirect address is not registered.</p></Card>;
  }
  const scopes = p.scope ? p.scope.split(" ") : ["Read-only access to everything you can see"];
  return (
    <Card>
      <h1 className="mb-2 text-lg font-bold">Authorize {client.data.client_name}</h1>
      <p className="mb-4 text-mute">This application is asking to act as <b className="text-ink">{me.user?.email || me.user?.name}</b>. You will be sent back to <code className="font-mono">{new URL(p.redirect_uri).origin}</code>.</p>
      <div className="mb-4 rounded-lg border border-line-soft bg-paper p-4"><b>Requested access</b><ul className="mt-2 list-disc pl-5">{scopes.map((s) => <li key={s}>{s}</li>)}</ul></div>
      <p className="mb-4 text-xs text-mute">You can revoke access later by revoking the token. Administrator-level scopes are never granted to applications.</p>
      {err && <p role="alert" className="mb-3 text-sm text-red">{err}</p>}
      <div className="flex gap-2">
        <Button variant="primary" onClick={async () => { try { const r = await api("/api/v1/oauth/authorize", { method: "POST", body: p }); location.href = r.redirect_to; } catch (e) { setErr((e as Error).message); } }}>Allow</Button>
        <Button onClick={() => { const u = new URL(p.redirect_uri); u.searchParams.set("error", "access_denied"); if (p.state) u.searchParams.set("state", p.state); location.href = u.toString(); }}>Deny</Button>
      </div>
    </Card>
  );
}
