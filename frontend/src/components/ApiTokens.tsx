import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, KeyRound, Plus, RefreshCw, TriangleAlert, X } from "lucide-react";
import { api, qs } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { SCOPES, scopeLabel } from "@/lib/scopes";
import { ago, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Tag } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";
import { EmptyState, Loading } from "@/components/ui/page";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";

export type Token = { id: string; user_id: string; name: string; prefix: string; scopes: string[]; expires_at: string | null; last_used_at: string | null; created_at: string; kind: string; allowed_cidrs: string[] };
type Issued = { token: string; meta: Token };

const errorsOf = (e: unknown) => (e as { errors?: Record<string, string> } | null)?.errors ?? {};

/** Shows a secret once, with a copy button. It cannot be shown again after this closes. */
export function SecretOnce({ title, secret, note, onClose, multiline }: { title: string; secret: string; note: string; onClose: () => void; multiline?: boolean }) {
  const toast = useToast();
  const copy = () => { navigator.clipboard?.writeText(secret); toast("Copied"); };
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={title}>
        <p className="flex items-start gap-2 rounded-lg bg-amber-tint px-3 py-2.5 text-sm text-amber"><TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden />{note}</p>
        {multiline
          ? <pre className="mt-3 max-h-56 overflow-auto rounded-lg border border-line bg-paper p-3 font-mono text-[12px] leading-5">{secret}</pre>
          : <code className="mt-3 block break-all rounded-lg border border-line bg-paper px-3 py-2.5 font-mono text-[13px]">{secret}</code>}
        <div className="mt-4 flex justify-end gap-2">
          <Button onClick={copy}><Copy size={14} aria-hidden />Copy</Button>
          <Button variant="primary" onClick={onClose}>I have saved it</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

const LIFETIMES = [30, 90, 180, 365];

function NewToken({ userId, who, onIssued, onCancel }: { userId?: string; who: string; onIssued: (t: Issued) => void; onCancel: () => void }) {
  const { can } = useAuth();
  const [name, setName] = useState("");
  const [days, setDays] = useState("90");
  const [limit, setLimit] = useState(false);
  const [scopes, setScopes] = useState<string[]>([]);
  const [cidrs, setCidrs] = useState("");
  const create = useMutation({
    mutationFn: () => api<Issued>("/api/v1/tokens", {
      method: "POST",
      body: {
        name: name.trim(), user_id: userId, expires_in_days: Number(days),
        scopes: limit ? scopes : [], allowed_cidrs: cidrs.split(/[\s,]+/).filter(Boolean),
      },
    }),
    onSuccess: onIssued,
  });
  const err = errorsOf(create.error);
  const grantable = SCOPES.filter((s) => can(s.id));
  return (
    <form className="space-y-4 rounded-lg border border-line bg-white p-4" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_12rem]">
        <label className="block text-sm font-semibold">Name
          <Input className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus placeholder="What uses it, e.g. Monitoring sync" />
          {err.name && <span className="mt-1 block text-sm font-normal text-red">Name is {err.name}.</span>}
        </label>
        <label className="block text-sm font-semibold">Expires after
          <Select value={days} onChange={(e) => setDays(e.target.value)} className={`${selectCls} mt-1 w-full font-normal`}>
            {LIFETIMES.map((d) => <option key={d} value={String(d)}>{d} days</option>)}
          </Select>
          {err.expires_in_days && <span className="mt-1 block text-sm font-normal text-red">Must be {err.expires_in_days.replace(/^must be /, "")}.</span>}
        </label>
      </div>
      <fieldset>
        <legend className="mb-1.5 text-sm font-semibold">What it can do</legend>
        <label className="flex cursor-pointer items-center gap-2 text-sm"><input type="radio" name="limit" checked={!limit} onChange={() => setLimit(false)} />Everything {who} can do</label>
        <label className="mt-1 flex cursor-pointer items-center gap-2 text-sm"><input type="radio" name="limit" checked={limit} onChange={() => setLimit(true)} />Only what I choose</label>
        {limit && (
          <div className="mt-2 grid gap-1.5 pl-6 sm:grid-cols-2">
            {grantable.map((s) => (
              <label key={s.id} className="flex cursor-pointer items-center gap-2 text-sm">
                <Checkbox checked={scopes.includes(s.id)} onChange={(e) => setScopes(e.target.checked ? [...scopes, s.id] : scopes.filter((x) => x !== s.id))} />{s.label}
              </label>
            ))}
          </div>
        )}
        {err.scopes && <p className="mt-1 text-sm text-red">{err.scopes}</p>}
      </fieldset>
      <label className="block text-sm font-semibold">Only from these addresses <span className="font-normal text-mute">(optional)</span>
        <Input className="mt-1 font-mono font-normal" value={cidrs} onChange={(e) => setCidrs(e.target.value)} placeholder="e.g. 10.0.0.0/8, 203.0.113.7/32" />
        <span className="mt-1 block text-[12.5px] font-normal text-mute">Leave empty to allow any address.</span>
        {err.allowed_cidrs && <span className="mt-1 block text-sm font-normal text-red">{err.allowed_cidrs}</span>}
      </label>
      {create.isError && !Object.keys(err).length && <p role="alert" className="text-sm text-red">{(create.error as Error).message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onCancel}>Cancel</Button>
        <Button type="submit" variant="primary" busy={create.isPending} disabled={!name.trim() || (limit && !scopes.length)}>Create token</Button>
      </div>
    </form>
  );
}

const GRACE = [{ v: 0, label: "Straight away" }, { v: 60, label: "In 1 hour" }, { v: 1440, label: "In 24 hours" }];

function Rotate({ t, onIssued, onClose }: { t: Token; onIssued: (x: Issued) => void; onClose: () => void }) {
  const [grace, setGrace] = useState(0);
  const rotate = useMutation({ mutationFn: () => api<Issued>(`/api/v1/tokens/${t.id}/rotate`, { method: "POST", body: { grace_minutes: grace } }), onSuccess: onIssued });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={`Replace “${t.name}”`}>
        <p className="text-sm text-mute">You get a new token with the same name, access and address limits. Update whatever uses the old one.</p>
        <fieldset className="mt-4"><legend className="mb-1.5 text-sm font-semibold">The old token stops working</legend>
          {GRACE.map((g) => <label key={g.v} className="flex min-h-8 cursor-pointer items-center gap-2 text-sm"><input type="radio" name="grace" checked={grace === g.v} onChange={() => setGrace(g.v)} />{g.label}</label>)}
        </fieldset>
        {rotate.isError && <p role="alert" className="mt-2 text-sm text-red">{(rotate.error as Error).message}</p>}
        <div className="mt-4 flex justify-end gap-2"><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={rotate.isPending} onClick={() => rotate.mutate()}><RefreshCw size={14} aria-hidden />Replace</Button></div>
      </DialogContent>
    </Dialog>
  );
}

