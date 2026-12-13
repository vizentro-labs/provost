import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, ChevronDown, Copy, KeyRound, Plus, Workflow, X } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { ago, cn, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Tag } from "@/components/ui/badge";
import { List } from "@/components/ui/list";
import { EmptyState, Loading, PageHeader } from "@/components/ui/page";
import { selectCls } from "@/components/QueryBuilder";
import { StaffSearch, type Person } from "@/components/StaffSearch";
import { SecretOnce, TokenList } from "@/components/ApiTokens";
import { useToast } from "@/components/Toast";

type Account = { id: string; name: string; description: string; kind: "service" | "agent"; role: string; active: boolean; owner_id: string | null; created_at: string };
type Key = { id: string; name: string; algorithm: string; fingerprint: string; expires_at: string | null; last_used_at: string | null; created_at: string };

const ROLE: Record<string, string> = { agent: "Support (everything except admin)", requester: "Requester (portal only)", admin: "Admin" };
const KIND = { service: { label: "Automation", icon: Workflow }, agent: { label: "AI agent", icon: Bot } };
const errorsOf = (e: unknown) => (e as { errors?: Record<string, string> } | null)?.errors ?? {};

/** The accountable person for an account, by id. Looks them up on the server, so any number of people works. */
function OwnerName({ id }: { id: string | null }) {
  const q = useQuery({ queryKey: ["user", id], enabled: !!id, staleTime: 5 * 60_000, retry: false, queryFn: () => api<{ name?: string; email?: string }>(`/api/v1/users/${id}`) });
  if (!id) return <span className="text-mute">No owner</span>;
  return <>{q.data?.name || q.data?.email || "…"}</>;
}

function OwnerPicker({ owner, onChange }: { owner: Person | null; onChange: (p: Person | null) => void }) {
  return owner
    ? <div className="mt-1 flex h-9 items-center justify-between rounded-md border border-line px-3 text-sm font-normal"><span>{owner.name || owner.email}</span><button type="button" onClick={() => onChange(null)} className="cursor-pointer text-[12.5px] font-medium text-blue hover:underline">Change</button></div>
    : <div className="mt-1 font-normal"><StaffSearch label="Owner" autoFocus={false} onPick={onChange} /></div>;
}

