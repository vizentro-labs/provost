import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Logo } from "@/components/Logo";
import { useNavigate } from "react-router-dom";
import { KeyRound } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { takeDestination } from "@/lib/redirect";
import { Button } from "@/components/ui/button";
import { Loading } from "@/components/ui/page";
import { PasswordField, TextField } from "@/components/ui/field";

export function afterLogin(nav: (to: string) => void, role?: string) {
  const after = takeDestination();
  if (after && after.startsWith("/oauth/consent?")) { window.location.href = after; return; }
  if (after && after.startsWith("/") && !after.startsWith("//") && after !== "/login") { nav(after); return; }
  nav(role === "requester" ? "/portal" : "/");
}

type Status = { setup_required: boolean; providers: { name: string; login_url: string }[] };

// One address for both: an empty install shows first-run setup, every other one shows sign-in.
export default function Login() {
  const nav = useNavigate();
  const { signIn } = useAuth();
  const [status, setStatus] = useState<Status | null>(null);
  const [err, setErr] = useState("");

  const enter = async (token: string) => {
    const m = await signIn(token);
    history.replaceState(null, "", "/login");
    afterLogin(nav, m?.user?.role);
  };

  useEffect(() => {
    // Returning from the identity provider with a one-time code.
    const code = new URLSearchParams(location.search).get("code");
    if (code) api<{ token: string }>("/api/v1/auth/sso/token", { method: "POST", body: { code }, noAuthRedirect: true }).then((r) => enter(r.token)).catch((e) => setErr(e.message));
    api<Status>("/api/v1/auth/status", { noAuthRedirect: true }).then(setStatus).catch((e) => { setErr(e.message); setStatus({ setup_required: false, providers: [] }); });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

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
      <section className="flex flex-col justify-center gap-6 p-8 sm:p-12">
        <div className="flex items-center gap-2 lg:hidden"><Logo className="h-7 w-7 text-navy" /><span className="display text-lg font-semibold">Provost</span></div>
        {!status ? <Loading /> : status.setup_required ? <Setup onDone={enter} /> : <SignIn providers={status.providers} onDone={enter} />}
        {err && <p role="alert" className="text-sm text-red">{err}</p>}
      </section>
    </main>
  );
}

function Heading({ title, children }: { title: string; children?: ReactNode }) {
  return <div><h1 className="text-2xl font-semibold">{title}</h1>{children && <p className="mt-1 text-mute">{children}</p>}</div>;
}

// Submits a form, keeping the server's message for each field beside that field.
function useSubmit(send: () => Promise<void>) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = e.currentTarget;
    setBusy(true); setErr(""); setFields({});
    try { await send(); } catch (x) {
      const found = x instanceof ApiError ? x.errors : undefined;
      if (found) {
        setFields(found);
        requestAnimationFrame(() => form.querySelector<HTMLInputElement>("[aria-invalid=true]")?.focus());
      } else setErr((x as Error).message);
    } finally { setBusy(false); }
  };
  return { busy, err, fields, submit };
}

function Setup({ onDone }: { onDone: (token: string) => Promise<void> }) {
  const [f, setF] = useState({ organisation: "", name: "", email: "", password: "" });
  const set = (k: keyof typeof f) => (v: string) => setF((p) => ({ ...p, [k]: v }));
  const { busy, err, fields, submit } = useSubmit(async () => {
    const r = await api<{ token: string }>("/api/v1/setup", { method: "POST", body: f, noAuthRedirect: true });
    await onDone(r.token);
  });
  return (
    <>
      <Heading title="Set up Provost">Create the admin account for your organisation. You can change these later.</Heading>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label="Organisation name" name="organisation" autoComplete="organization" required maxLength={200} value={f.organisation} onValue={set("organisation")} error={fields.organisation} />
        <TextField label="Your name" name="name" autoComplete="name" required maxLength={200} value={f.name} onValue={set("name")} error={fields.name} />
        <TextField label="Email" name="email" type="email" autoComplete="email" spellCheck={false} required value={f.email} onValue={set("email")} error={fields.email} />
        <PasswordField label="Password" name="password" autoComplete="new-password" required value={f.password} onValue={set("password")} error={fields.password} hint="At least 12 characters. A few words together work well." />
        {err && <p role="alert" className="text-sm text-red">{err}</p>}
        <Button type="submit" variant="primary" disabled={busy}>{busy ? "Creating account…" : "Create admin account"}</Button>
      </form>
    </>
  );
}

function SignIn({ providers, onDone }: { providers: Status["providers"]; onDone: (token: string) => Promise<void> }) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const { busy, err, submit } = useSubmit(async () => {
    const r = await api<{ token: string }>("/api/v1/auth/login", { method: "POST", body: { email, password }, noAuthRedirect: true });
    await onDone(r.token);
  });
  const ret = encodeURIComponent(location.origin + "/login");
  return (
    <>
      <Heading title="Sign in" />
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label="Email" name="email" type="email" autoComplete="username" spellCheck={false} required value={email} onValue={setEmail} />
        <PasswordField label="Password" name="password" autoComplete="current-password" required value={password} onValue={setPassword} />
        {err && <p role="alert" className="text-sm text-red">{err}</p>}
        <Button type="submit" variant="primary" disabled={busy}>{busy ? "Signing in…" : "Sign in"}</Button>
      </form>
      {providers.length > 0 && (
        <div className="flex flex-col gap-2 border-t border-line pt-6">
          {providers.map((p) => (
            <Button key={p.login_url} asChild><a href={`${p.login_url}?return_to=${ret}`}><KeyRound size={16} aria-hidden />Continue with {p.name}</a></Button>
          ))}
        </div>
      )}
      <p className="text-sm text-mute">Forgot your password? Ask your Provost admin to set a new one.</p>
    </>
  );
}
