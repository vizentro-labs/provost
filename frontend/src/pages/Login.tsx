import { useEffect, useState } from "react";
import { Logo } from "@/components/Logo";
import { useNavigate } from "react-router-dom";
import { KeyRound } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { takeDestination } from "@/lib/redirect";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function afterLogin(nav: (to: string) => void, role?: string) {
  const after = takeDestination();
  if (after && after.startsWith("/oauth/consent?")) { window.location.href = after; return; }
  if (after && after.startsWith("/") && !after.startsWith("//") && after !== "/login") { nav(after); return; }
  nav(role === "requester" ? "/portal" : "/");
}

export default function Login() {
  const nav = useNavigate();
  const { signIn } = useAuth();
  const [tok, setTok] = useState("");
  const [ws, setWs] = useState("");
  const [providers, setProviders] = useState<{ name: string; login_url: string }[] | null>(null);
  const [err, setErr] = useState("");

  // Returning from the identity provider with a one-time code.
  useEffect(() => {
    const code = new URLSearchParams(location.search).get("code");
    if (!code) return;
    api<{ token: string }>("/api/v1/auth/sso/token", { method: "POST", body: { code }, noAuthRedirect: true })
      .then(async (r) => { const m = await signIn(r.token); history.replaceState(null, "", "/login"); afterLogin(nav, m?.user?.role); })
      .catch((e) => setErr(e.message));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const findProviders = async () => {
    setErr("");
    try {
      const r: any = await api(`/api/v1/auth/sso/providers?workspace=${encodeURIComponent(ws.trim())}`, { noAuthRedirect: true });
      setProviders(r.data ?? r);
    } catch (e) { setErr((e as Error).message); }
  };
  const ret = encodeURIComponent(location.origin + "/login");

  return (
    <main className="grid min-h-full lg:grid-cols-[minmax(0,1fr)_30rem]">
      <section className="on-navy surface-navy hidden flex-col justify-between relative overflow-hidden p-12 text-white lg:flex">
        <svg aria-hidden viewBox="0 0 400 400" className="pointer-events-none absolute -right-24 -top-24 h-[34rem] w-[34rem] text-white/[0.07]" fill="none" stroke="currentColor" strokeWidth="1.5">
          {[190, 150, 110, 70].map((r, i) => <circle key={r} cx="200" cy="200" r={r} strokeDasharray={i % 2 ? "2 7" : undefined} />)}
          <circle cx="200" cy="200" r="14" fill="currentColor" stroke="none" />
        </svg>
        <div className="relative flex items-center gap-2"><Logo className="h-7 w-7 text-white" /><span className="display text-lg font-semibold tracking-wide">Provost</span></div>
        <div className="relative">
          <p className="display max-w-md text-4xl font-semibold leading-tight text-balance">Every ticket, with the clock and the context beside it.</p>
        </div>
      </section>
      <section className="flex flex-col justify-center gap-7 p-8 sm:p-12">
        <div><h1 className="text-2xl font-semibold">Sign in</h1><p className="mt-1 text-mute">Use your company account, or paste an access token.</p></div>
        <div className="flex flex-col gap-2">
          <label htmlFor="ws" className="text-sm font-medium">Workspace</label>
          <div className="flex gap-2">
            <Input id="ws" placeholder="Your workspace name…" name="workspace" autoComplete="organization" spellCheck={false} value={ws} onChange={(e) => setWs(e.target.value)} onKeyDown={(e) => e.key === "Enter" && findProviders()} />
            <Button onClick={findProviders}>Find</Button>
          </div>
          {providers?.map((p) => (
            <Button key={p.name} variant="primary" asChild><a href={p.login_url + (p.login_url.includes("?") ? "&" : "?") + "return_to=" + ret}><KeyRound size={16} aria-hidden />Continue with {p.name}</a></Button>
          ))}
          {providers && providers.length === 0 && <p className="text-sm text-mute">That workspace has no sign-in providers.</p>}
        </div>
        <form className="flex flex-col gap-2" onSubmit={async (e) => {
          e.preventDefault(); setErr("");
          try { const m = await signIn(tok.trim()); afterLogin(nav, m?.user?.role); } catch (x) { setErr((x as Error).message); }
        }}>
          <label htmlFor="tok" className="text-sm font-medium">Access token</label>
          <Input id="tok" type="password" autoComplete="off" value={tok} onChange={(e) => setTok(e.target.value)} placeholder="pvt_…" name="token" spellCheck={false} />
          <Button type="submit" disabled={!tok.trim()}>Sign in with token</Button>
        </form>
        {err && <p role="alert" className="text-sm text-red">{err}</p>}
      </section>
    </main>
  );
}