/** Create or edit a service account or AI agent. */
function AccountForm({ a, onDone, onCancel }: { a?: Account; onDone: (a: Account) => void; onCancel: () => void }) {
  const { me } = useAuth();
  const [name, setName] = useState(a?.name ?? "");
  const [description, setDescription] = useState(a?.description ?? "");
  const [kind, setKind] = useState<Account["kind"]>(a?.kind ?? "service");
  const [role, setRole] = useState(a?.role ?? "agent");
  const [owner, setOwner] = useState<Person | null>(a ? null : (me?.user ? { id: me.user.id, name: me.user.name, email: me.user.email } : null));
  const [ownerTouched, setOwnerTouched] = useState(!a);
  const save = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = { name: name.trim(), description, role };
      if (ownerTouched) body.owner_id = owner?.id ?? null;
      return a ? api<Account>(`/api/v1/service-accounts/${a.id}`, { method: "PATCH", body }) : api<Account>("/api/v1/service-accounts", { method: "POST", body: { ...body, kind } });
    },
    onSuccess: onDone,
  });
  const err = errorsOf(save.error);
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      {!a && (
        <fieldset><legend className="mb-1.5 text-sm font-semibold">What is it?</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {(["service", "agent"] as const).map((k) => {
              const K = KIND[k];
              return (
                <label key={k} className={cn("flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 text-sm", kind === k ? "border-blue bg-tint" : "border-line hover:bg-paper")}>
                  <input type="radio" name="kind" className="mt-1" checked={kind === k} onChange={() => setKind(k)} />
                  <span><span className="flex items-center gap-1.5 font-semibold"><K.icon size={14} aria-hidden />{K.label}</span>
                    <span className="block text-mute">{k === "service" ? "A script or another system, such as monitoring or an HR feed." : "An AI agent working tickets through the API or MCP. Its actions are labelled as an agent."}</span></span>
                </label>
              );
            })}
          </div>
        </fieldset>
      )}
      <label className="block text-sm font-semibold">Name
        <Input className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required autoFocus placeholder={kind === "agent" ? "e.g. Triage agent" : "e.g. Monitoring alerts"} />
        {err.name && <span className="mt-1 block text-sm font-normal text-red">Name is {err.name}.</span>}
      </label>
      <label className="block text-sm font-semibold">What it is for <span className="font-normal text-mute">(optional)</span>
        <Textarea className="mt-1 font-normal" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} maxLength={500} />
      </label>
      <div className="grid gap-4 sm:grid-cols-2">
        <label className="block text-sm font-semibold">Access
          <Select value={role} onChange={(e) => setRole(e.target.value)} className={`${selectCls} mt-1 w-full font-normal`}>
            {Object.entries(ROLE).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </Select>
        </label>
        <div className="text-sm font-semibold">Owner
          {a && !ownerTouched
            ? <div className="mt-1 flex h-9 items-center justify-between rounded-md border border-line px-3 font-normal"><OwnerName id={a.owner_id} /><button type="button" onClick={() => { setOwnerTouched(true); setOwner(null); }} className="cursor-pointer text-[12.5px] font-medium text-blue hover:underline">Change</button></div>
            : <OwnerPicker owner={owner} onChange={(p) => { setOwnerTouched(true); setOwner(p); }} />}
          <span className="mt-1 block text-[12.5px] font-normal text-mute">The person accountable for it.</span>
          {err.owner_id && <span className="mt-1 block font-normal text-red">Owner {err.owner_id}.</span>}
        </div>
      </div>
      {save.isError && !Object.keys(err).length && <p role="alert" className="text-sm text-red">{(save.error as Error).message}</p>}
      <div className="flex justify-end gap-2"><Button type="button" onClick={onCancel}>Cancel</Button><Button type="submit" variant="primary" busy={save.isPending} disabled={!name.trim()}>{a ? "Save" : "Create"}</Button></div>
    </form>
  );
}

const ALGS = [{ id: "EdDSA", label: "Ed25519 (recommended)" }, { id: "ES256", label: "ECDSA P-256" }, { id: "RS256", label: "RSA 3072, RS256" }, { id: "PS256", label: "RSA 3072, PS256" }];

