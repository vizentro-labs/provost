import { useEffect, useMemo, useState } from "react";
import { EmptyState } from "@/components/ui/page";
import { Loading } from "@/components/ui/skeleton";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookmarkPlus, LayoutDashboard, Trash2, Bookmark, Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { QueryBuilder, ready, selectCls } from "@/components/QueryBuilder";
import { RowsTable } from "@/components/WidgetCard";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { describeFilter, emptyQuery, uid, useReport, type ReportQuery, type Shared, type Widget } from "@/lib/reports";
import { useDirectory } from "@/lib/directory";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";

const parse = (s: string | null): ReportQuery => {
  try { const q = s ? JSON.parse(s) : null; if (q && Array.isArray(q.filters)) return { ...q, mode: "rows" }; } catch { /* fall through */ }
  return { ...emptyQuery(), mode: "rows", sort: "newest", limit: 50 };
};

export default function Explore() {
  const { can, isAdmin } = useAuth();
  const canWrite = can("reports:write");
  const toast = useToast();
  const qc = useQueryClient();
  const { nameOf } = useDirectory();
  const [sp, setSp] = useSearchParams();
  // The query lives in the URL: the address is the saved search, so it can be bookmarked or sent to a teammate.
  const q = useMemo(() => parse(sp.get("q")), [sp]);
  const setQ = (n: ReportQuery) => setSp({ q: JSON.stringify(n) }, { replace: true });
  const views = useQuery({ queryKey: ["views"], queryFn: () => api<{ data: Shared[] }>("/api/v1/views") });
  const res = useReport({ ...ready(q), mode: "rows", sort: q.sort ?? "newest", limit: 50 });
  const [saving, setSaving] = useState(false);
  const [adding, setAdding] = useState(false);

  const del = useMutation({
    mutationFn: (id: string) => api(`/api/v1/views/${id}`, { method: "DELETE" }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["views"] }); toast("View deleted"); },
  });
  useEffect(() => { document.title = "Search · Provost"; }, []);
  const rows = res.data?.mode === "rows" ? res.data.rows : [];
  const summary = ready(q).filters.map((f) => describeFilter(f, nameOf));

  const csv = () => {
    const esc = (v: string) => `"${v.replace(/"/g, '""')}"`;
    const body = [["Number", "Type", "Status", "Priority", "Title", "Team", "Assignee", "Created"], ...rows.map((r) => [r.number, r.kind, r.status, `P${r.priority}`, r.title, r.team, r.assignee, r.created_at])].map((r) => r.map(esc).join(",")).join("\n");
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([body], { type: "text/csv" })); a.download = "tickets.csv"; a.click();
    URL.revokeObjectURL(a.href);
  };

  return (
    <div className="mx-auto grid max-w-7xl gap-8 px-6 py-6 lg:grid-cols-[15rem_1fr]">
      <aside aria-label="Saved views">
        <h2 className="mb-2 text-sm font-semibold text-mute">Saved views</h2>
        {views.data?.data.length === 0 && <p className="text-sm text-mute">Nothing saved yet. Build a search and choose Save as view.</p>}
        <ul className="space-y-0.5">
          {views.data?.data.map((v) => (
            <li key={v.id} className="group flex items-center">
              <button onClick={() => setQ({ ...v.query!, mode: "rows" })} className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm hover:bg-paper">
                <Bookmark size={14} className="shrink-0 text-navy" aria-hidden /><span className="truncate">{v.name}</span>
                {v.visibility !== "private" && <span className="ml-auto shrink-0 text-xs text-mute">{v.visibility === "team" ? v.team_name : "Everyone"}</span>}
              </button>
              {(v.mine || isAdmin) && <button onClick={() => { if (confirm(`Delete the view “${v.name}”?`)) del.mutate(v.id); }} aria-label={`Delete ${v.name}`} className="grid h-7 w-7 shrink-0 cursor-pointer place-items-center rounded-md text-mute opacity-0 hover:bg-red-tint hover:text-red focus-visible:opacity-100 group-hover:opacity-100"><Trash2 size={14} aria-hidden /></button>}
            </li>
          ))}
        </ul>
      </aside>

      <div className="min-w-0">
        <div className="mb-5 flex flex-wrap items-center gap-2">
          <h1 className="display mr-auto text-lg font-bold">Search tickets</h1>
          <Button onClick={csv} disabled={!rows.length}><Download size={15} aria-hidden />Export CSV</Button>
          {canWrite && <Button onClick={() => setAdding(true)}><LayoutDashboard size={15} aria-hidden />Add to dashboard</Button>}
          {canWrite && <Button variant="primary" onClick={() => setSaving(true)}><BookmarkPlus size={15} aria-hidden />Save as view</Button>}
        </div>
        <div className="mb-5 rounded-lg border border-line p-4">
          <QueryBuilder value={q} onChange={setQ} aggregate={false} />
          <label className="mt-3 flex items-center gap-2 text-sm">Sort
            <Select className={selectCls} value={q.sort ?? "newest"} onChange={(e) => setQ({ ...q, sort: e.target.value })}>
              <option value="newest">Newest first</option><option value="oldest">Oldest first</option><option value="priority">Most urgent first</option><option value="updated">Recently updated</option>
            </Select>
          </label>
        </div>
        <p className={cn("mb-2 text-sm text-mute", res.isPending && "opacity-60")} aria-live="polite">
          {res.isError ? <span className="text-red">{(res.error as Error).message}</span> : res.isPending ? "Searching…" : `${rows.length}${rows.length === 50 ? "+" : ""} ticket${rows.length === 1 ? "" : "s"}${summary.length ? ` where ${summary.join(" and ")}` : ""}. Only tickets you have access to are searched.`}
        </p>
        <div className="rounded-lg border border-line px-4 py-1">
          {rows.length ? <RowsTable rows={rows} /> : res.isPending ? <Loading shape="rows" label="Searching…" /> : <EmptyState bare title="No tickets match.">Remove a condition or widen the dates to see more.</EmptyState>}
        </div>
      </div>

      {saving && <SaveView q={ready(q)} onClose={() => setSaving(false)} onSaved={() => { setSaving(false); qc.invalidateQueries({ queryKey: ["views"] }); toast("View saved"); }} />}
      {adding && <AddToDashboard q={ready(q)} onClose={() => setAdding(false)} onDone={(n) => { setAdding(false); qc.invalidateQueries({ queryKey: ["dashboards"] }); toast(`Added to ${n}`); }} />}
    </div>
  );
}

