import { useEffect, useMemo, useRef, useState } from "react";
import { EmptyState } from "@/components/ui/page";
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
import { Kind, KindTile, Priority, Status } from "@/components/ui/badge";
import { ready } from "@/components/QueryBuilder";
import { SlaAxis, SlaAxisHead, SlaChip } from "@/components/SlaChip";
import { ViewEditor } from "@/components/ViewEditor";
import { BulkBar } from "@/components/BulkBar";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { TicketPanel } from "@/components/TicketPanel";
import { Select } from "@/components/ui/select";
import { Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { Avatar } from "@/components/AppHeader";

const PAGE = 50;
const label = (id: string) => COLUMNS.find((c) => c.id === id)?.label ?? id;

function Cell({ col, t }: { col: string; t: Row }) {
  switch (col) {
    case "number": return <span className="text-mute">{t.number}</span>;
    case "title": return <span className="block truncate font-medium" title={t.title}>{t.title}</span>;
    case "kind": return <Kind kind={t.kind} />;
    case "priority": return <Priority p={t.priority} />;
    case "status": return <Status s={t.status} />;
    case "team": return <span className="text-mute">{t.team || "No team"}</span>;
    case "assignee": return t.assignee ? <span className="inline-flex items-center gap-1.5"><Avatar name={t.assignee} className="h-5 w-5 text-[9.5px]" />{t.assignee}</span> : <span className="text-mute">Unassigned</span>;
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
  const compact = !!number;
  const [narrow, setNarrow] = useState(() => matchMedia("(max-width: 767px)").matches);
  useEffect(() => { const m = matchMedia("(max-width: 767px)"), on = () => setNarrow(m.matches); m.addEventListener("change", on); return () => m.removeEventListener("change", on); }, []);
  const empty = list.isSuccess && rows.length === 0;
  const total = (() => { const i = BUILT_IN_VIEWS.findIndex((v) => v.id === viewId); return i >= 0 ? countOf(i) : undefined; })();
  // In the split view the list keeps only what you scan by: the ticket, its priority and its clock.
  const shown = compact ? ["title", "priority", "sla"] : columns.filter((c) => !(c === "number" && columns.includes("title")));
  const width: Record<string, string> = { title: "", priority: "w-[92px]", status: "w-[118px]", assignee: "w-[140px]", team: "w-[130px]", sla: "w-[200px]", kind: "w-[110px]", category: "w-[130px]", created: "w-[96px]", updated: "w-[96px]", number: "w-[104px]" };
  const sub = (t: Row) => [t.number, !columns.includes("team") || compact ? t.team : "", compact && t.assignee ? t.assignee : ""].filter(Boolean).join(" · ");

  return (
    <div className="flex h-full min-h-0">
      <section className={cn("flex min-w-0 flex-col bg-white", compact && !narrow ? "w-[min(40rem,46%)] shrink-0 border-r border-line" : "flex-1", compact && narrow && "hidden")}>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 pb-2.5 pt-4">
          <div className={cn("flex min-w-0 items-baseline gap-2.5", compact ? "w-full" : "w-full sm:w-auto sm:flex-1")}>
            <h1 className="shrink-0 truncate text-lg font-bold">{active?.name === "Assigned to me" ? "My queue" : active?.name ?? "View not found"}</h1>
            {active && <span className="min-w-0 truncate text-mute">{total !== undefined ? `${total}` : ""}{!compact && <>{total !== undefined ? " · " : ""}{active.hint}</>}</span>}
          </div>
          <div className={cn("relative min-w-40 flex-1", compact ? "w-full" : "w-full max-w-60 sm:flex-none")}>
            <Search size={14} className="pointer-events-none absolute left-2.5 top-[9px] text-mute" aria-hidden />
            <Input ref={search} aria-label="Search in this view" placeholder="Search in view…  /" name="q" autoComplete="off" spellCheck={false} className="pl-8" value={q} onChange={(e) => setParam("q", e.target.value)} />
          </div>
          {active && canWrite && !compact && (builtIn
            ? <Button size="sm" onClick={() => setEditor({ initial: builtIn.query })}><Copy size={13} aria-hidden />Customise</Button>
            : custom && (custom.mine || isAdmin) && <>
              <Button size="sm" onClick={() => setEditor({ initial: custom.query!, existing: custom })}><Pencil size={13} aria-hidden />Edit view</Button>
              <Button size="sm" variant="ghost" aria-label="Delete view" onClick={() => { if (confirm(`Delete the view “${custom.name}”?`)) del.mutate(custom.id); }}><Trash2 size={13} aria-hidden /></Button>
            </>)}
          {canWrite && !compact && <Button size="sm" variant="ghost" onClick={() => setEditor({ initial: BUILT_IN_VIEWS.find((v) => v.id === "all")!.query })}><Plus size={13} aria-hidden />New view</Button>}
        </div>

        {picked.size > 0 && <BulkBar refs={[...picked]} onClear={() => setPicked(new Set())} onDone={done} />}
        <div className="min-h-0 flex-1 overflow-auto border-t border-line">
          {unknown && <div className="px-4 py-8 text-mute"><p>This view no longer exists or is not shared with you.</p><Button size="sm" className="mt-3" onClick={() => pick(mode === "queue" ? "mine" : "all")}>Back to my queue</Button></div>}
          {list.isPending && active && <Loading shape="rows" label="Loading tickets…" className="px-4 py-1" />}
          {list.isError && <p role="alert" className="px-4 py-3 text-red">{(list.error as Error).message}</p>}
          {empty && (
            <EmptyState bare className="px-4 py-8"
              title={q ? `Nothing in this view matches “${q}”.` : viewId === "mine" ? "Nothing is assigned to you." : "All clear in this view."}
              action={!q && viewId === "mine" ? <Button size="sm" onClick={() => pick("unassigned")}>Pick up an unassigned ticket</Button> : <Button size="sm" onClick={() => pick("all")}>Show all open tickets</Button>}>
              {q ? "Try fewer words, or search every ticket from Search." : viewId === "mine" ? "Tickets you take or are given land here, with their clocks." : "New tickets that fit this view show up here as they arrive."}
            </EmptyState>
          )}

          {rows.length > 0 && narrow && (
            <ul>
              {rows.map((t) => (
                <li key={t.id} className="border-b border-line-soft">
                  <button onClick={() => open(t)} className="flex w-full cursor-pointer flex-col gap-1 px-4 py-3 text-left hover:bg-paper">
                    <span className="flex items-center gap-2"><KindTile kind={t.kind} /><span className="min-w-0 flex-1 truncate font-semibold">{t.title}</span></span>
                    <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-mute"><span>{t.number}</span><Priority p={t.priority} /><SlaChip state={t.sla_state} due={t.sla_due_at} /></span>
                  </button>
                </li>
              ))}
            </ul>
          )}

          {rows.length > 0 && !narrow && (
            <table className={cn("w-full table-fixed text-left", !compact && "min-w-[52rem]")}>
              <thead className="sticky top-0 z-10 bg-white text-xs font-medium text-mute"><tr className="h-8">
                <th className="w-10 border-b border-line pl-4"><Checkbox aria-label="Select all loaded tickets" checked={allOn} onChange={toggleAll} /></th>
                {shown.map((c) => (
                  <th key={c} scope="col" className={cn("border-b border-line px-2 font-medium", width[c])}>
                    {c === "sla" ? <SlaAxisHead /> : c === "title" ? "Ticket" : label(c)}
                  </th>
                ))}
                {!compact && <th className="w-[72px] border-b border-line pr-4"><span className="sr-only">Actions</span></th>}
              </tr></thead>
              <tbody>
                {rows.map((t) => {
                  const on = number === t.number;
                  return (
                    <tr key={t.id} onClick={() => open(t)} aria-selected={on} className={cn("group cursor-pointer border-b border-line-soft", on ? "bg-tint" : "hover:bg-[#fafbfd]")}>
                      <td className="pl-4" onClick={(e) => e.stopPropagation()}><Checkbox aria-label={`Select ${t.number}`} checked={picked.has(t.number)} onChange={() => toggle(t.number)} /></td>
                      {shown.map((c) => (
                        <td key={c} className={cn("px-2", c === "sla" ? "py-0" : "py-1.5", c !== "title" && "whitespace-nowrap")}>
                          {c === "title" ? (
                            <div className="flex min-w-0 items-center gap-2">
                              <KindTile kind={t.kind} />
                              <div className="min-w-0">
                                <button onClick={(e) => { e.stopPropagation(); open(t); }} className="block w-full cursor-pointer truncate text-left font-medium hover:underline">{t.title}</button>
                                <span className="block truncate text-xs text-mute">{sub(t)}</span>
                              </div>
                            </div>
                          ) : c === "sla" ? <SlaAxis state={t.sla_state} due={t.sla_due_at} created={t.created_at} /> : <Cell col={c} t={t} />}
                        </td>
                      ))}
                      {!compact && <td className="pr-4 text-right">{!t.assignee_id && <Button size="sm" variant="outline" disabled={take.isPending} onClick={(e) => { e.stopPropagation(); take.mutate(t); }} aria-label={`Take ${t.number}`} className="opacity-0 focus-visible:opacity-100 group-hover:opacity-100"><Hand size={13} aria-hidden />Take</Button>}</td>}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
          {list.hasNextPage && <div className="px-4 pt-3"><Button size="sm" onClick={() => list.fetchNextPage()} busy={list.isFetchingNextPage}>{list.isFetchingNextPage ? "Loading…" : "Load more"}</Button></div>}
          {rows.length > 0 && <p className="px-4 py-3 text-xs text-mute" aria-live="polite">{rows.length}{list.hasNextPage ? "+" : ""} ticket{rows.length === 1 ? "" : "s"} · J and K move through the list, / searches</p>}
        </div>
      </section>

      {number && <div key={number} className="slide-in min-w-0 flex-1 overflow-y-auto bg-white"><TicketPanel number={number} /></div>}

      {failed && (
        <Dialog open onOpenChange={(o) => !o && setFailed(null)}>
          <DialogContent title="Some tickets were not changed">
            <p className="mb-3 text-mute">They are still selected so you can try something else.</p>
            <ul className="max-h-60 space-y-2 overflow-y-auto">{failed.map((f) => <li key={f.ref}><span className="font-semibold">{f.ref}</span><span className="text-mute">: {f.error}</span></li>)}</ul>
            <div className="mt-4 flex justify-end"><Button onClick={() => setFailed(null)}>Close</Button></div>
          </DialogContent>
        </Dialog>
      )}
      {editor && <ViewEditor initial={editor.initial} existing={editor.existing} onClose={() => setEditor(null)}
        onSaved={(v) => { setEditor(null); qc.invalidateQueries({ queryKey: ["views"] }); toast("View saved"); pick(v.id); }} />}
    </div>
  );
}
