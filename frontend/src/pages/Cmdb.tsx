import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, Pencil, Plus, Search, Trash2, Upload, X } from "lucide-react";
import { api, qs } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Button } from "@/components/ui/button";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { selectCls } from "@/components/QueryBuilder";
import { Tag } from "@/components/ui/badge";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";
import { useToast } from "@/components/Toast";
import { ago } from "@/lib/utils";

type Ci = { id: string; name: string; class: string; status: string; owner_team_id?: string | null; attributes?: Record<string, unknown>; version?: number; updated_at?: string };
type Impact = { affected_count: number; open_tickets: number; cis: (Ci & { depth: number; open_tickets: number })[] };
type Edge = { id: string; from_ci: string; to_ci: string; type: string };
type Graph = { root: string; nodes: (Ci & { depth: number })[]; edges: Edge[] };
type Team = { id: string; name: string };
type ImportReport = { dry_run: boolean; total: number; created: number; updated: number; failed: number; rows: { row: number; result: string; error?: string; fields?: Record<string, string> }[] };

const STATUSES = ["planned", "active", "maintenance", "retired"] as const;
const REL_TYPES = [{ id: "depends_on", label: "depends on" }, { id: "runs_on", label: "runs on" }, { id: "connects_to", label: "connects to" }];
const words = (s: string) => s.replace(/_/g, " ");
const relWord = (t: string) => REL_TYPES.find((r) => r.id === t)?.label ?? words(t);
const STATUS_TONE: Record<string, "ok" | "warn" | "neutral" | "info"> = { active: "ok", maintenance: "warn", planned: "info", retired: "neutral" };
const StatusTag = ({ s }: { s: string }) => <Tag tone={STATUS_TONE[s] ?? "neutral"}>{words(s)}</Tag>;

const useTeams = () => useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: Team[] }>("/api/v1/teams"), retry: false });
const useTeamName = () => {
  const q = useTeams();
  return (id?: string | null) => q.data?.data.find((t) => t.id === id)?.name ?? "—";
};
const ItemLink = ({ c }: { c: Pick<Ci, "id" | "name"> }) => <Link to={`/cmdb/${c.id}`} className="font-semibold text-blue hover:underline">{c.name}</Link>;
const show = (v: unknown) => (typeof v === "string" ? v : JSON.stringify(v));