/**
 * API tokens that belong to one person or service account: create, replace and revoke.
 * The token itself is shown once when it is made; Provost keeps only a hash.
 */
export function TokenList({ userId, who = "you" }: { userId?: string; who?: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const key = ["tokens", userId ?? "me"];
  const list = useQuery({ queryKey: key, queryFn: () => api<{ data: Token[] }>(`/api/v1/tokens${qs({ user_id: userId })}`) });
  const [adding, setAdding] = useState(false);
  const [issued, setIssued] = useState<Issued | null>(null);
  const [rotating, setRotating] = useState<Token | null>(null);
  const [revoking, setRevoking] = useState<Token | null>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: key });
  const revoke = useMutation({
    mutationFn: (t: Token) => api(`/api/v1/tokens/${t.id}`, { method: "DELETE" }),
    onSuccess: (_d, t) => { setRevoking(null); refresh(); toast(`Revoked ${t.name}`); },
    onError: (e) => toast((e as Error).message),
  });
  const rows = list.data?.data ?? [];
  const expired = (t: Token) => !!t.expires_at && new Date(t.expires_at) < new Date();
  return (
    <div>
      <div className="mb-3 flex items-center justify-between gap-2">
        <p className="text-sm text-mute">For scripts and integrations that call the API as {who}. Send it as <code className="rounded bg-paper px-1">Authorization: Bearer …</code></p>
        {!adding && <Button size="sm" onClick={() => setAdding(true)}><Plus size={14} aria-hidden />New token</Button>}
      </div>
      {adding && <div className="mb-3"><NewToken userId={userId} who={who} onCancel={() => setAdding(false)} onIssued={(x) => { setAdding(false); setIssued(x); refresh(); }} /></div>}
      {list.isPending && <Loading shape="list" label="Loading tokens…" />}
      {list.isError && <p role="alert" className="text-sm text-red">{(list.error as Error).message}</p>}
      {list.data && rows.length === 0 && !adding && <EmptyState bare title="No API tokens">Create one when a script or integration needs to call Provost.</EmptyState>}
      {rows.length > 0 && (
        <List>
          {rows.map((t) => (
            <li key={t.id} className="flex flex-wrap items-start gap-x-4 gap-y-1.5 px-4 py-3">
              <KeyRound size={15} className="mt-0.5 shrink-0 text-mute" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="font-semibold">{t.name} <code className="ml-1 font-mono text-[12px] font-normal text-mute">{t.prefix}…</code></p>
                <p className="mt-0.5 flex flex-wrap gap-1">
                  {t.scopes.length ? t.scopes.map((s) => <Tag key={s}>{scopeLabel(s)}</Tag>) : <Tag>Everything {who} can do</Tag>}
                  {t.allowed_cidrs.length > 0 && <Tag>Only from {t.allowed_cidrs.join(", ")}</Tag>}
                </p>
                <p className="mt-1 text-[12.5px] text-mute">
                  Created {when(t.created_at)} · {t.last_used_at ? `last used ${ago(t.last_used_at)}` : "never used"} · {t.expires_at ? (expired(t) ? <span className="font-semibold text-red">expired {when(t.expires_at)}</span> : `expires ${when(t.expires_at)}`) : "never expires"}
                </p>
              </div>
              <div className="flex shrink-0 gap-1.5">
                {!expired(t) && <Button size="sm" onClick={() => setRotating(t)} aria-label={`Replace ${t.name}`}><RefreshCw size={13} aria-hidden />Replace</Button>}
                <Button size="sm" variant="danger" onClick={() => setRevoking(t)} aria-label={`Revoke ${t.name}`}><X size={13} aria-hidden />Revoke</Button>
              </div>
            </li>
          ))}
        </List>
      )}
      {rotating && <Rotate t={rotating} onClose={() => setRotating(null)} onIssued={(x) => { setRotating(null); setIssued(x); refresh(); }} />}
      {revoking && (
        <Dialog open onOpenChange={(o) => !o && setRevoking(null)}>
          <DialogContent title={`Revoke “${revoking.name}”?`}>
            <p className="text-sm text-mute">Anything using it stops working straight away. This cannot be undone.</p>
            <div className="mt-4 flex justify-end gap-2"><Button onClick={() => setRevoking(null)}>Keep it</Button><Button variant="danger" busy={revoke.isPending} onClick={() => revoke.mutate(revoking)}>Revoke</Button></div>
          </DialogContent>
        </Dialog>
      )}
      {issued && <SecretOnce title={`Token “${issued.meta.name}”`} secret={issued.token} note="Copy it now. Provost keeps only a fingerprint, so it cannot be shown again." onClose={() => setIssued(null)} />}
    </div>
  );
}
