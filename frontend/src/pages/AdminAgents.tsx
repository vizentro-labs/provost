import { useState } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Cable, CheckCircle2, CirclePause, Plus, X } from "lucide-react";
import { api, ApiError, qs } from "@/lib/api";
import { ago, sentence, when } from "@/lib/utils";
import { Health, NeedsLicence, useLicensed } from "@/components/Licensed";
import { selectCls } from "@/components/QueryBuilder";
import { StaffSearch } from "@/components/StaffSearch";
import { useToast } from "@/components/Toast";
import { Tag } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox, CheckboxField } from "@/components/ui/checkbox";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PasswordField, TextField } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { List } from "@/components/ui/list";
import { EmptyState, Loading, PageHeader } from "@/components/ui/page";
import { Select } from "@/components/ui/select";
import { Table, Td, Th } from "@/components/ui/table";
import { Tab, TabList, TabPanel, Tabs } from "@/components/ui/tabs";

type Settings = { paused: boolean; paused_at: string | null; paused_by: string | null; mcp_agents_only: boolean };
type Effect = "allow" | "approve" | "deny";
type Condition = { action: string; effect: Effect; priority?: number[]; labels?: string[]; kinds?: string[]; to?: string[] };
type Policy = { id: string; name: string; default_effect: Effect; rules: Record<string, Effect>; conditions?: Condition[]; approver_ids: string[]; approver_names?: string[]; per_minute: number | null; writes_per_day: number | null; is_default: boolean };
type Action = { key: string; label: string; write: boolean; can_hold: boolean };
type Subject = { kind: "agent" | "app"; id: string; name: string; owner: string; active: boolean; policy_id: string | null };
type Report = { kind: string; id: string; name: string; requests: number; writes: number; denied: number; limited: number; failed: number; approved: number; rejected: number; expired: number; pending: number; tickets_touched: number; last_seen: string | null };
type Event = { id: string; name: string; app: string; action: string; route: string; tool: string; target: string; decision: string; status: number; created_at: string };

const EFFECT: Record<Effect, string> = { allow: "Allow", approve: "Ask a person first", deny: "Don't allow" };
const PRESETS: { name: string; what: string; default_effect: Effect }[] = [
  { name: "Read only", what: "It can look things up and change nothing.", default_effect: "deny" },
  { name: "Draft and ask", what: "It can look things up. Every change waits for a person to approve it.", default_effect: "approve" },
  { name: "Trusted", what: "It can do everything its scopes allow. Add rules for the exceptions.", default_effect: "allow" },
];

/** Actions on one existing ticket, which a rule can make depend on that ticket. */
const ON_TICKET = ["ticket.transition", "ticket.update", "ticket.comment", "ticket.merge", "ticket.link"];
const KINDS: Record<string, string> = { incident: "Incident", request: "Request", problem: "Problem", change: "Change" };
const STATUSES: Record<string, string> = { open: "Open", pending: "Pending", resolved: "Resolved", closed: "Closed", cancelled: "Cancelled", known_error: "Known error", scheduled: "Scheduled", implementing: "Implementing", review: "Review" };
type Draft = Condition & { id: number; labelText: string };
let drafts = 0;
const toDraft = (c: Condition): Draft => ({ ...c, id: ++drafts, labelText: (c.labels ?? []).join(", ") });
const fromDraft = ({ id: _id, labelText, ...c }: Draft): Condition => {
  const labels = labelText.split(",").map((l) => l.trim()).filter(Boolean);
  return { action: c.action, effect: c.effect, priority: c.priority?.length ? c.priority : undefined, labels: labels.length ? labels : undefined, kinds: c.kinds?.length ? c.kinds : undefined, to: c.action === "ticket.transition" && c.to?.length ? c.to : undefined };
};
const flip = <T,>(list: T[] | undefined, v: T, on: boolean) => on ? [...(list ?? []), v] : (list ?? []).filter((x) => x !== v);