/** Add or edit one asset: name, type, status, owner and any number of plain attributes. */
function AssetForm({ ci, types, onDone }: { ci?: Ci; types: string[]; onDone: (c: Ci) => void }) {
  const teams = useTeams().data?.data ?? [];
  const [name, setName] = useState(ci?.name ?? "");
  const [cls, setCls] = useState(ci?.class ?? "");
  const [status, setStatus] = useState(ci?.status ?? "active");
  const [team, setTeam] = useState(ci?.owner_team_id ?? "");
  const [attrs, setAttrs] = useState<[string, string][]>(() => Object.entries(ci?.attributes ?? {}).map(([k, v]) => [k, show(v)]));
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () => {
      const attributes = Object.fromEntries(attrs.filter(([k]) => k.trim()).map(([k, v]) => [k.trim(), v]));
      const body = { name: name.trim(), status, owner_team_id: team || null, attributes, ...(ci ? {} : { class: cls.trim() }) };
      return ci
        ? api<Ci>(`/api/v1/cis/${ci.id}`, { method: "PATCH", body, headers: ci.version ? { "If-Match": String(ci.version) } : undefined })
        : api<Ci>("/api/v1/cis", { method: "POST", body });
    },
    onSuccess: (c) => { qc.invalidateQueries({ queryKey: ["cis"] }); qc.invalidateQueries({ queryKey: ["ci", c.id] }); onDone(c); },
  });
  const err = (save.error as { errors?: Record<string, string> } | null)?.errors ?? {};
  const listId = "asset-types";
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      <label className="block text-sm font-semibold">Name
        <Input className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required autoFocus placeholder="e.g. vpn-gateway-01" />
        {err.name && <span className="mt-1 block text-sm font-normal text-red">Name is {err.name}.</span>}
      </label>
      <div className="grid gap-4 sm:grid-cols-2">
        <label className="block text-sm font-semibold">Type
          <Input className="mt-1 font-normal" value={cls} onChange={(e) => setCls(e.target.value)} maxLength={64} required disabled={!!ci} list={listId} placeholder="e.g. server, application, laptop" />
          <datalist id={listId}>{types.map((t) => <option key={t} value={t} />)}</datalist>
          {ci && <span className="mt-1 block text-[12.5px] font-normal text-mute">The type cannot change once an asset exists.</span>}
        </label>
        <label className="block text-sm font-semibold">Status
          <Select value={status} onChange={(e) => setStatus(e.target.value)} className={`${selectCls} mt-1 w-full font-normal`}>
            {STATUSES.map((s) => <option key={s} value={s}>{words(s).replace(/^./, (c) => c.toUpperCase())}</option>)}
          </Select>
        </label>
      </div>
      <label className="block text-sm font-semibold">Owner team
        <Select searchable value={team} onChange={(e) => setTeam(e.target.value)} className={`${selectCls} mt-1 w-full font-normal`}>
          <option value="">No owner</option>
          {teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </Select>
      </label>
      <fieldset>
        <legend className="mb-1 text-sm font-semibold">Attributes <span className="font-normal text-mute">(optional)</span></legend>
        <p className="mb-2 text-[12.5px] text-mute">Anything worth knowing: environment, IP address, serial number, location.</p>
        <div className="space-y-2">
          {attrs.map(([k, v], i) => (
            <div key={i} className="flex gap-2">
              <Input aria-label="Attribute name" value={k} placeholder="Name" className="w-40" onChange={(e) => setAttrs(attrs.map((a, j) => (j === i ? [e.target.value, a[1]] : a)))} />
              <Input aria-label="Attribute value" value={v} placeholder="Value" className="flex-1" onChange={(e) => setAttrs(attrs.map((a, j) => (j === i ? [a[0], e.target.value] : a)))} />
              <button type="button" aria-label={`Remove ${k || "attribute"}`} onClick={() => setAttrs(attrs.filter((_, j) => j !== i))} className="grid h-8 w-8 shrink-0 cursor-pointer place-items-center rounded-md text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>
            </div>
          ))}
          <Button type="button" size="sm" variant="ghost" onClick={() => setAttrs([...attrs, ["", ""]])}><Plus size={14} aria-hidden />Add an attribute</Button>
        </div>
      </fieldset>
      {save.isError && !Object.keys(err).length && <p role="alert" className="text-sm text-red">{(save.error as Error).message}</p>}
      {Object.keys(err).filter((k) => k !== "name").map((k) => <p key={k} role="alert" className="text-sm text-red">{words(k)}: {err[k]}</p>)}
      <div className="flex justify-end gap-2 pt-1">
        <Button type="submit" variant="primary" busy={save.isPending}>{ci ? "Save changes" : "Add asset"}</Button>
      </div>
    </form>
  );
}

