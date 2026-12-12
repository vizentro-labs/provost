import { useEffect, useId, useState, type FormEvent, type ReactNode } from "react";
import { Logo } from "@/components/Logo";
import { AgentMascot } from "@/components/AgentMascot";
import { useNavigate } from "react-router-dom";
import { Check, KeyRound } from "lucide-react";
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
    <main className="flex min-h-full flex-col bg-navy lg:grid lg:grid-cols-[minmax(0,1fr)_32rem] lg:bg-paper">
      {/* Small screens: a navy band where the agent says the line, and the form on a white sheet over it. */}
      <section className="on-navy relative overflow-hidden bg-navy px-8 pb-16 pt-8 text-white sm:px-14 lg:hidden">
        <Dots />
        <div className="relative flex items-center gap-2"><Logo className="h-6 w-6 text-white" /><span className="text-[15px] font-bold">Provost</span></div>
        <div className="relative mt-8 flex items-center gap-4">
          <AgentMascot still onNavy className="h-28 w-auto" />
          <Bubble big>The service desk for the agentic era.</Bubble>
        </div>
      </section>
      {/* Large screens: the agent, talking. */}
      <section className="on-navy relative hidden flex-col justify-between overflow-hidden bg-navy p-10 text-white lg:flex">
        <Dots />
        <div className="relative flex items-center gap-2"><Logo className="h-6 w-6 text-white" /><span className="text-[15px] font-bold">Provost</span></div>
        <div className="relative flex items-center gap-8 xl:gap-10">
          <AgentMascot still onNavy className="h-56 w-auto xl:h-72" />
          <div className="flex w-[21rem] flex-col gap-6 xl:w-[23rem]">
            <Bubble big>The service desk for the agentic era.</Bubble>
            <SampleTrail />
          </div>
        </div>
        <p className="relative text-xs text-navy-ink">Open-core service desk. Your data stays on your servers.</p>
      </section>
      <section className="relative -mt-6 flex flex-1 flex-col rounded-t-2xl bg-white px-8 py-10 sm:px-14 lg:mt-0 lg:justify-center lg:rounded-none lg:py-12">
        <div className="mx-auto flex w-full max-w-sm flex-col gap-6">
          {!status ? <Loading /> : status.setup_required ? <Setup onDone={enter} /> : <SignIn providers={status.providers} onDone={enter} />}
          {err && <p role="alert" className="text-sm text-red">{err}</p>}
        </div>
      </section>
    </main>
  );
}

/** The texture behind the navy: a faint field of dots. Flat and still. */
function Dots() {
  const id = useId();
  return (
    <svg aria-hidden className="pointer-events-none absolute inset-0 h-full w-full">
      <defs><pattern id={id} width="22" height="22" patternUnits="userSpaceOnUse"><circle cx="2" cy="2" r="1.2" fill="rgb(255 255 255 / 0.07)" /></pattern></defs>
      <rect width="100%" height="100%" fill={`url(#${id})`} />
    </svg>
  );
}

/**
 * A made-up ticket under the line, told as its trail rather than a card: what happened, when, ending with the agent
 * resolving it. A thin line joins the steps; only the last one is coloured.
 */
function SampleTrail() {
  const steps = [
    { at: "09:12", text: <><span className="font-semibold text-white">INC-001042</span> VPN drops every ten minutes</> },
    { at: "09:13", text: "The agent checks the VPN gateway logs" },
    { at: "09:16", text: <span className="font-semibold text-white">Resolved by the Provost agent</span>, done: true },
  ];
  return (
    <ol aria-hidden className="relative ml-1 flex flex-col gap-3 text-[13px] text-navy-ink">
      <span className="absolute bottom-2 left-[5px] top-2 w-px bg-navy-ink/40" />
      {steps.map((s) => (
        <li key={s.at} className="relative flex items-center gap-3">
          {s.done
            ? <span className="grid h-[11px] w-[11px] shrink-0 place-items-center rounded-full bg-green"><Check size={8} strokeWidth={4} className="text-white" /></span>
            : <span className="h-[11px] w-[11px] shrink-0 rounded-full border-2 border-navy-ink bg-navy" />}
          <span className="w-10 shrink-0 tabular-nums">{s.at}</span>
          <span className="min-w-0">{s.text}</span>
        </li>
      ))}
    </ol>
  );
}

/** One thing the agent says: a white speech bubble whose tail points back at the agent. */
function Bubble({ big, children }: { big?: boolean; children: ReactNode }) {
  return (
    <p className={`rounded-2xl rounded-bl-sm bg-white text-ink ${big ? "px-5 py-4 text-xl font-bold leading-tight text-balance xl:text-2xl" : "px-4 py-2.5 text-[14px]"}`}>{children}</p>
  );
}

function Heading({ title, children }: { title: string; children?: ReactNode }) {
  return <div><h1 className="text-lg font-bold">{title}</h1>{children && <p className="mt-1 text-mute">{children}</p>}</div>;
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
        <Button type="submit" variant="primary" busy={busy}>{busy ? "Creating account…" : "Create admin account"}</Button>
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
        <Button type="submit" variant="primary" busy={busy}>{busy ? "Signing in…" : "Sign in"}</Button>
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