/** One rule that depends on the ticket: the action, what it matches, and what happens. */
function ConditionRow({ c, n, labelOf, onChange, onRemove }: { c: Draft; n: number; labelOf: (k: string) => string; onChange: (c: Draft) => void; onRemove: () => void }) {
  const set = (p: Partial<Draft>) => onChange({ ...c, ...p });
  const chip = (label: string, on: boolean, toggle: (on: boolean) => void) => (
    <label key={label} className="inline-flex cursor-pointer items-center gap-1.5"><Checkbox checked={on} onChange={(e) => toggle(e.target.checked)} />{label}</label>
  );
  return (
    <li className="space-y-2 px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-mute tabular-nums">{n}.</span>
        <Select aria-label={`Rule ${n}: action`} value={c.action} onChange={(e) => set({ action: e.target.value })} className={`${selectCls} w-52`}>
          {ON_TICKET.map((k) => <option key={k} value={k}>{labelOf(k)}</option>)}
        </Select>
        <Select aria-label={`Rule ${n}: what happens`} value={c.effect} onChange={(e) => set({ effect: e.target.value as Effect })} className={`${selectCls} w-48`}>
          {Object.entries(EFFECT).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
        </Select>
        <Button type="button" size="sm" variant="ghost" className="ml-auto" aria-label={`Remove rule ${n}`} onClick={onRemove}><X size={14} aria-hidden /></Button>
      </div>
      <div className="flex items-start gap-3"><span className="w-24 shrink-0 text-mute">Priority</span><div className="flex flex-wrap items-center gap-x-3 gap-y-1">{[1, 2, 3, 4].map((p) => chip(`P${p}`, !!c.priority?.includes(p), (on) => set({ priority: flip(c.priority, p, on) })))}</div></div>
      <div className="flex items-start gap-3"><span className="w-24 shrink-0 text-mute">Ticket type</span><div className="flex flex-wrap items-center gap-x-3 gap-y-1">{Object.entries(KINDS).map(([k, v]) => chip(v, !!c.kinds?.includes(k), (on) => set({ kinds: flip(c.kinds, k, on) })))}</div></div>
      {c.action === "ticket.transition" && (
        <div className="flex items-start gap-3"><span className="w-24 shrink-0 text-mute">Moving to</span><div className="flex flex-wrap items-center gap-x-3 gap-y-1">{Object.entries(STATUSES).map(([k, v]) => chip(v, !!c.to?.includes(k), (on) => set({ to: flip(c.to, k, on) })))}</div></div>
      )}
      <div className="flex items-center gap-3"><span className="w-24 shrink-0 text-mute">Labels</span>
        <Input aria-label={`Rule ${n}: labels`} value={c.labelText} onChange={(e) => set({ labelText: e.target.value })} placeholder="Any of these, separated by commas" className="h-7" spellCheck={false} />
      </div>
    </li>
  );
}

/** The emergency stop. Free in every edition. */
function Pause({ s }: { s: Settings }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [asking, setAsking] = useState(false);
  const set = useMutation({
    mutationFn: (paused: boolean) => api("/api/v1/agents/settings", { method: "PATCH", body: { paused } }),
    onSuccess: (_d, paused) => { toast(paused ? "All agents are paused" : "Agents can work again"); setAsking(false); qc.invalidateQueries({ queryKey: ["agent-settings"] }); },
  });
  return (
    <section className="mb-6 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-line bg-white px-4 py-3">
      <div className="min-w-0 flex-1 basis-64">
        <p role="status" className={`flex items-center gap-2 font-semibold ${s.paused ? "text-amber" : "text-green"}`}>
          {s.paused ? <CirclePause size={16} aria-hidden /> : <CheckCircle2 size={16} aria-hidden />}{s.paused ? "All agents are paused" : "Agents can work"}
        </p>
        <p className="text-mute">{s.paused ? `Paused ${s.paused_by ? `by ${s.paused_by} ` : ""}${s.paused_at ? ago(s.paused_at) : ""}. Every request from an agent or a connected app is refused.` : "Pausing stops every AI agent and connected app within 15 seconds. People are not affected."}</p>
        {set.isError && !asking && <p role="alert" className="text-red">{set.error.message}</p>}
      </div>
      {s.paused ? <Button variant="primary" busy={set.isPending} onClick={() => set.mutate(false)}>Let agents work again</Button> : <Button variant="danger" onClick={() => setAsking(true)}>Pause all agents</Button>}
      <Dialog open={asking} onOpenChange={setAsking}>
        {asking && (
          <DialogContent title="Pause all agents?">
            <p className="text-mute">Every AI agent and connected app stops until an admin lets them work again. Actions already waiting for approval stay waiting.</p>
            {set.isError && <p role="alert" className="mt-2 text-sm text-red">{set.error.message}</p>}
            <div className="mt-4 flex justify-end gap-2">
              <Button onClick={() => setAsking(false)}>Cancel</Button>
              <Button variant="danger" busy={set.isPending} onClick={() => set.mutate(true)}>Pause all agents</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </section>
  );
}

function Subjects({ policies, licensed }: { policies: Policy[]; licensed: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ["agents"], queryFn: () => api<{ data: Subject[] }>("/api/v1/agents") });
  const bind = useMutation({
    mutationFn: (v: { s: Subject; policy: string }) => api(`/api/v1/agents/${v.s.kind}/${encodeURIComponent(v.s.id)}/policy`, { method: "PUT", body: { policy_id: v.policy || null } }),
    onSuccess: (_d, v) => { toast(`Policy changed for ${v.s.name}`); qc.invalidateQueries({ queryKey: ["agents"] }); },
  });
  const deflt = policies.find((p) => p.is_default);
  const rows = q.data?.data ?? [];
  if (q.isPending) return <Loading shape="table" label="Loading agents…" />;
  if (q.isError) return <p role="alert" className="text-sm text-red">{q.error.message}</p>;
  if (!rows.length) return <EmptyState title="No agents yet">Agents you create under Security, API access and AI apps people connect to their account appear here.</EmptyState>;
  return (
    <>
      {bind.isError && <p role="alert" className="mb-2 text-sm text-red">{bind.error.message}</p>}
      <Table>
        <thead><tr><Th>Name</Th><Th>Kind</Th><Th>Owner</Th><Th>Policy</Th></tr></thead>
        <tbody>
          {rows.map((s) => (
            <tr key={s.kind + s.id}>
              <Td className="font-medium">{s.name}{!s.active && <span className="text-mute"> (switched off)</span>}</Td>
              <Td><Tag tone={s.kind === "agent" ? "agent" : "neutral"}>{s.kind === "agent" ? <Bot aria-hidden /> : <Cable aria-hidden />}{s.kind === "agent" ? "Agent" : "Connected app"}</Tag></Td>
              <Td className="text-mute">{s.kind === "app" ? `Used by ${s.owner}` : s.owner || "No owner"}</Td>
              <Td>
                <Select aria-label={`Policy for ${s.name}`} value={s.policy_id ?? ""} onChange={(e) => bind.mutate({ s, policy: e.target.value })} className={`${selectCls} w-56`}>
                  <option value="">{deflt ? `Default: ${deflt.name}` : "No policy"}</option>
                  {(licensed ? policies : policies.filter((p) => p.id === s.policy_id)).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                </Select>
              </Td>
            </tr>
          ))}
        </tbody>
      </Table>
      <p className="mt-3 max-w-2xl text-mute">Connected apps choose their own name when they connect, so treat it as a label and not as proof of who made them.</p>
    </>
  );
}

function PolicyEditor({ p, onClose }: { p: Policy | (typeof PRESETS)[number]; onClose: () => void }) {
  const old = "id" in p ? p : null;
  const [name, setName] = useState(p.name);
  const [deflt, setDeflt] = useState<Effect>(p.default_effect);
  const [rules, setRules] = useState<Record<string, Effect>>(old?.rules ?? {});
  const [conds, setConds] = useState<Draft[]>(() => (old?.conditions ?? []).map(toDraft));
  const [approvers, setApprovers] = useState<string[]>(old?.approver_ids ?? []);
  const [perMinute, setPerMinute] = useState(old?.per_minute?.toString() ?? "");
  const [perDay, setPerDay] = useState(old?.writes_per_day?.toString() ?? "");
  const [isDefault, setIsDefault] = useState(old?.is_default ?? false);
  const [picked, setPicked] = useState<Record<string, string>>(() => Object.fromEntries((old?.approver_ids ?? []).map((id, i) => [id, old?.approver_names?.[i] ?? ""])));
  const acts = useQuery({ queryKey: ["agent-actions"], staleTime: Infinity, queryFn: () => api<{ data: Action[] }>("/api/v1/agents/actions") });
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => api(`/api/v1/agents/policies${old ? `/${old.id}` : ""}`, {
      method: old ? "PUT" : "POST",
      body: { name, default_effect: deflt, rules, conditions: conds.map(fromDraft), approver_ids: approvers, per_minute: perMinute ? Number(perMinute) : null, writes_per_day: perDay ? Number(perDay) : null, is_default: isDefault },
    }),
    onSuccess: () => { toast("Policy saved"); qc.invalidateQueries({ queryKey: ["agent-policies"] }); onClose(); },
  });
  const errs: Record<string, string> = save.error instanceof ApiError ? save.error.errors ?? (save.error.code === "already_exists" ? { name: "That name is already used." } : {}) : {};
  const list = acts.data?.data ?? [];
  const rule = (a: Action) => (
    <li key={a.key} className="flex items-center gap-3 px-3 py-1.5">
      <span className="min-w-0 flex-1">{a.label}</span>
      <Select aria-label={a.label} value={rules[a.key] ?? ""} className={`${selectCls} w-48`}
        onChange={(e) => setRules((o) => { const n = { ...o }; if (e.target.value) n[a.key] = e.target.value as Effect; else delete n[a.key]; return n; })}>
        <option value="">{a.write ? `As above: ${(deflt === "approve" && !a.can_hold ? EFFECT.deny : EFFECT[deflt]).toLowerCase()}` : "Allow"}</option>
        {a.write && <option value="allow">{EFFECT.allow}</option>}
        {a.can_hold && <option value="approve">{EFFECT.approve}</option>}
        <option value="deny">{EFFECT.deny}</option>
      </Select>
    </li>
  );
  const asks = deflt === "approve" || Object.values(rules).includes("approve") || conds.some((c) => c.effect === "approve");
  const labelOf = (k: string) => list.find((a) => a.key === k)?.label ?? k;
  return (
    <DialogContent title={old ? `Edit ${old.name}` : "New policy"} className="w-[min(94vw,42rem)]">
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
        <TextField label="Name" value={name} onValue={setName} maxLength={100} required error={errs.name} />
        <label className="flex flex-col gap-1 text-sm font-semibold">When an agent wants to change something
          <Select value={deflt} onChange={(e) => setDeflt(e.target.value as Effect)} className={`${selectCls} w-full font-normal`}>
            {Object.entries(EFFECT).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </Select>
          <span className="font-normal text-mute">Reading is allowed unless you stop it below. A policy can only narrow what an agent's scopes allow.</span>
        </label>
        <fieldset>
          <legend className="mb-1 text-sm font-semibold">Exceptions</legend>
          {acts.isPending && <Loading shape="rows" label="Loading actions…" />}
          <div className="max-h-64 overflow-y-auto rounded-lg border border-line" tabIndex={0} role="group" aria-label="Exceptions by action">
            <p className="bg-paper px-3 py-1.5 text-xs font-medium text-mute">Changing</p>
            <ul className="divide-y divide-line-soft">{list.filter((a) => a.write).map(rule)}</ul>
            <p className="border-t border-line bg-paper px-3 py-1.5 text-xs font-medium text-mute">Reading</p>
            <ul className="divide-y divide-line-soft">{list.filter((a) => !a.write).map(rule)}</ul>
          </div>
          <p className="mt-1 text-mute">Files, imports and changes to many tickets at once can't wait for approval, so they can only be allowed or not.</p>
          {errs.rules && <p className="text-red">{errs.rules}</p>}
        </fieldset>
        <fieldset>
          <legend className="mb-1 text-sm font-semibold">Rules that depend on the ticket</legend>
          <p className="mb-2 text-mute">Closing a P4 and closing a P1 can be treated differently. Rules are checked in order before the exceptions above, and the first that matches decides. They match the ticket as it is stored, never what the agent sends. Ticks in one line are alternatives; lines you fill in must all match.</p>
          {conds.length > 0 && (
            <ol className="mb-2 divide-y divide-line-soft rounded-lg border border-line">
              {conds.map((c, i) => <ConditionRow key={c.id} c={c} n={i + 1} labelOf={labelOf} onChange={(v) => setConds(conds.map((x) => (x.id === c.id ? v : x)))} onRemove={() => setConds(conds.filter((x) => x.id !== c.id))} />)}
            </ol>
          )}
          <Button type="button" size="sm" onClick={() => setConds([...conds, toDraft({ action: "ticket.transition", effect: "approve", priority: [1, 2] })])}><Plus size={14} aria-hidden />Add a rule</Button>
          {conds.some((c) => !!c.priority?.length && c.action !== "ticket.update" && c.effect !== "allow") && !conds.some((c) => c.action === "ticket.update") && (rules["ticket.update"] ?? deflt) === "allow" && (
            <p className="mt-2 text-mute">An agent allowed to edit tickets could lower a priority to get past these rules. Add the same rule for {labelOf("ticket.update").toLowerCase()} to stop that.</p>
          )}
          {errs.conditions && <p className="mt-1 text-red">{sentence(errs.conditions)}</p>}
        </fieldset>
        {asks && (
          <fieldset>
            <legend className="mb-1 text-sm font-semibold">Who approves</legend>
            {approvers.length > 0 ? (
              <ul className="mb-2 flex flex-wrap gap-1.5">
                {approvers.map((id) => { const n = picked[id] || "Someone who left"; return (
                  <li key={id}><Tag>{n}<button type="button" className="cursor-pointer" aria-label={`Remove ${n}`} onClick={() => setApprovers(approvers.filter((x) => x !== id))}><X aria-hidden /></button></Tag></li>
                ); })}
              </ul>
            ) : <p className="mb-2 text-mute">The agent's owner. For connected apps and agents without an owner, any admin. Name people here to have them decide instead.</p>}
            <StaffSearch autoFocus={false} label="Add an approver" placeholder="Add a person by name or email…" exclude={approvers} onPick={(u) => { setPicked({ ...picked, [u.id]: u.name || u.email || "" }); setApprovers([...approvers, u.id]); }} />
            {errs.approver_ids && <p className="text-red">{errs.approver_ids}</p>}
          </fieldset>
        )}
        <div className="grid gap-4 sm:grid-cols-2">
          <TextField label="Requests a minute (optional)" type="number" min={1} value={perMinute} onValue={setPerMinute} error={errs.per_minute} placeholder="No limit" />
          <TextField label="Changes a day (optional)" type="number" min={1} value={perDay} onValue={setPerDay} error={errs.writes_per_day} placeholder="No limit" />
        </div>
        <CheckboxField checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)} label="Use for every agent and connected app without its own policy" hint="New ones get it as soon as they connect." />
        {save.isError && !Object.keys(errs).length && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" busy={save.isPending}>Save policy</Button>
        </div>
      </form>
    </DialogContent>
  );
}

function Policies({ policies, licensed }: { policies: Policy[]; licensed: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<Policy | (typeof PRESETS)[number] | null>(null);
  const [removing, setRemoving] = useState<Policy | null>(null);
  const remove = useMutation({
    mutationFn: (p: Policy) => api(`/api/v1/agents/policies/${p.id}`, { method: "DELETE" }),
    onSuccess: () => { toast("Policy removed"); setRemoving(null); qc.invalidateQueries({ queryKey: ["agent-policies"] }); qc.invalidateQueries({ queryKey: ["agents"] }); },
  });
  const sum = (p: Policy) => [
    { allow: "Changes are allowed", approve: "Changes wait for approval", deny: "No changes" }[p.default_effect],
    Object.keys(p.rules).length ? `${Object.keys(p.rules).length} ${Object.keys(p.rules).length === 1 ? "exception" : "exceptions"}` : "",
    p.conditions?.length ? `${p.conditions.length} ${p.conditions.length === 1 ? "rule" : "rules"} on the ticket` : "",
    p.per_minute ? `${p.per_minute} requests a minute` : "", p.writes_per_day ? `${p.writes_per_day} changes a day` : "",
  ].filter(Boolean).join(" · ");
  return (
    <>
      {policies.length > 0 && (
        <List className="mb-6">
          {policies.map((p) => (
            <li key={p.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
              <div className="min-w-0 flex-1 basis-64"><p className="flex items-center gap-2 font-semibold">{p.name}{p.is_default && <Tag tone="info">Default</Tag>}</p><p className="text-mute">{sum(p)}</p></div>
              {licensed && <Button size="sm" onClick={() => setEditing(p)}>Edit</Button>}
              <Button size="sm" variant="danger" onClick={() => setRemoving(p)}>Remove</Button>
            </li>
          ))}
        </List>
      )}
      {licensed && (
        <>
          <h3 className="mb-2 text-[13px] font-semibold">{policies.length ? "Add a policy" : "Start with a policy"}</h3>
          <List>
            {PRESETS.map((p) => (
              <li key={p.name} className="flex items-center gap-4 px-4 py-3">
                <div className="min-w-0 flex-1"><p className="font-semibold">{p.name}</p><p className="text-mute">{p.what}</p></div>
                <Button size="sm" aria-label={`Add ${p.name}`} onClick={() => setEditing(p)}><Plus size={14} aria-hidden />Add</Button>
              </li>
            ))}
          </List>
        </>
      )}
      <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>{editing && <PolicyEditor p={editing} onClose={() => setEditing(null)} />}</Dialog>
      <Dialog open={!!removing} onOpenChange={(o) => !o && setRemoving(null)}>
        {removing && (
          <DialogContent title={`Remove ${removing.name}?`}>
            <p className="text-mute">Agents that use it fall back to the default policy. If there is no default, they can do everything their scopes allow.</p>
            {remove.isError && <p role="alert" className="mt-2 text-sm text-red">{remove.error.message}</p>}
            <div className="mt-4 flex justify-end gap-2"><Button onClick={() => setRemoving(null)}>Keep it</Button><Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(removing)}>Remove policy</Button></div>
          </DialogContent>
        )}
      </Dialog>
    </>
  );
}

const DECISION: Record<string, { label: string; tone: "neutral" | "ok" | "warn" | "bad" }> = {
  allowed: { label: "Allowed", tone: "ok" }, held: { label: "Waiting for approval", tone: "warn" }, denied: { label: "Refused", tone: "bad" }, limited: { label: "Over its limit", tone: "bad" }, paused: { label: "Paused", tone: "warn" },
};

function Activity() {
  const [days, setDays] = useState("30");
  const [decision, setDecision] = useState("");
  const rep = useQuery({ queryKey: ["agent-report", days], queryFn: () => api<{ data: Report[] }>(`/api/v1/agents/report?days=${days}`) });
  const ev = useInfiniteQuery({
    queryKey: ["agent-activity", decision], initialPageParam: "",
    queryFn: ({ pageParam }) => api<{ data: Event[]; next_cursor?: string }>(`/api/v1/agents/activity${qs({ limit: 25, decision, cursor: pageParam })}`),
    getNextPageParam: (p) => p.next_cursor || undefined,
  });
  const rows = rep.data?.data ?? [];
  const events = ev.data?.pages.flatMap((p) => p.data) ?? [];
  return (
    <>
      <label className="mb-3 flex items-center gap-2 text-sm font-semibold">Over the last
        <Select value={days} onChange={(e) => setDays(e.target.value)} className={`${selectCls} w-28 font-normal`}><option value="7">7 days</option><option value="30">30 days</option><option value="90">90 days</option></Select>
      </label>
      {rep.isPending && <Loading shape="table" label="Loading the report…" />}
      {rep.isError && <p role="alert" className="text-sm text-red">{rep.error.message}</p>}
      {rep.isSuccess && rows.length === 0 && <EmptyState title="No agent has done anything yet">What agents and connected apps do shows here within a few seconds. It is kept for 90 days.</EmptyState>}
      {rows.length > 0 && (
        <Table className="[&_td:nth-child(n+2):not(:last-child)]:text-right [&_th:nth-child(n+2):not(:last-child)]:text-right">
          <thead><tr><Th>Agent</Th><Th>Requests</Th><Th>Changes</Th><Th>Tickets changed</Th><Th>Approved</Th><Th>Rejected</Th><Th>Expired</Th><Th>Refused</Th><Th>Over limit</Th><Th>Failed</Th><Th>Last seen</Th></tr></thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.kind + r.id}>
                <Td className="font-medium">{r.name}</Td>
                {[r.requests, r.writes, r.tickets_touched, r.approved, r.rejected, r.expired, r.denied, r.limited, r.failed].map((n, i) => <Td key={i} className={n ? "" : "text-mute"}>{n.toLocaleString()}</Td>)}
                <Td className="whitespace-nowrap text-mute">{r.last_seen ? ago(r.last_seen) : "Never"}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      {rows.length > 0 && (
        <>
          <div className="mb-2 mt-8 flex items-center gap-3"><h3 className="mr-auto text-[13px] font-semibold">Requests</h3>
            <Select aria-label="Show" value={decision} onChange={(e) => setDecision(e.target.value)} className={`${selectCls} w-48`}><option value="">All</option>{Object.entries(DECISION).map(([k, v]) => <option key={k} value={k}>{v.label}</option>)}</Select>
          </div>
          {ev.isPending && <Loading shape="table" label="Loading requests…" />}
          {ev.isSuccess && events.length === 0 && <EmptyState>No requests like that.</EmptyState>}
          {events.length > 0 && (
            <Table>
              <thead><tr><Th>When</Th><Th>Agent</Th><Th>What</Th><Th>On</Th><Th>Outcome</Th></tr></thead>
              <tbody>
                {events.map((e) => { const d = DECISION[e.decision] ?? DECISION.allowed!; const failed = e.decision === "allowed" && e.status >= 400; return (
                  <tr key={e.id}>
                    <Td className="whitespace-nowrap tabular-nums">{when(e.created_at)}</Td>
                    <Td className="font-medium">{e.app || e.name}{e.app && <span className="font-normal text-mute"> for {e.name}</span>}</Td>
                    <Td>{e.tool ? e.tool.replace(/_/g, " ") : e.route.replace("/api/v1", "")}</Td>
                    <Td className="max-w-40 truncate text-mute">{e.target}</Td>
                    <Td><Tag tone={failed ? "bad" : d.tone}>{failed ? `Failed (${e.status})` : d.label}</Tag></Td>
                  </tr>
                ); })}
              </tbody>
            </Table>
          )}
          {ev.hasNextPage && <Button className="mt-4" busy={ev.isFetchingNextPage} onClick={() => ev.fetchNextPage()}>Show more</Button>}
        </>
      )}
    </>
  );
}

type Traces = { configured: boolean; endpoint: string; header_names: string[]; last_ok_at: string | null; last_error: string };

function TracesForm({ t }: { t: Traces }) {
  const [endpoint, setEndpoint] = useState(t.endpoint);
  const [header, setHeader] = useState(t.header_names[0] ?? "Authorization");
  const [value, setValue] = useState("");
  const [said, setSaid] = useState<{ ok: boolean; text: string } | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const again = () => qc.invalidateQueries({ queryKey: ["agent-traces"] });
  const save = useMutation({
    mutationFn: () => api<Traces>("/api/v1/agents/traces", { method: "PUT", body: { endpoint, headers: value ? { [header.trim()]: value } : undefined } }),
    onSuccess: (d) => { toast("Traces saved"); setEndpoint(d.endpoint); setValue(""); setSaid(null); again(); },
  });
  const test = useMutation({
    mutationFn: () => api<{ ok: boolean; error?: string }>("/api/v1/agents/traces/test", { method: "POST" }),
    onSuccess: (d) => { setSaid(d.ok ? { ok: true, text: "It works: look for the span execute_tool provost_connection_test." } : { ok: false, text: sentence(`The test failed: ${d.error}`) }); again(); },
    onError: (e: Error) => setSaid({ ok: false, text: e.message }),
  });
  const remove = useMutation({ mutationFn: () => api("/api/v1/agents/traces", { method: "DELETE" }), onSuccess: () => { toast("Traces stopped"); again(); } });
  const errs = save.error instanceof ApiError ? save.error.errors ?? {} : {};
  const dirty = endpoint !== t.endpoint || !!value;
  return (
    <form className="max-w-xl space-y-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      {t.configured && <p className="flex flex-wrap items-center gap-2"><Health error={t.last_error} okAt={t.last_ok_at} waiting="Nothing sent yet" />{t.last_error && <span className="text-red">{sentence(t.last_error)}</span>}</p>}
      <TextField label="OTLP endpoint" type="url" required value={endpoint} onValue={setEndpoint} error={errs.endpoint} placeholder="https://otlp.example.com" hint="OTLP over HTTP. /v1/traces is added when it is missing." spellCheck={false} autoComplete="off" />
      <div className="grid gap-4 sm:grid-cols-[12rem_minmax(0,1fr)]">
        <TextField label="Header (optional)" value={header} onValue={setHeader} spellCheck={false} autoComplete="off" />
        <PasswordField label="Its value" value={value} onValue={setValue} error={errs.headers} autoComplete="new-password" placeholder={t.header_names.length ? "Saved. Enter a new one to replace it" : "Bearer …"} />
      </div>
      {save.isError && !Object.keys(errs).length && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      {said && <p role="status" className={said.ok ? "text-green" : "text-red"}>{said.text}</p>}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={!dirty} busy={save.isPending}>Save</Button>
        {t.configured && <Button type="button" disabled={dirty} busy={test.isPending} onClick={() => test.mutate()}>Send a test</Button>}
        {t.configured && <Button type="button" variant="danger" className="ml-auto" busy={remove.isPending} onClick={() => remove.mutate()}>Stop sending</Button>}
      </div>
    </form>
  );
}

function TracesTab() {
  const q = useQuery({ queryKey: ["agent-traces"], queryFn: () => api<Traces>("/api/v1/agents/traces") });
  return (
    <>
      <p className="mb-5 max-w-2xl text-mute">Send a trace of every agent request to your own observability tool, joined to the agent's own trace when it sends one. Traces say which agent did what, how long it took and how it ended. They never hold ticket text.</p>
      {q.isPending && <Loading shape="form" label="Loading…" />}
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.data && <TracesForm key={q.data.endpoint + q.data.header_names.join()} t={q.data} />}
    </>
  );
}

/** Admin: what AI agents and connected apps may do, and what they did. */
export default function AdminAgents() {
  const licensed = useLicensed("agent_governance");
  const qc = useQueryClient();
  const toast = useToast();
  const s = useQuery({ queryKey: ["agent-settings"], queryFn: () => api<Settings>("/api/v1/agents/settings") });
  const p = useQuery({ queryKey: ["agent-policies"], queryFn: () => api<{ data: Policy[] }>("/api/v1/agents/policies") });
  const only = useMutation({
    mutationFn: (v: boolean) => api("/api/v1/agents/settings", { method: "PATCH", body: { mcp_agents_only: v } }),
    onSuccess: () => { toast("Saved"); qc.invalidateQueries({ queryKey: ["agent-settings"] }); },
  });
  const policies = p.data?.data ?? [];
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Agents" description="Decide what AI agents, and the AI apps people connect to their account, may do. People's own work is not affected." />
      {s.isError && <p role="alert" className="text-sm text-red">{s.error.message}</p>}
      {(s.isPending || licensed === undefined) && <Loading shape="table" label="Loading agents…" />}
      {s.data && <Pause s={s.data} />}
      {licensed === false && <div className="mb-6"><NeedsLicence>Policies, approvals, limits, activity and traces are part of the paid edition. Pausing is free.{policies.length > 0 && " Your policies still apply, and you can remove them."}</NeedsLicence></div>}
      {s.data && licensed !== undefined && (
        <Tabs>
          <TabList aria-label="Agents" className="mb-5">
            <Tab id="agents">Agents and apps</Tab>
            {(licensed || policies.length > 0) && <Tab id="policies">Policies</Tab>}
            {licensed && <Tab id="activity">Activity</Tab>}
            {licensed && <Tab id="traces">Traces</Tab>}
          </TabList>
          <TabPanel id="agents">
            <Subjects policies={policies} licensed={licensed} />
            {(licensed || s.data.mcp_agents_only) && (
              <div className="mt-6 max-w-2xl">
                <CheckboxField checked={s.data.mcp_agents_only} disabled={only.isPending} onChange={(e) => only.mutate(e.target.checked)} label="Only agents and connected apps may use MCP"
                  hint="A person's own API token looks the same whether a script or an AI holds it, so policies can't cover it. This keeps such tokens off the MCP address. They still work on the REST API." />
                {only.isError && <p role="alert" className="mt-1 text-sm text-red">{only.error.message}</p>}
              </div>
            )}
          </TabPanel>
          <TabPanel id="policies">{p.isPending ? <Loading shape="list" label="Loading policies…" /> : <Policies policies={policies} licensed={licensed} />}</TabPanel>
          <TabPanel id="activity"><Activity /></TabPanel>
          <TabPanel id="traces"><TracesTab /></TabPanel>
        </Tabs>
      )}
    </div>
  );
}