/** Import assets from a CSV file. Checks first, then imports; rows with the same type and name are updated, not doubled. */
function ImportForm({ onDone }: { onDone: () => void }) {
  const [csv, setCsv] = useState("");
  const [report, setReport] = useState<ImportReport | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const run = useMutation({
    mutationFn: (dry: boolean) => api<ImportReport>(`/api/v1/cis/import${dry ? "?dry_run=true" : ""}`, { method: "POST", body: csv, headers: { "Content-Type": "text/csv" } }),
    onSuccess: (r) => {
      if (r.dry_run) { setReport(r); return; }
      qc.invalidateQueries({ queryKey: ["cis"] });
      toast(`Imported: ${r.created} added, ${r.updated} updated${r.failed ? `, ${r.failed} skipped` : ""}`);
      onDone();
    },
  });
  const bad = report?.rows.filter((r) => r.result === "error") ?? [];
  return (
    <div className="space-y-4">
      <p className="text-sm text-mute">One asset per row, with a header row. Columns: <code className="rounded bg-paper px-1">class</code>, <code className="rounded bg-paper px-1">name</code>, and optionally <code className="rounded bg-paper px-1">status</code>, <code className="rounded bg-paper px-1">owner_team</code> (a team name) and <code className="rounded bg-paper px-1">attributes.&lt;name&gt;</code> for each attribute. An asset with the same type and name is updated, not added twice.</p>
      <div className="flex items-center gap-2">
        <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-line bg-white px-3 text-[13px] font-semibold hover:bg-paper">
          <Upload size={14} aria-hidden />Choose a CSV file
          <input type="file" accept=".csv,text/csv" hidden onChange={async (e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) { setCsv(await f.text()); setReport(null); } }} />
        </label>
        <span className="text-[12.5px] text-mute">or paste it below</span>
      </div>
      <Textarea aria-label="CSV" value={csv} onChange={(e) => { setCsv(e.target.value); setReport(null); }} rows={7} spellCheck={false} className="font-mono text-[12.5px]"
        placeholder={"class,name,status,owner_team,attributes.environment\nserver,vpn-gateway-01,active,Network,production"} />
      {report && (
        <div className="rounded-lg bg-paper p-3 text-sm">
          <p className="font-semibold">{report.total} row{report.total === 1 ? "" : "s"}: {report.created} to add, {report.updated} to update{report.failed ? `, ${report.failed} with problems` : ""}.</p>
          {bad.length > 0 && <ul className="mt-2 space-y-1 text-red">{bad.slice(0, 8).map((r) => <li key={r.row}>Row {r.row}: {r.fields ? Object.entries(r.fields).map(([k, v]) => `${k} ${v}`).join("; ") : r.error}</li>)}</ul>}
        </div>
      )}
      {run.isError && <p role="alert" className="text-sm text-red">{(run.error as Error).message}</p>}
      <div className="flex justify-end gap-2">
        <Button onClick={() => run.mutate(true)} disabled={!csv.trim()} busy={run.isPending && run.variables === true}>Check</Button>
        <Button variant="primary" onClick={() => run.mutate(false)} disabled={!report || report.created + report.updated === 0} busy={run.isPending && run.variables === false}>Import</Button>
      </div>
    </div>
  );
}

export function CmdbList() {
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  const { can } = useAuth();
  const write = can("cmdb:write");
  const nav = useNavigate();
  const team = useTeamName();
  const { data, isPending } = useQuery({ queryKey: ["cis", q, status], queryFn: () => api<{ data: Ci[] }>(`/api/v1/cis${qs({ limit: 100, q, status })}`) });
  const rows = data?.data ?? [];
  const types = useMemo(() => [...new Set(rows.map((r) => r.class))].sort(), [rows]);
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Assets" description="The servers, applications, devices and services your tickets are about, and what depends on what.">
        {write && <Button onClick={() => setImporting(true)}><Upload size={14} aria-hidden />Import CSV</Button>}
        {write && <Button variant="primary" onClick={() => setAdding(true)}><Plus size={14} aria-hidden />Add asset</Button>}
      </PageHeader>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="relative w-72"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input aria-label="Search assets" placeholder="Search by name…" name="q" autoComplete="off" className="pl-9" value={q} onChange={(e) => setQ(e.target.value)} /></div>
        <Select aria-label="Status" value={status} onChange={(e) => setStatus(e.target.value)} className={`${selectCls} w-40`}>
          <option value="">Any status</option>
          {STATUSES.map((s) => <option key={s} value={s}>{words(s).replace(/^./, (c) => c.toUpperCase())}</option>)}
        </Select>
      </div>
      {isPending && <Loading shape="table" label="Loading assets…" />}
      {data && rows.length === 0 && (q || status
        ? <EmptyState>No assets match. Try another name or status.</EmptyState>
        : <EmptyState title="No assets yet." action={write && <><Button variant="primary" size="sm" onClick={() => setAdding(true)}><Plus size={14} aria-hidden />Add asset</Button><Button size="sm" onClick={() => setImporting(true)}>Import CSV</Button></>}>
            Add the things your tickets are about, then link tickets to them and see what an outage would touch.
          </EmptyState>)}
      {rows.length > 0 && (
        <Table>
          <thead><tr><Th>Name</Th><Th>Type</Th><Th>Status</Th><Th>Owner team</Th><Th className="text-right">Updated</Th></tr></thead>
          <tbody>
            {rows.map((c) => <tr key={c.id}><Td><ItemLink c={c} /></Td><Td>{words(c.class)}</Td><Td><StatusTag s={c.status} /></Td><Td>{team(c.owner_team_id)}</Td><Td className="text-right text-mute">{c.updated_at ? ago(c.updated_at) : ""}</Td></tr>)}
          </tbody>
        </Table>
      )}
      <Dialog open={adding} onOpenChange={setAdding}>
        {adding && <DialogContent title="Add an asset" className="top-[6%] max-h-[88dvh] w-[min(94vw,36rem)] overflow-y-auto"><AssetForm types={types} onDone={(c) => { setAdding(false); nav(`/cmdb/${c.id}`); }} /></DialogContent>}
      </Dialog>
      <Dialog open={importing} onOpenChange={setImporting}>
        {importing && <DialogContent title="Import assets" className="top-[6%] max-h-[88dvh] w-[min(94vw,40rem)] overflow-y-auto"><ImportForm onDone={() => setImporting(false)} /></DialogContent>}
      </Dialog>
    </div>
  );
}

