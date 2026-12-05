import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, token } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Button } from "@/components/ui/button";
import { Loading } from "@/components/ui/page";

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
    return <main className="mx-auto max-w-md px-6 py-12"><h1 className="mb-2 text-2xl font-semibold">Invalid request</h1><p className="text-red">This application or its redirect address is not registered.</p></main>;
  }
  const scopes = p.scope ? p.scope.split(" ") : ["Read-only access to everything you can see"];
  return (
    <main className="mx-auto max-w-md px-6 py-12">
      <h1 className="mb-2 text-2xl font-semibold">Authorize {client.data.client_name}</h1>
      <p className="mb-4 text-mute">This application is asking to act as <b className="text-fg">{me.user?.email || me.user?.name}</b>. You will be sent back to <code className="font-mono">{new URL(p.redirect_uri).origin}</code>.</p>
      <div className="mb-4 rounded-xl bg-paper p-4"><b>Requested access</b><ul className="mt-2 list-disc pl-5">{scopes.map((s) => <li key={s}>{s}</li>)}</ul></div>
      <p className="mb-4 text-xs text-mute">You can revoke access later by revoking the token. Administrator-level scopes are never granted to applications.</p>
      {err && <p role="alert" className="mb-3 text-sm text-red">{err}</p>}
      <div className="flex gap-2">
        <Button variant="primary" onClick={async () => { try { const r = await api("/api/v1/oauth/authorize", { method: "POST", body: p }); location.href = r.redirect_to; } catch (e) { setErr((e as Error).message); } }}>Allow</Button>
        <Button onClick={() => { const u = new URL(p.redirect_uri); u.searchParams.set("error", "access_denied"); if (p.state) u.searchParams.set("state", p.state); location.href = u.toString(); }}>Deny</Button>
      </div>
    </main>
  );
}