/** Key pairs: the account signs a short assertion with its private key and swaps it for a token. */
function Keys({ a }: { a: Account }) {
  const qc = useQueryClient();
  const toast = useToast();
  const key = ["sa-keys", a.id];
  const list = useQuery({ queryKey: key, queryFn: () => api<{ data: Key[] }>(`/api/v1/service-accounts/${a.id}/keys`) });
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [mode, setMode] = useState<"generate" | "upload">("generate");
  const [alg, setAlg] = useState("EdDSA");
  const [pem, setPem] = useState("");
  const [priv, setPriv] = useState<string | null>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: key });
  const create = useMutation({
    mutationFn: () => api<{ key: Key; private_key?: string }>(`/api/v1/service-accounts/${a.id}/keys`, {
      method: "POST", body: mode === "generate" ? { name: name.trim(), generate: true, algorithm: alg } : { name: name.trim(), public_key: pem.trim() },
    }),
    onSuccess: (r) => { setAdding(false); setName(""); setPem(""); refresh(); if (r.private_key) setPriv(r.private_key); else toast("Key added"); },
  });
  const revoke = useMutation({ mutationFn: (k: Key) => api(`/api/v1/service-accounts/${a.id}/keys/${k.id}`, { method: "DELETE" }), onSuccess: () => { refresh(); toast("Key revoked"); } });
  const err = errorsOf(create.error);
  const rows = list.data?.data ?? [];
  const copy = (t: string) => { navigator.clipboard?.writeText(t); toast("Key ID copied"); };
  return (
    <div>
      <div className="mb-3 flex items-center justify-between gap-2">
        <p className="text-sm text-mute">Safer than a stored token: the private key stays with the client. It signs a short JWT (issuer: the key ID) and exchanges it at <code className="rounded bg-paper px-1">POST /api/v1/auth/token</code>.</p>
        {!adding && <Button size="sm" onClick={() => setAdding(true)}><Plus size={14} aria-hidden />New key</Button>}
      </div>
      {adding && (
        <form className="mb-3 space-y-3 rounded-lg border border-line bg-white p-4" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
          <label className="block text-sm font-semibold">Name
            <Input className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus placeholder="e.g. Production" />
            {err.name && <span className="mt-1 block text-sm font-normal text-red">Name is {err.name}.</span>}
          </label>
          <fieldset className="space-y-1"><legend className="mb-1 text-sm font-semibold">Key</legend>
            <label className="flex cursor-pointer items-center gap-2 text-sm"><input type="radio" name="mode" checked={mode === "generate"} onChange={() => setMode("generate")} />Generate a key pair for me</label>
            <label className="flex cursor-pointer items-center gap-2 text-sm"><input type="radio" name="mode" checked={mode === "upload"} onChange={() => setMode("upload")} />Use my own public key</label>
          </fieldset>
          {mode === "generate"
            ? <label className="block text-sm font-semibold">Algorithm<Select value={alg} onChange={(e) => setAlg(e.target.value)} className={`${selectCls} mt-1 w-full font-normal sm:w-72`}>{ALGS.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}</Select></label>
            : <label className="block text-sm font-semibold">Public key (PEM)
                <Textarea className="mt-1 font-mono text-[12px] font-normal" rows={5} value={pem} onChange={(e) => setPem(e.target.value)} placeholder={"-----BEGIN PUBLIC KEY-----\n…\n-----END PUBLIC KEY-----"} required />
                {err.public_key && <span className="mt-1 block text-sm font-normal text-red">{err.public_key}</span>}
              </label>}
          {create.isError && !Object.keys(err).length && <p role="alert" className="text-sm text-red">{(create.error as Error).message}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={() => setAdding(false)}>Cancel</Button><Button type="submit" variant="primary" busy={create.isPending} disabled={!name.trim()}>Add key</Button></div>
        </form>
      )}
      {list.isPending && <Loading shape="list" label="Loading keys…" />}
      {list.data && rows.length === 0 && !adding && <EmptyState bare title="No keys">Add one if this account signs in with a key pair instead of a token.</EmptyState>}
      {rows.length > 0 && (
        <List>
          {rows.map((k) => (
            <li key={k.id} className="flex flex-wrap items-start gap-x-4 gap-y-1 px-4 py-3">
              <KeyRound size={15} className="mt-0.5 shrink-0 text-mute" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="font-semibold">{k.name} <Tag className="ml-1">{k.algorithm}</Tag></p>
                <p className="mt-0.5 flex items-center gap-1 font-mono text-[12px] text-mute">Key ID {k.id}<button type="button" onClick={() => copy(k.id)} aria-label={`Copy key ID of ${k.name}`} className="grid h-6 w-6 cursor-pointer place-items-center rounded hover:bg-paper hover:text-ink"><Copy size={12} aria-hidden /></button></p>
                <p className="text-[12.5px] text-mute">Added {when(k.created_at)} · {k.last_used_at ? `last used ${ago(k.last_used_at)}` : "never used"}{k.expires_at && ` · expires ${when(k.expires_at)}`}</p>
              </div>
              <Button size="sm" variant="danger" busy={revoke.isPending && revoke.variables?.id === k.id} onClick={() => confirm(`Revoke the key “${k.name}”? Anything signing with it stops working.`) && revoke.mutate(k)}><X size={13} aria-hidden />Revoke</Button>
            </li>
          ))}
        </List>
      )}
      {priv && <SecretOnce multiline title="Private key" secret={priv} note="Store it in the client’s secret store now. Provost keeps only the public half and cannot show this again." onClose={() => setPriv(null)} />}
    </div>
  );
}