/** Link this asset to another, in either direction. */
function RelateForm({ ci, onDone }: { ci: Ci; onDone: () => void }) {
  const [dir, setDir] = useState<"out" | "in">("out");
  const [type, setType] = useState("depends_on");
  const [q, setQ] = useState("");
  const [other, setOther] = useState<Ci | null>(null);
  const found = useQuery({ queryKey: ["cis", "pick", q], queryFn: () => api<{ data: Ci[] }>(`/api/v1/cis${qs({ limit: 8, q })}`), enabled: !other });
  const qc = useQueryClient();
  const add = useMutation({
    mutationFn: () => dir === "out"
      ? api(`/api/v1/cis/${ci.id}/relationships`, { method: "POST", body: { to_ci: other!.id, type } })
      : api(`/api/v1/cis/${other!.id}/relationships`, { method: "POST", body: { to_ci: ci.id, type } }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["ci-graph", ci.id] }); qc.invalidateQueries({ queryKey: ["ci-impact", ci.id] }); onDone(); },
  });
  const options = (found.data?.data ?? []).filter((c) => c.id !== ci.id);
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (other) add.mutate(); }}>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block text-sm font-semibold">Direction
          <Select value={dir} onChange={(e) => setDir(e.target.value as "out" | "in")} className={`${selectCls} mt-1 w-full font-normal`}>
            <option value="out">{ci.name} → the other asset</option>
            <option value="in">The other asset → {ci.name}</option>
          </Select>
        </label>
        <label className="block text-sm font-semibold">Relationship
          <Select value={type} onChange={(e) => setType(e.target.value)} className={`${selectCls} mt-1 w-full font-normal`}>
            {REL_TYPES.map((r) => <option key={r.id} value={r.id}>{r.label}</option>)}
          </Select>
        </label>
      </div>
      <div>
        <p className="mb-1 text-sm font-semibold">Other asset</p>
        {other
          ? <div className="flex items-center gap-2 rounded-lg border border-line px-3 py-2"><span className="flex-1 font-medium">{other.name} <span className="font-normal text-mute">{words(other.class)}</span></span><Button size="sm" variant="ghost" onClick={() => setOther(null)}>Change</Button></div>
          : <>
              <Input aria-label="Search assets" placeholder="Search by name…" value={q} onChange={(e) => setQ(e.target.value)} autoFocus />
              <ul className="mt-2 max-h-48 overflow-y-auto rounded-lg border border-line">
                {options.map((c) => <li key={c.id}><button type="button" onClick={() => setOther(c)} className="flex w-full cursor-pointer items-center gap-2 px-3 py-2 text-left hover:bg-tint"><span className="font-medium">{c.name}</span><span className="text-mute">{words(c.class)}</span></button></li>)}
                {found.data && options.length === 0 && <li className="px-3 py-2 text-mute">No other asset matches.</li>}
              </ul>
            </>}
      </div>
      {other && <p className="rounded-lg bg-paper px-3 py-2 text-sm">{dir === "out" ? `${ci.name} ${relWord(type)} ${other.name}.` : `${other.name} ${relWord(type)} ${ci.name}.`}</p>}
      {add.isError && <p role="alert" className="text-sm text-red">{(add.error as Error).message}</p>}
      <div className="flex justify-end"><Button type="submit" variant="primary" disabled={!other} busy={add.isPending}>Add relationship</Button></div>
    </form>
  );
}

