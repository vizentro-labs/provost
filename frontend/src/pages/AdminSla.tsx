import { useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Tag } from "@/components/ui/badge";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { PageHeader, EmptyState } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";

type Policy = {
  id?: string; name: string; kinds: string[]; priorities: number[]; response_minutes: number | null; resolution_minutes: number | null;
  calendar_id: string | null; position: number; active: boolean;
};
type Window = { days: number[]; start: string; end: string };
type Calendar = { id: string; name: string; timezone: string; windows: Window[] };

const KINDS: [string, string][] = [["incident", "Incidents"], ["request", "Requests"], ["problem", "Problems"], ["change", "Changes"]];
const PRIORITIES: [number, string][] = [[1, "1 · Critical"], [2, "2 · High"], [3, "3 · Medium"], [4, "4 · Low"]];
const DAYS: [number, string][] = [[1, "Mon"], [2, "Tue"], [3, "Wed"], [4, "Thu"], [5, "Fri"], [6, "Sat"], [0, "Sun"]];
const UNITS = { minutes: 1, hours: 60, days: 1440 } as const;
type Unit = keyof typeof UNITS;

/** 90 → "1 h 30 min"; shown wherever a target is listed. */
function span(m: number | null | undefined) {
  if (m == null) return "No target";
  const d = Math.floor(m / 1440), h = Math.floor((m % 1440) / 60), mi = m % 60;
  return [d && `${d} d`, h && `${h} h`, mi && `${mi} min`].filter(Boolean).join(" ") || "0 min";
}
function split(m: number | null): { n: string; unit: Unit } {
  if (m == null) return { n: "", unit: "hours" };
  if (m % 1440 === 0) return { n: String(m / 1440), unit: "days" };
  if (m % 60 === 0) return { n: String(m / 60), unit: "hours" };
  return { n: String(m), unit: "minutes" };
}
const dayList = (days: number[]) => DAYS.filter(([d]) => days.includes(d)).map(([, l]) => l).join(", ");

function Duration({ label, value, onChange }: { label: string; value: { n: string; unit: Unit }; onChange: (v: { n: string; unit: Unit }) => void }) {
  return (
    <div>
      <span className="mb-1 block text-sm font-semibold">{label}</span>
      <div className="flex gap-2">
        <Input aria-label={`${label}, amount`} inputMode="numeric" value={value.n} onChange={(e) => onChange({ ...value, n: e.target.value.replace(/\D/g, "") })} placeholder="No target" className="w-28" />
        <Select aria-label={`${label}, unit`} value={value.unit} onChange={(e) => onChange({ ...value, unit: e.target.value as Unit })} className={`${selectCls} w-32`}>
          {Object.keys(UNITS).map((u) => <option key={u} value={u}>{u}</option>)}
        </Select>
      </div>
    </div>
  );
}

