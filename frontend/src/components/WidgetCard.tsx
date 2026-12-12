import { Loading } from "@/components/ui/skeleton";
import { EmptyState } from "@/components/ui/page";
import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ArrowDown, ArrowUp, Pencil, Table2, Search, Trash2, BarChart3 } from "lucide-react";
import { ready } from "@/components/QueryBuilder";
import { Bars, Line, PointsTable, Stat, fillDays } from "@/components/charts";
import { KindTile, Priority, Status } from "@/components/ui/badge";
import { DIMENSIONS, TIME_DIMS, useReport, type Point, type Row, type Widget } from "@/lib/reports";
import { cn } from "@/lib/utils";

export const exploreLink = (w: Pick<Widget, "query">, extra?: { field: string; value: string }) => {
  const q = { ...w.query, mode: "rows", filters: [...w.query.filters, ...(extra ? [{ field: extra.field, op: "in", value: [extra.value] }] : [])] };
  return `/explore?q=${encodeURIComponent(JSON.stringify(q))}`;
};

const DRILL: Record<string, string> = { status: "status", kind: "kind", priority: "priority", team: "team_id", assignee: "assignee_id" };

export function WidgetBody({ w, asTable }: { w: Widget; asTable?: boolean }) {
  const nav = useNavigate();
  const r = useReport(ready(w.query));
  if (r.isPending) return <Loading label={`Loading ${w.title}…`} shape={w.type === "stat" ? "stat" : w.type === "line" ? "line" : w.type === "bar" ? "bars" : "table"} />;
  if (r.isError) return <p className="text-sm text-red">{(r.error as Error).message}</p>;
  const d = r.data;
  const metric = w.query.metric;
  if (d.mode === "rows") {
    if (!d.rows.length) return <EmptyState bare title="No tickets here yet.">Matching tickets show up as soon as there are some.</EmptyState>;
    return <RowsTable rows={d.rows} />;
  }
  let pts: Point[] = d.points;
  if (w.type === "stat") return <Stat value={pts[0]?.value ?? 0} metric={metric} label={w.title} />;
  if (w.query.group_by === "created_day") pts = fillDays(pts, w.query.days ?? 0);
  if (!pts.length) return <EmptyState bare title="Nothing to chart yet.">The chart fills in as tickets arrive.</EmptyState>;
  const first = DIMENSIONS.find((x) => x.id === w.query.group_by)?.label ?? "Group";
  if (asTable) return <PointsTable points={pts} metric={metric} first={first} />;
  if (w.type === "line") return <Line points={pts} metric={metric} />;
  const field = DRILL[w.query.group_by ?? ""];
  return <Bars points={pts} metric={metric} onPick={field && !TIME_DIMS.includes(w.query.group_by ?? "") ? (p) => nav(exploreLink(w, { field, value: p.key })) : undefined} />;
}

export function RowsTable({ rows }: { rows: Row[] }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-sm">
        <tbody>
          {rows.map((t) => (
            <tr key={t.id} className="border-t border-line first:border-0">
              <td className="py-2 pr-2"><KindTile kind={t.kind} /></td>
              <td className="py-2 pr-3"><Link to={`/tickets/${t.number}`} className="font-semibold text-blue hover:underline">{t.number}</Link></td>
              <td className="max-w-[28rem] truncate py-2 pr-3" title={t.title}>{t.title}</td>
              <td className="py-2 pr-3"><Priority p={t.priority} /></td>
              <td className="py-2 pr-3"><Status s={t.status} /></td>
              <td className="hidden py-2 pr-3 text-mute md:table-cell">{t.team || "No team"}</td>
              <td className="hidden py-2 text-mute lg:table-cell">{t.assignee || "Unassigned"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const SPAN = { 1: "md:col-span-1", 2: "md:col-span-2", 3: "md:col-span-3" } as const;

export function WidgetCard({ w, editing, onEdit, onRemove, onMove, index = 0 }: { w: Widget; editing?: boolean; onEdit?: () => void; onRemove?: () => void; onMove?: (d: -1 | 1) => void; index?: number }) {
  const [table, setTable] = useState(false);
  const chart = w.type === "bar" || w.type === "line";
  return (
    <section aria-label={w.title} className={cn("rise-in rounded-xl border border-line bg-white p-4", SPAN[(w.span as 1 | 2 | 3) || 1])} style={{ animationDelay: `${Math.min(index, 10) * 50}ms` }}>
      <header className="mb-3 flex items-center gap-1">
        <h2 className="min-w-0 flex-1 truncate text-sm font-semibold text-mute">{w.title}</h2>
        {chart && !editing && <button onClick={() => setTable((t) => !t)} aria-pressed={table} title={table ? "Show chart" : "Show as table"} aria-label={table ? "Show chart" : "Show as table"} className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper hover:text-ink">{table ? <BarChart3 size={15} aria-hidden /> : <Table2 size={15} aria-hidden />}</button>}
        {!editing && <Link to={exploreLink(w)} title="Open in search" aria-label="Open in search" className="grid h-7 w-7 place-items-center rounded-md text-mute hover:bg-paper hover:text-ink"><Search size={15} aria-hidden /></Link>}
        {editing && (
          <>
            <button onClick={() => onMove?.(-1)} aria-label="Move earlier" className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper"><ArrowUp size={15} aria-hidden /></button>
            <button onClick={() => onMove?.(1)} aria-label="Move later" className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper"><ArrowDown size={15} aria-hidden /></button>
            <button onClick={onEdit} aria-label={`Edit ${w.title}`} className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper hover:text-ink"><Pencil size={15} aria-hidden /></button>
            <button onClick={onRemove} aria-label={`Remove ${w.title}`} className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-red-tint hover:text-red"><Trash2 size={15} aria-hidden /></button>
          </>
        )}
      </header>
      <WidgetBody w={w} asTable={table} />
    </section>
  );
}