/** The direct links in one direction, each removable. */
function Links({ title, edges, nodes, side, write, onRemove, empty }: { title: string; edges: Edge[]; nodes: Map<string, Ci>; side: "from_ci" | "to_ci"; write: boolean; onRemove: (e: Edge) => void; empty: string }) {
  return (
    <section>
      <h2 className="mb-2 text-sm font-semibold">{title}</h2>
      {edges.length === 0 ? <p className="text-mute">{empty}</p> : (
        <ul className="divide-y divide-line-soft rounded-lg border border-line bg-white">
          {edges.map((e) => {
            const c = nodes.get(e[side]);
            return (
              <li key={e.id} className="flex items-center gap-3 px-4 py-2.5">
                <span className="w-24 shrink-0 text-[12.5px] text-mute">{relWord(e.type)}</span>
                <span className="min-w-0 flex-1">{c ? <><ItemLink c={c} /> <span className="text-mute">{words(c.class)}</span></> : "Unknown asset"}</span>
                {c && <StatusTag s={c.status} />}
                {write && <button type="button" aria-label={`Remove link to ${c?.name ?? "asset"}`} onClick={() => onRemove(e)} className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

export function CmdbDetail() {
  const { id } = useParams();
  const { can } = useAuth();
  const write = can("cmdb:write");
  const nav = useNavigate();
  const toast = useToast();
  const qc = useQueryClient();
  const team = useTeamName();
  const [editing, setEditing] = useState(false);
  const [relating, setRelating] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const ci = useQuery({ queryKey: ["ci", id], queryFn: () => api<Ci>(`/api/v1/cis/${id}`) });
  const down = useQuery({ queryKey: ["ci-graph", id, "down"], queryFn: () => api<Graph>(`/api/v1/cis/${id}/graph${qs({ direction: "downstream", depth: 1 })}`), retry: false });
  const up = useQuery({ queryKey: ["ci-graph", id, "up"], queryFn: () => api<Graph>(`/api/v1/cis/${id}/graph${qs({ direction: "upstream", depth: 1 })}`), retry: false });
  const impact = useQuery({ queryKey: ["ci-impact", id], queryFn: () => api<Impact>(`/api/v1/cis/${id}/impact`), retry: false });
  const unlink = useMutation({
    mutationFn: (e: Edge) => api(`/api/v1/relationships/${e.id}`, { method: "DELETE" }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["ci-graph", id] }); qc.invalidateQueries({ queryKey: ["ci-impact", id] }); toast("Relationship removed"); },
  });
  const del = useMutation({
    mutationFn: () => api(`/api/v1/cis/${id}`, { method: "DELETE" }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["cis"] }); toast("Asset deleted"); nav("/cmdb"); },
  });
  const nodes = useMemo(() => new Map([...(down.data?.nodes ?? []), ...(up.data?.nodes ?? [])].map((n) => [n.id, n])), [down.data, up.data]);
  const outEdges = (down.data?.edges ?? []).filter((e) => e.from_ci === id);
  const inEdges = (up.data?.edges ?? []).filter((e) => e.to_ci === id);
  const hit = impact.data?.cis ?? [];
  const c = ci.data;
  const attrs = Object.entries(c?.attributes ?? {});

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <Link to="/cmdb" className="mb-4 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />Assets</Link>
      {ci.isPending && <Loading shape="form" />}
      {ci.isError && <p role="alert" className="text-red">{(ci.error as Error).message}</p>}
      {c && (
        <>
          <PageHeader title={c.name} description={<span className="inline-flex flex-wrap items-center gap-2">{words(c.class)} <StatusTag s={c.status} /> owned by {team(c.owner_team_id)}</span>}>
            {write && <Button onClick={() => setEditing(true)}><Pencil size={14} aria-hidden />Edit</Button>}
            {write && <Button variant="danger" onClick={() => setDeleting(true)}><Trash2 size={14} aria-hidden />Delete</Button>}
          </PageHeader>

          <div className="grid gap-8 lg:grid-cols-[minmax(0,1fr)_18rem]">
            <div className="min-w-0 space-y-8">
              <div className="flex items-center"><h2 className="text-[15px] font-bold">Relationships</h2>{write && <Button size="sm" className="ml-auto" onClick={() => setRelating(true)}><Plus size={14} aria-hidden />Add relationship</Button>}</div>
              <Links title="What it depends on" edges={outEdges} nodes={nodes} side="to_ci" write={write} onRemove={(e) => unlink.mutate(e)} empty="It does not depend on anything recorded." />
              <Links title="What depends on it" edges={inEdges} nodes={nodes} side="from_ci" write={write} onRemove={(e) => unlink.mutate(e)} empty="Nothing recorded depends on it." />

              <section>
                <h2 className="mb-2 text-[15px] font-bold">If this goes down</h2>
                {impact.isPending && <Loading />}
                {impact.isError && <p role="alert" className="text-red">{(impact.error as Error).message}</p>}
                {impact.data && hit.length === 0 && <p className="text-mute">Nothing else is affected.</p>}
                {impact.data && hit.length > 0 && (
                  <>
                    <p className="mb-3 text-mute">{impact.data.affected_count} affected asset{impact.data.affected_count === 1 ? "" : "s"}, {impact.data.open_tickets} open ticket{impact.data.open_tickets === 1 ? "" : "s"} on them.</p>
                    <Table>
                      <thead><tr><Th>Name</Th><Th>Type</Th><Th>Owner team</Th><Th className="text-right">Steps away</Th><Th className="text-right">Open tickets</Th></tr></thead>
                      <tbody>
                        {hit.map((x) => <tr key={x.id}><Td><ItemLink c={x} />{x.status !== "active" && <span className="ml-2"><StatusTag s={x.status} /></span>}</Td><Td>{words(x.class)}</Td><Td>{team(x.owner_team_id)}</Td><Td className="text-right">{x.depth}</Td><Td className="text-right">{x.open_tickets}</Td></tr>)}
                      </tbody>
                    </Table>
                  </>
                )}
              </section>
            </div>

            <aside className="space-y-2">
              <h2 className="text-sm font-semibold">Attributes</h2>
              {attrs.length === 0 ? <p className="text-mute">None recorded.{write && <> <button type="button" onClick={() => setEditing(true)} className="cursor-pointer font-medium text-blue hover:underline">Add some</button></>}</p> : (
                <dl className="divide-y divide-line-soft rounded-lg border border-line bg-white">
                  {attrs.map(([k, v]) => <div key={k} className="px-3 py-2"><dt className="text-[12px] text-mute">{words(k)}</dt><dd className="break-words font-medium">{show(v)}</dd></div>)}
                </dl>
              )}
              {c.updated_at && <p className="pt-2 text-[12.5px] text-mute">Updated {ago(c.updated_at)}</p>}
            </aside>
          </div>

          <Dialog open={editing} onOpenChange={setEditing}>
            {editing && <DialogContent title={`Edit ${c.name}`} className="top-[6%] max-h-[88dvh] w-[min(94vw,36rem)] overflow-y-auto"><AssetForm ci={c} types={[]} onDone={() => { setEditing(false); toast("Asset saved"); }} /></DialogContent>}
          </Dialog>
          <Dialog open={relating} onOpenChange={setRelating}>
            {relating && <DialogContent title="Add a relationship" className="top-[6%] max-h-[88dvh] w-[min(94vw,36rem)] overflow-y-auto"><RelateForm ci={c} onDone={() => setRelating(false)} /></DialogContent>}
          </Dialog>
          <Dialog open={deleting} onOpenChange={setDeleting}>
            {deleting && (
              <DialogContent title={`Delete ${c.name}?`}>
                <p className="mb-5 text-sm text-mute">Its relationships go with it. Tickets linked to it stay, without the link.</p>
                {del.isError && <p role="alert" className="mb-3 text-sm text-red">{(del.error as Error).message}</p>}
                <div className="flex justify-end gap-2"><Button onClick={() => setDeleting(false)}>Keep it</Button><Button variant="danger" onClick={() => del.mutate()} busy={del.isPending}>Delete</Button></div>
              </DialogContent>
            )}
          </Dialog>
        </>
      )}
    </div>
  );
}
