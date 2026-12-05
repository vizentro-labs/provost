import { useEffect, useMemo, useRef, useState } from "react";
import { useInfiniteQuery, useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Copy, Hand, Pencil, Plus, Search, SquarePen, Trash2 } from "lucide-react";
import { useToast } from "@/components/Toast";
import { api, type Ticket } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { BUILT_IN_VIEWS, DEFAULT_COLUMNS, COLUMNS } from "@/lib/queue";
import { OPEN, runReport, type ReportQuery, type ReportResult, type Row, type Shared } from "@/lib/reports";
import { ago, cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { KindTile, Priority, Status } from "@/components/ui/badge";
import { ready } from "@/components/QueryBuilder";
import { SlaChip } from "@/components/SlaChip";
import { ViewEditor } from "@/components/ViewEditor";
import { BulkBar } from "@/components/BulkBar";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { TicketPanel } from "@/components/TicketPanel";
import { Select } from "@/components/ui/select";
import { Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";

const PAGE = 50;
const label = (id: string) => COLUMNS.find((c) => c.id === id)?.label ?? id;

function Cell({ col, t }: { col: string; t: Row }) {
  switch (col) {
    case "number": return <span className="font-medium text-ink">{t.number}</span>;
    case "title": return <span className="block truncate font-semibold" title={t.title}>{t.title}</span>;
    case "kind": return <span className="inline-flex items-center gap-1.5"><KindTile kind={t.kind} className="h-6 w-6" /><span className="capitalize">{t.kind}</span></span>;
    case "priority": return <Priority p={t.priority} />;
    case "status": return <Status s={t.status} />;
    case "team": return <span className="text-mute">{t.team || "No team"}</span>;
    case "assignee": return t.assignee ? <span>{t.assignee}</span> : <span className="text-mute">Unassigned</span>;
    case "sla": return <SlaChip state={t.sla_state} due={t.sla_due_at} />;
    case "category": return <span className="text-mute">{t.category || "None"}</span>;
    case "created": return <span className="text-mute">{ago(t.created_at)}</span>;
    case "updated": return <span className="text-mute">{ago(t.updated_at)}</span>;
    default: return null;
  }
}

export default function Queue({ mode }: { mode: "queue" | "all" }) {
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const { me, isAdmin, can } = useAuth();
  const { number } = useParams();
  const base = mode === "queue" ? "queue" : "tickets";
  const [sp, setSp] = useSearchParams();
  const viewId = sp.get("view") ?? (mode === "queue" ? "mine" : "all");
  const q = sp.get("q") ?? "";
  const [editor, setEditor] = useState<null | { initial: ReportQuery; existing?: Shared }>(null);
  const search = useRef<HTMLInputElement>(null);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [failed, setFailed] = useState<{ ref: string; error?: string }[] | null>(null);
  const canWrite = can("reports:write");

  const views = useQuery({ queryKey: ["views"], queryFn: () => api<{ data: Shared[] }>("/api/v1/views"), retry: false });
  const saved = views.data?.data ?? [];
  // Every team someone belongs to gets a queue of its open work, so a team view needs no setup.
  const myTeams = me?.teams ?? [];
  const teamViews = myTeams.map((t) => ({ id: `team-${t.id}`, label: t.name, hint: `Open tickets for ${t.name}`, query: { ...BUILT_IN_VIEWS[0]!.query, filters: [OPEN, { field: "team_id", op: "in", value: [t.id] }], sort: "urgent" } as ReportQuery }));
  const builtIn = [...BUILT_IN_VIEWS, ...teamViews].find((v) => v.id === viewId);
  const custom = saved.find((v) => v.id === viewId);
  const active = builtIn ? { name: builtIn.label, hint: builtIn.hint, query: builtIn.query } : custom ? { name: custom.name, hint: custom.visibility === "private" ? "Your view" : custom.visibility === "team" ? `Shared with ${custom.team_name}` : "Shared with everyone", query: custom.query! } : null;
  const unknown = !active && (views.isSuccess || views.isError);

  // A search box narrows whatever view is open by title, without changing the view itself.
  const query: ReportQuery = useMemo(() => {
    const b = active?.query ?? BUILT_IN_VIEWS[0]!.query;
    const r = ready(b);
    return { ...r, mode: "rows", limit: PAGE, filters: q ? [...r.filters, { field: "title", op: "contains", value: q }] : r.filters };
  }, [active, q]);
  const columns = active?.query.columns?.length ? active.query.columns : DEFAULT_COLUMNS;

  const list = useInfiniteQuery({
    queryKey: ["queue", query],
    enabled: !!active,
    initialPageParam: 0,
    queryFn: ({ pageParam }) => runReport({ ...query, offset: pageParam }),
    getNextPageParam: (last: ReportResult, all) => (last.mode === "rows" && last.rows.length === PAGE ? all.length * PAGE : undefined),
    refetchInterval: 60_000,
  });
  const rows = list.data?.pages.flatMap((p) => (p.mode === "rows" ? p.rows : [])) ?? [];

  // Counts beside the fixed views: one small aggregate each, cached for a minute.
  const counts = useQueries({
    queries: BUILT_IN_VIEWS.map((v) => ({
      queryKey: ["queue-count", v.id], staleTime: 60_000, retry: false, refetchInterval: 60_000,
      queryFn: () => runReport({ ...ready(v.query), mode: "aggregate", group_by: "", metric: "count" }),
    })),
  });
  const countOf = (i: number) => { const d = counts[i]?.data; return d?.mode === "aggregate" ? d.points[0]?.value : undefined; };

  const setParam = (k: string, v: string) => setSp((p) => { const n = new URLSearchParams(p); if (v) n.set(k, v); else n.delete(k); return n; }, { replace: true });
  const pick = (id: string) => { setPicked(new Set()); setSp((p) => { const n = new URLSearchParams(p); n.set("view", id); n.delete("q"); return n; }, { replace: true }); };
  const open = (t: Row) => nav({ pathname: `/${base}/${t.number}`, search: location.search });

  const take = useMutation({
    mutationFn: async (t: Row) => { const cur = await api<Ticket>(`/api/v1/tickets/${t.number}`); return api(`/api/v1/tickets/${t.number}`, { method: "PATCH", body: { assignee_id: me?.user?.id }, headers: { "If-Match": `"${cur.version}"` } }); },
    onSuccess: (_d, t) => { toast(`Took ${t.number}`); qc.invalidateQueries({ queryKey: ["queue"] }); qc.invalidateQueries({ queryKey: ["queue-count"] }); qc.invalidateQueries({ queryKey: ["ticket", t.number] }); },
    onError: (e) => toast((e as Error).message),
  });
  const del = useMutation({
    mutationFn: (id: string) => api(`/api/v1/views/${id}`, { method: "DELETE" }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["views"] }); toast("View deleted"); pick(mode === "queue" ? "mine" : "all"); },
  });

  // J and K move through the list, / jumps to search, N starts a new view.
  useEffect(() => {
    const f = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement).tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.metaKey || e.ctrlKey || e.altKey) return;
      if ((e.target as HTMLElement).closest("[role=dialog]")) return;
      if (e.key === "/") { e.preventDefault(); search.current?.focus(); }
      if ((e.key === "j" || e.key === "k") && rows.length) {
        const i = rows.findIndex((r) => r.number === number);
        open(rows[e.key === "j" ? Math.min(rows.length - 1, i + 1) : Math.max(0, i < 0 ? 0 : i - 1)]!);
      }
    };
    window.addEventListener("keydown", f);
    return () => window.removeEventListener("keydown", f);
  });

  const toggle = (n: string) => setPicked((s) => { const x = new Set(s); if (x.has(n)) x.delete(n); else x.add(n); return x; });
  const allOn = rows.length > 0 && rows.every((r) => picked.has(r.number));
  const toggleAll = () => setPicked(allOn ? new Set() : new Set(rows.map((r) => r.number)));
  const done = (r: { succeeded: number; failed: number; data: { ref: string; ok: boolean; error?: string }[] }) => {
    qc.invalidateQueries({ queryKey: ["queue"] }); qc.invalidateQueries({ queryKey: ["queue-count"] }); qc.invalidateQueries({ queryKey: ["ticket"] });
    toast(`Updated ${r.succeeded} ticket${r.succeeded === 1 ? "" : "s"}${r.failed ? `, ${r.failed} could not be changed` : ""}`);
    if (r.failed) { setFailed(r.data.filter((x) => !x.ok)); setPicked(new Set(r.data.filter((x) => !x.ok).map((x) => x.ref))); } else setPicked(new Set());
  };
  const mine = saved.filter((v) => v.mine), shared = saved.filter((v) => !v.mine);
  const ViewButton = ({ id, name, count, hint }: { id: string; name: string; count?: number; hint?: string }) => (
    <button onClick={() => pick(id)} aria-current={viewId === id && !q} title={hint}
      className={cn("flex w-full cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm", viewId === id ? "bg-tint font-semibold text-navy" : "text-ink hover:bg-paper")}>
      <span className="min-w-0 flex-1 truncate">{name}</span>
      {count !== undefined && <span className={cn("rounded-full px-1.5 text-xs", viewId === id ? "bg-white text-navy" : "bg-paper text-mute")}>{count}</span>}
    </button>
  );
  const compact = !!number;
  const [narrow, setNarrow] = useState(() => matchMedia("(max-width: 767px)").matches);
  useEffect(() => { const m = matchMedia("(max-width: 767px)"), on = () => setNarrow(m.matches); m.addEventListener("change", on); return () => m.removeEventListener("change", on); }, []);
  const empty = list.isSuccess && rows.length === 0;

  return (
    <div className="flex h-full min-h-0">
      <aside aria-label="Views" className="hidden w-56 shrink-0 flex-col gap-4 overflow-y-auto border-r border-line px-3 py-5 md:flex">
        <nav aria-label="Standard views"><h2 className="mb-1 px-2.5 text-xs font-semibold uppercase tracking-wide text-mute">Views</h2>
          {BUILT_IN_VIEWS.map((v, i) => <ViewButton key={v.id} id={v.id} name={v.label} count={countOf(i)} hint={v.hint} />)}
        </nav>
        {teamViews.length > 0 && <nav aria-label="Team queues"><h2 className="mb-1 px-2.5 text-xs font-semibold uppercase tracking-wide text-mute">Teams</h2>
          {teamViews.map((v) => <ViewButton key={v.id} id={v.id} name={v.label} hint={v.hint} />)}</nav>}
        {shared.length > 0 && <nav aria-label="Shared views"><h2 className="mb-1 px-2.5 text-xs font-semibold uppercase tracking-wide text-mute">Shared</h2>
          {shared.map((v) => <ViewButton key={v.id} id={v.id} name={v.name} hint={v.visibility === "team" ? v.team_name ?? "" : "Everyone"} />)}</nav>}
        {mine.length > 0 && <nav aria-label="My views"><h2 className="mb-1 px-2.5 text-xs font-semibold uppercase tracking-wide text-mute">My views</h2>
          {mine.map((v) => <ViewButton key={v.id} id={v.id} name={v.name} />)}</nav>}
        {canWrite && <Button size="sm" onClick={() => setEditor({ initial: BUILT_IN_VIEWS.find((v) => v.id === "all")!.query })}><Plus size={14} aria-hidden />New view</Button>}
        <Button size="sm" variant="primary" onClick={() => nav("/new-ticket")}><SquarePen size={14} aria-hidden />New ticket</Button>
      </aside>

      <section className={cn("flex min-w-0 flex-col", compact ? "w-[min(32rem,44%)] shrink-0 border-r border-line" : "flex-1")}>
        <div className="flex flex-col gap-2 px-5 pb-3 pt-5">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <div className="min-w-0 flex-1">
              <h1 className="truncate text-2xl font-semibold">{active?.name ?? "View not found"}</h1>
              {active && <p className="truncate text-sm text-mute">{active.hint}</p>}
            </div>
            <div className="relative w-full min-w-40 max-w-56 flex-1 sm:flex-none">
              <Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden />
              <Input ref={search} aria-label="Search in this view" placeholder="Search in view…" name="q" autoComplete="off" spellCheck={false} className="pl-9" value={q} onChange={(e) => setParam("q", e.target.value)} />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2 md:hidden">
            <label className="text-sm font-semibold">View
              <Select className="ml-2 h-9 rounded-lg border border-line bg-white px-2 text-sm font-normal" value={viewId} onChange={(e) => pick(e.target.value)}>
                {[...BUILT_IN_VIEWS, ...teamViews].map((v) => <option key={v.id} value={v.id}>{v.label}</option>)}{saved.map((v) => <option key={v.id} value={v.id}>{v.name}</option>)}
              </Select></label>
          </div>
          {active && (
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="primary" className="md:hidden" onClick={() => nav("/new-ticket")}><SquarePen size={14} aria-hidden />New ticket</Button>
              {!canWrite ? null : builtIn
                ? <Button size="sm" onClick={() => setEditor({ initial: builtIn.query })}><Copy size={14} aria-hidden />Customise a copy</Button>
                : custom && (custom.mine || isAdmin) && <>
                  <Button size="sm" onClick={() => setEditor({ initial: custom.query!, existing: custom })}><Pencil size={14} aria-hidden />Edit view</Button>
                  <Button size="sm" onClick={() => { if (confirm(`Delete the view “${custom.name}”?`)) del.mutate(custom.id); }}><Trash2 size={14} aria-hidden />Delete</Button>
                </>}
            </div>
          )}
        </div>

        {picked.size > 0 && <BulkBar refs={[...picked]} onClear={() => setPicked(new Set())} onDone={done} />}
        <div className="min-h-0 flex-1 overflow-auto pb-4">
          {unknown && <div className="px-5 py-8 text-mute"><p>This view no longer exists or is not shared with you.</p><Button size="sm" className="mt-3" onClick={() => pick(mode === "queue" ? "mine" : "all")}>Back to my queue</Button></div>}
          {list.isPending && active && <Loading shape="list" label="Loading tickets…" className="px-5 py-3" />}
          {list.isError && <p role="alert" className="px-5 py-3 text-red">{(list.error as Error).message}</p>}
          {empty && (
            <div className="flex flex-col items-start gap-3 px-5 py-8 text-mute">
              <span>{q ? `Nothing in this view matches “${q}”.` : viewId === "mine" ? "Nothing is assigned to you." : "No tickets in this view."}</span>
              {!q && viewId === "mine" ? <Button size="sm" onClick={() => pick("unassigned")}>Pick up an unassigned ticket</Button> : <Button size="sm" onClick={() => pick("all")}>Show all open tickets</Button>}
            </div>
          )}

          {rows.length > 0 && (compact || narrow) && (
            <ul>
              {rows.map((t) => (
                <li key={t.id} className="group relative">
                  <Checkbox aria-label={`Select ${t.number}`} checked={picked.has(t.number)} onChange={() => toggle(t.number)} className="absolute left-3 top-4 z-10 h-4 w-4 cursor-pointer" />
                  <button onClick={() => open(t)} aria-current={number === t.number}
                    className={cn("flex w-full cursor-pointer items-start gap-3 py-3 pl-11 pr-5 text-left transition-colors hover:bg-paper", number === t.number && "bg-tint hover:bg-tint")}>
                    <KindTile kind={t.kind} className={number === t.number ? "bg-white" : ""} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-semibold">{t.title}</span>
                      <span className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
                        {columns.filter((c) => c !== "title" && c !== "kind").map((c) => <Cell key={c} col={c} t={t} />)}
                      </span>
                    </span>
                  </button>
                  {!t.assignee_id && <Button size="sm" variant="outline" disabled={take.isPending} onClick={() => take.mutate(t)} aria-label={`Take ${t.number}`} className="absolute right-3 top-3 opacity-0 transition-opacity focus-visible:opacity-100 group-hover:opacity-100"><Hand size={14} aria-hidden />Take</Button>}
                </li>
              ))}
            </ul>
          )}

          {rows.length > 0 && !compact && !narrow && (
            <table className="w-full min-w-[40rem] text-left text-sm">
              <thead className="sticky top-0 z-10 bg-white text-xs font-semibold uppercase tracking-wide text-mute"><tr>
                <th className="w-12 border-b border-line py-2 pl-5 pr-3"><Checkbox aria-label="Select all loaded tickets" checked={allOn} onChange={toggleAll} className="h-4 w-4 cursor-pointer" /></th>
                <th className="w-9 border-b border-line py-2"><span className="sr-only">Type</span></th>
                {columns.map((c) => <th key={c} scope="col" className="border-b border-line px-3 py-2">{label(c)}</th>)}
                <th className="w-20 border-b border-line py-2 pr-5"><span className="sr-only">Actions</span></th>
              </tr></thead>
              <tbody>
                {rows.map((t) => (
                  <tr key={t.id} onClick={() => open(t)} className="group cursor-pointer border-b border-line/70 hover:bg-paper">
                    <td className="py-2.5 pl-5 pr-3" onClick={(e) => e.stopPropagation()}><Checkbox aria-label={`Select ${t.number}`} checked={picked.has(t.number)} onChange={() => toggle(t.number)} className="h-4 w-4 cursor-pointer" /></td>
                    <td className="py-2.5"><KindTile kind={t.kind} className="h-6 w-6" /></td>
                    {columns.map((c) => (
                      <td key={c} className={cn("px-3 py-2.5", c === "title" ? "max-w-[20rem]" : "whitespace-nowrap")}>
                        {c === "number" ? <button onClick={(e) => { e.stopPropagation(); open(t); }} className="cursor-pointer font-medium text-blue hover:underline">{t.number}</button> : <Cell col={c} t={t} />}
                      </td>
                    ))}
                    <td className="py-2.5 pr-5 text-right">{!t.assignee_id && <Button size="sm" variant="outline" disabled={take.isPending} onClick={(e) => { e.stopPropagation(); take.mutate(t); }} aria-label={`Take ${t.number}`} className="opacity-0 focus-visible:opacity-100 group-hover:opacity-100"><Hand size={14} aria-hidden />Take</Button>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {list.hasNextPage && <div className="px-5 pt-3"><Button size="sm" onClick={() => list.fetchNextPage()} busy={list.isFetchingNextPage}>{list.isFetchingNextPage ? "Loading…" : "Load more"}</Button></div>}
          {rows.length > 0 && <p className="px-5 pt-3 text-xs text-mute" aria-live="polite">{rows.length}{list.hasNextPage ? "+" : ""} ticket{rows.length === 1 ? "" : "s"} · J and K move through the list, / searches</p>}
        </div>
      </section>

      {number && <div key={number} className="slide-in min-w-0 flex-1 overflow-y-auto"><TicketPanel number={number} /></div>}

      {failed && (
        <Dialog open onOpenChange={(o) => !o && setFailed(null)}>
          <DialogContent title="Some tickets were not changed">
            <p className="mb-3 text-sm text-mute">They are still selected so you can try something else.</p>
            <ul className="max-h-60 space-y-2 overflow-y-auto text-sm">{failed.map((f) => <li key={f.ref}><span className="font-semibold">{f.ref}</span><span className="text-mute">: {f.error}</span></li>)}</ul>
            <div className="mt-4 flex justify-end"><Button onClick={() => setFailed(null)}>Close</Button></div>
          </DialogContent>
        </Dialog>
      )}
      {editor && <ViewEditor initial={editor.initial} existing={editor.existing} onClose={() => setEditor(null)}
        onSaved={(v) => { setEditor(null); qc.invalidateQueries({ queryKey: ["views"] }); toast("View saved"); pick(v.id); }} />}
    </div>
  );
}