function Checks<T extends string | number>({ legend, options, value, onChange }: { legend: string; options: [T, string][]; value: T[]; onChange: (v: T[]) => void }) {
  return (
    <fieldset>
      <legend className="mb-1 text-sm font-semibold">{legend}</legend>
      <div className="flex flex-wrap gap-x-4 gap-y-2">
        {options.map(([v, l]) => (
          <label key={String(v)} className="flex min-h-9 cursor-pointer items-center gap-2 text-sm">
            <Checkbox checked={value.includes(v)} onChange={(e) => onChange(e.target.checked ? [...value, v] : value.filter((x) => x !== v))} className="h-4 w-4 accent-navy" />{l}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function PolicyForm({ initial, calendars, onDone }: { initial: Policy; calendars: Calendar[]; onDone: () => void }) {
  const [p, setP] = useState(initial);
  const [resp, setResp] = useState(split(initial.response_minutes));
  const [reso, setReso] = useState(split(initial.resolution_minutes));
  const qc = useQueryClient();
  const toast = useToast();
  const mins = (v: { n: string; unit: Unit }) => (v.n === "" ? null : Number(v.n) * UNITS[v.unit]);
  const save = useMutation({
    mutationFn: () => api(p.id ? `/api/v1/sla/policies/${p.id}` : "/api/v1/sla/policies", {
      method: p.id ? "PATCH" : "POST",
      body: { name: p.name.trim(), kinds: p.kinds, priorities: p.priorities, response_minutes: mins(resp), resolution_minutes: mins(reso), calendar_id: p.calendar_id, position: p.position, active: p.active },
    }),
    onSuccess: () => { toast(`Saved ${p.name.trim()}`); qc.invalidateQueries({ queryKey: ["sla-policies"] }); onDone(); },
  });
  const noTarget = mins(resp) === null && mins(reso) === null;
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-5">
      <label className="block text-sm font-semibold">Name
        <Input value={p.name} onChange={(e) => setP({ ...p, name: e.target.value })} required maxLength={100} className="mt-1" placeholder="e.g. Critical incidents" />
      </label>
      <Checks legend="Applies to" options={KINDS} value={p.kinds} onChange={(kinds) => setP({ ...p, kinds })} />
      <Checks legend="Priorities" options={PRIORITIES} value={p.priorities} onChange={(priorities) => setP({ ...p, priorities })} />
      <div className="grid gap-4 sm:grid-cols-2">
        <Duration label="First response within" value={resp} onChange={setResp} />
        <Duration label="Resolution within" value={reso} onChange={setReso} />
      </div>
      <label className="flex flex-col gap-1 text-sm font-semibold">Counts time
        <Select searchable value={p.calendar_id ?? ""} onChange={(e) => setP({ ...p, calendar_id: e.target.value || null })} className={`${selectCls} w-full`}>
          <option value="">Around the clock</option>
          {calendars.map((c) => <option key={c.id} value={c.id}>During {c.name}</option>)}
        </Select>
      </label>
      <label className="flex flex-col gap-1 text-sm font-semibold">Order
        <Input inputMode="numeric" value={String(p.position)} onChange={(e) => setP({ ...p, position: Number(e.target.value.replace(/\D/g, "")) || 0 })} className="w-28" aria-describedby="order-help" />
        <span id="order-help" className="text-sm font-normal text-mute">A ticket gets the first matching target, lowest number first.</span>
      </label>
      <label className="flex min-h-9 cursor-pointer items-center gap-2 text-sm font-semibold">
        <Checkbox checked={p.active} onChange={(e) => setP({ ...p, active: e.target.checked })} className="h-4 w-4 accent-navy" />Active
      </label>
      {noTarget && <p className="text-sm text-amber">Set at least one target, or this does nothing.</p>}
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={noTarget || p.kinds.length === 0 || p.priorities.length === 0} busy={save.isPending}>Save target</Button>
      </div>
    </form>
  );
}

function CalendarForm({ onDone }: { onDone: () => void }) {
  const zones: string[] = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  const [name, setName] = useState("");
  const [tz, setTz] = useState(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
  const [windows, setWindows] = useState<Window[]>([{ days: [1, 2, 3, 4, 5], start: "09:00", end: "17:00" }]);
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => api("/api/v1/sla/calendars", { method: "POST", body: { name: name.trim(), timezone: tz, windows } }),
    onSuccess: () => { toast(`Saved ${name.trim()}`); qc.invalidateQueries({ queryKey: ["sla-calendars"] }); onDone(); },
  });
  const set = (i: number, patch: Partial<Window>) => setWindows(windows.map((w, j) => (j === i ? { ...w, ...patch } : w)));
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-5">
      <label className="block text-sm font-semibold">Name
        <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} className="mt-1" placeholder="e.g. Office hours" />
      </label>
      <label className="block text-sm font-semibold">Time zone
        <Input list="zones" value={tz} onChange={(e) => setTz(e.target.value)} required className="mt-1" autoComplete="off" />
        <datalist id="zones">{zones.map((z) => <option key={z} value={z} />)}</datalist>
      </label>
      <div className="space-y-4">
        {windows.map((w, i) => (
          <div key={i} className="space-y-2 rounded-lg border border-line p-3">
            <Checks legend="Days" options={DAYS} value={w.days} onChange={(days) => set(i, { days })} />
            <div className="flex flex-wrap items-end gap-3">
              <label className="text-sm font-semibold">From<Input type="time" value={w.start} onChange={(e) => set(i, { start: e.target.value })} required className="mt-1 w-32" /></label>
              <label className="text-sm font-semibold">To<Input type="time" value={w.end} onChange={(e) => set(i, { end: e.target.value })} required className="mt-1 w-32" /></label>
              {windows.length > 1 && <Button type="button" variant="ghost" onClick={() => setWindows(windows.filter((_, j) => j !== i))}>Remove these hours</Button>}
            </div>
          </div>
        ))}
        <Button type="button" onClick={() => setWindows([...windows, { days: [6], start: "09:00", end: "13:00" }])}><Plus size={15} aria-hidden />Add more hours</Button>
      </div>
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={windows.some((w) => w.days.length === 0)} busy={save.isPending}>Save business hours</Button>
      </div>
    </form>
  );
}

const blank: Policy = { name: "", kinds: ["incident", "request"], priorities: [1, 2, 3, 4], response_minutes: 60, resolution_minutes: 480, calendar_id: null, position: 100, active: true };

/** Admin: how fast tickets must be answered and solved, and which hours count. */
export default function AdminSla() {
  const qc = useQueryClient();
  const toast = useToast();
  const policies = useQuery({ queryKey: ["sla-policies"], queryFn: () => api<{ data: Policy[] }>("/api/v1/sla/policies") });
  const calendars = useQuery({ queryKey: ["sla-calendars"], queryFn: () => api<{ data: Calendar[] }>("/api/v1/sla/calendars") });
  const [editing, setEditing] = useState<Policy | null>(null);
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<{ kind: "policy" | "calendar"; id: string; name: string } | null>(null);
  const cals = calendars.data?.data ?? [];
  const calName = (id: string | null) => (id ? cals.find((c) => c.id === id)?.name ?? "Unknown hours" : "Around the clock");
  const del = useMutation({
    mutationFn: (d: NonNullable<typeof deleting>) => api(`/api/v1/sla/${d.kind === "policy" ? "policies" : "calendars"}/${d.id}`, { method: "DELETE" }),
    onSuccess: (_x, d) => { toast(`Deleted ${d.name}`); setDeleting(null); qc.invalidateQueries({ queryKey: ["sla-policies"] }); qc.invalidateQueries({ queryKey: ["sla-calendars"] }); },
  });

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="SLA targets" description="Say how quickly each kind of ticket must get a first answer and be resolved. The clock stops while a ticket is pending, and warns the team at three quarters.">
        <Button variant="primary" onClick={() => setEditing(blank)}><Plus size={15} aria-hidden />New target</Button>
      </PageHeader>

      {policies.isError && <p role="alert" className="text-sm text-red">{policies.error.message}</p>}
      {policies.isPending && <Loading shape="list" label="Loading targets…" />}
      {policies.data?.data.length === 0 && <EmptyState action={<Button onClick={() => setEditing(blank)}>New target</Button>}>No targets yet, so tickets have no deadline. Create one to start the clock.</EmptyState>}
      {!!policies.data?.data.length && (
        <List>
          {policies.data.data.map((p) => (
            <li key={p.id} className="flex items-center gap-3 px-4 py-3">
              <button onClick={() => setEditing(p)} className="min-w-0 flex-1 cursor-pointer text-left">
                <span className="block truncate font-semibold hover:text-blue">{p.name}</span>
                <span className="block truncate text-sm text-mute">
                  {p.kinds.join(", ")} · P{[...p.priorities].sort().join(", P")} · respond in {span(p.response_minutes)} · resolve in {span(p.resolution_minutes)} · {calName(p.calendar_id).toLowerCase()}
                </span>
              </button>
              {!p.active && <Tag tone="warn">Off</Tag>}
              <Button variant="ghost" size="icon" aria-label={`Delete ${p.name}`} onClick={() => setDeleting({ kind: "policy", id: p.id!, name: p.name })}><Trash2 size={15} aria-hidden /></Button>
            </li>
          ))}
        </List>
      )}

      <div className="mb-2 mt-10 flex flex-wrap items-center gap-3">
        <h2 className="text-lg font-semibold">Business hours</h2>
        <Button className="ml-auto" onClick={() => setAdding(true)}><Plus size={15} aria-hidden />New business hours</Button>
      </div>
      <p className="mb-4 max-w-2xl text-sm text-mute">A target can count only these hours, so a ticket raised on Friday evening is not late on Saturday. Without hours, a target counts around the clock.</p>
      {calendars.data?.data.length === 0 && <EmptyState>None yet. Targets count around the clock.</EmptyState>}
      {!!cals.length && (
        <List>
          {cals.map((c) => (
            <li key={c.id} className="flex items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <span className="block truncate font-semibold">{c.name}</span>
                <span className="block truncate text-sm text-mute">{c.timezone} · {c.windows.map((w) => `${dayList(w.days)} ${w.start}–${w.end}`).join("; ")}</span>
              </div>
              <Button variant="ghost" size="icon" aria-label={`Delete ${c.name}`} onClick={() => setDeleting({ kind: "calendar", id: c.id, name: c.name })}><Trash2 size={15} aria-hidden /></Button>
            </li>
          ))}
        </List>
      )}

      <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
        {editing && (
          <DialogContent title={editing.id ? "Edit target" : "New target"} className="top-[6%] max-h-[88dvh] w-[min(94vw,40rem)] overflow-y-auto">
            <PolicyForm initial={editing} calendars={cals} onDone={() => setEditing(null)} />
          </DialogContent>
        )}
      </Dialog>
      <Dialog open={adding} onOpenChange={setAdding}>
        {adding && (
          <DialogContent title="New business hours" className="top-[6%] max-h-[88dvh] w-[min(94vw,40rem)] overflow-y-auto">
            <CalendarForm onDone={() => setAdding(false)} />
          </DialogContent>
        )}
      </Dialog>
      <Dialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(null)}>
        {deleting && (
          <DialogContent title={deleting.kind === "policy" ? "Delete this target?" : "Delete these hours?"}>
            <p className="mb-5 text-sm text-mute">
              {deleting.kind === "policy"
                ? `“${deleting.name}” stops applying to new tickets. Clocks already running on open tickets keep going.`
                : `“${deleting.name}” is removed. Targets that used it will count around the clock.`}
            </p>
            {del.isError && <p role="alert" className="mb-3 text-sm text-red">{del.error.message}</p>}
            <div className="flex justify-end gap-2">
              <Button onClick={() => setDeleting(null)}>Keep it</Button>
              <Button variant="danger" onClick={() => del.mutate(deleting)} disabled={del.isPending}>Delete</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