function Detail({ a, onChanged }: { a: Account; onChanged: () => void }) {
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  const active = useMutation({
    mutationFn: (v: boolean) => api(`/api/v1/service-accounts/${a.id}`, { method: "PATCH", body: { active: v } }),
    onSuccess: (_d, v) => { onChanged(); toast(v ? `${a.name} turned on` : `${a.name} turned off`); },
  });
  return (
    <div className="space-y-6 border-t border-line bg-paper/60 px-4 py-4">
      {editing
        ? <div className="rounded-lg border border-line bg-white p-4"><AccountForm a={a} onCancel={() => setEditing(false)} onDone={() => { setEditing(false); onChanged(); toast("Saved"); }} /></div>
        : (
          <div className="flex items-start gap-6 text-sm">
            <dl className="grid min-w-0 flex-1 gap-x-8 gap-y-2 sm:grid-cols-3">
              <div><dt className="text-mute">Access</dt><dd>{ROLE[a.role] ?? a.role}</dd></div>
              <div><dt className="text-mute">Owner</dt><dd><OwnerName id={a.owner_id} /></dd></div>
              <div><dt className="text-mute">Created</dt><dd>{when(a.created_at)}</dd></div>
              {a.description && <div className="sm:col-span-3"><dt className="text-mute">What it is for</dt><dd>{a.description}</dd></div>}
            </dl>
            <div className="flex shrink-0 gap-2">
              <Button size="sm" onClick={() => setEditing(true)}>Edit</Button>
              <Button size="sm" variant={a.active ? "danger" : "outline"} busy={active.isPending} onClick={() => active.mutate(!a.active)}>{a.active ? "Turn off" : "Turn on"}</Button>
            </div>
          </div>
        )}
      {!a.active && <p className="text-sm text-amber">Turned off: its tokens and keys are refused until it is turned on again.</p>}
      <section><h3 className="mb-2 text-sm font-semibold">API tokens</h3><TokenList userId={a.id} who={a.name} /></section>
      <section><h3 className="mb-2 text-sm font-semibold">Key pairs</h3><Keys a={a} /></section>
    </div>
  );
}

/** Settings > Security > API access: service accounts and AI agents, with their tokens and keys. */
export default function AdminApiAccess() {
  const qc = useQueryClient();
  const toast = useToast();
  const list = useQuery({ queryKey: ["service-accounts"], queryFn: () => api<{ data: Account[] }>("/api/v1/service-accounts") });
  const [adding, setAdding] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["service-accounts"] });
  const rows = list.data?.data ?? [];
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="API access" description="Service accounts and AI agents call Provost with their own tokens or keys, so every action is traced to them and to the person who owns them. People manage their own tokens from their profile menu, under Sessions and API tokens.">
        <Button variant="primary" onClick={() => setAdding(true)}><Plus size={15} aria-hidden />New service account</Button>
      </PageHeader>
      {list.isPending && <Loading shape="list" label="Loading service accounts…" />}
      {list.isError && <p role="alert" className="text-sm text-red">{(list.error as Error).message}</p>}
      {list.data && rows.length === 0 && <EmptyState title="No service accounts yet" action={<Button variant="primary" onClick={() => setAdding(true)}><Plus size={15} aria-hidden />New service account</Button>}>Create one for each integration or AI agent, so it does not borrow a person’s access.</EmptyState>}
      {rows.length > 0 && (
        <List>
          {rows.map((a) => {
            const K = KIND[a.kind] ?? KIND.service;
            const isOpen = open === a.id;
            return (
              <li key={a.id}>
                <button type="button" onClick={() => setOpen(isOpen ? null : a.id)} aria-expanded={isOpen} className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left hover:bg-paper">
                  <K.icon size={16} className={a.kind === "agent" ? "text-violet" : "text-mute"} aria-hidden />
                  <span className="min-w-0 flex-1"><span className="font-semibold">{a.name}</span>{a.description && <span className="block truncate text-sm text-mute">{a.description}</span>}</span>
                  <Tag>{K.label}</Tag>
                  {!a.active && <Tag tone="warn">Off</Tag>}
                  <ChevronDown size={15} className={cn("shrink-0 text-mute transition-transform", isOpen && "rotate-180")} aria-hidden />
                </button>
                {isOpen && <Detail a={a} onChanged={refresh} />}
              </li>
            );
          })}
        </List>
      )}
      {adding && (
        <Dialog open onOpenChange={(o) => !o && setAdding(false)}>
          <DialogContent title="New service account" className="max-w-xl">
            <AccountForm onCancel={() => setAdding(false)} onDone={(a) => { setAdding(false); refresh(); setOpen(a.id); toast(`Created ${a.name}. Add a token or key below.`); }} />
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