function SaveView({ q, onClose, onSaved }: { q: ReportQuery; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState("");
  const [vis, setVis] = useState("private");
  const [team, setTeam] = useState("");
  const { teams } = useDirectory();
  const { isAdmin } = useAuth();
  const m = useMutation({ mutationFn: () => api("/api/v1/views", { method: "POST", body: { name: name.trim(), query: q, visibility: vis, team_id: vis === "team" ? team : null } }), onSuccess: onSaved });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title="Save as view">
        <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="space-y-4">
          <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Unassigned network incidents" /></label>
          <label className="block text-sm font-semibold">Who can use it
            <Select className={`${selectCls} mt-1 block font-normal`} value={vis} onChange={(e) => setVis(e.target.value)}>
              <option value="private">Only me</option><option value="team">A team</option>{isAdmin && <option value="workspace">Everyone on staff</option>}
            </Select>
          </label>
          {vis === "team" && <Select searchable className={selectCls} value={team} onChange={(e) => setTeam(e.target.value)} aria-label="Team"><option value="">Choose a team…</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>}
          {m.isError && <p className="text-sm text-red">{(m.error as Error).message}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!name.trim() || (vis === "team" && !team)} busy={m.isPending}>Save view</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// Adds the current search as a table widget on one of your own dashboards.
function AddToDashboard({ q, onClose, onDone }: { q: ReportQuery; onClose: () => void; onDone: (name: string) => void }) {
  const list = useQuery({ queryKey: ["dashboards"], queryFn: () => api<{ data: Shared[] }>("/api/v1/dashboards") });
  const mine = (list.data?.data ?? []).filter((d) => d.mine);
  const [id, setId] = useState("");
  const [title, setTitle] = useState("");
  const target = mine.find((d) => d.id === id) ?? mine[0];
  const m = useMutation({
    mutationFn: () => {
      const w: Widget = { id: uid(), type: "table", title: title.trim(), span: 3, query: { ...q, mode: "rows", limit: 10, sort: q.sort ?? "newest" } };
      return api(`/api/v1/dashboards/${target!.id}`, { method: "PATCH", body: { widgets: [...(target!.widgets ?? []), w] } });
    },
    onSuccess: () => onDone(target!.name),
  });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title="Add to dashboard">
        {mine.length === 0 ? <p className="text-sm text-mute">You have no dashboards yet. Create one from the Home page, then come back.</p> : (
          <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="space-y-4">
            <label className="block text-sm font-semibold">Dashboard<Select searchable className={`${selectCls} mt-1 block w-full font-normal`} value={target?.id} onChange={(e) => setId(e.target.value)}>{mine.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}</Select></label>
            <label className="block text-sm font-semibold">Widget title<Input autoFocus className="mt-1 font-normal" value={title} onChange={(e) => setTitle(e.target.value)} /></label>
            {m.isError && <p className="text-sm text-red">{(m.error as Error).message}</p>}
            <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!title.trim()} busy={m.isPending}>Add</Button></div>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
