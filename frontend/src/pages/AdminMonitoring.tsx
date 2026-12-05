import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Line, PointsTable } from "@/components/charts";
import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";
import type { Point } from "@/lib/reports";

type Pt = { at: string; requests: number; errors: number; p50_ms: number; p95_ms: number; p99_ms: number };
type Data = { since: string; interval_seconds: number; points: Pt[]; slowest_routes: { route: string; requests: number; errors: number; p95_ms: number }[] };

const hhmm = (s: string) => new Date(s).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
const ms = (v: number) => (v >= 1000 ? `${(v / 1000).toFixed(2)} s` : `${Math.round(v)} ms`);

function Chart({ title, note, points, metric, first, unit }: { title: string; note: string; points: Point[]; metric?: string; first: string; unit: string }) {
  const [table, setTable] = useState(false);
  return (
    <section className="min-w-0 rounded-xl border border-line p-4">
      <div className="mb-1 flex items-center gap-2"><h2 className="font-semibold">{title}</h2><Button size="sm" className="ml-auto" onClick={() => setTable((t) => !t)} aria-pressed={table}>{table ? "Show chart" : "Show table"}</Button></div>
      <p className="mb-3 text-sm text-mute">{note}</p>
      {table ? <div className="max-h-56 overflow-y-auto"><PointsTable points={[...points].reverse()} metric={metric} first="Time" /></div> : <Line points={points} metric={metric} />}
      <p className="mt-1 text-xs text-mute">{unit}</p>
    </section>
  );
}

/** Admin: how this server has performed over the last 24 hours. One replica only; Prometheus is the whole-fleet view. */
export default function AdminMonitoring() {
  const q = useQuery({ queryKey: ["monitoring"], queryFn: () => api<Data>("/api/v1/admin/monitoring"), refetchInterval: 60000 });
  const d = q.data;
  const busy = useMemo(() => (d?.points ?? []).filter((p) => p.requests > 0), [d]);
  const last = busy[busy.length - 1];
  const p95 = useMemo<Point[]>(() => (d?.points ?? []).map((p) => ({ key: p.at, label: hhmm(p.at), value: p.p95_ms })), [d]);
  const reqs = useMemo<Point[]>(() => (d?.points ?? []).map((p) => ({ key: p.at, label: hhmm(p.at), value: p.requests })), [d]);
  const errs = (d?.points ?? []).reduce((n, p) => n + p.errors, 0);
  const total = (d?.points ?? []).reduce((n, p) => n + p.requests, 0);
  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <h1 className="display mb-2 text-2xl font-semibold">Performance</h1>
      <p className="mb-6 max-w-2xl text-mute">How fast this server answers. p95 means 95 of every 100 requests were at least this fast. The view covers this server only and starts when it last restarted; for a whole fleet or longer history, scrape the Prometheus metrics endpoint.</p>
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {d && d.points.length === 0 && <p className="text-sm text-mute">No data yet. The first point appears after a minute of uptime.</p>}
      {d && d.points.length > 0 && (
        <>
          <dl className="mb-6 flex flex-wrap gap-x-10 gap-y-3">
            {[["p50, typical", last ? ms(last.p50_ms) : "–"], ["p95", last ? ms(last.p95_ms) : "–"], ["p99, slowest few", last ? ms(last.p99_ms) : "–"], ["Requests, 24 h", total.toLocaleString()], ["Server errors, 24 h", errs.toLocaleString()]].map(([k, v]) => (
              <div key={k}><dt className="text-sm text-mute">{k}</dt><dd className="display text-2xl font-semibold tabular-nums">{v}</dd></div>
            ))}
          </dl>
          <div className="grid gap-4 lg:grid-cols-2">
            <Chart title="Response time, p95" note="Per minute. Spikes mean a slow minute, not a slow day." points={p95} metric="ms" first="Time" unit="Milliseconds" />
            <Chart title="Requests" note="Per minute, every route." points={reqs} first="Time" unit="Requests" />
          </div>
          <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">Slowest routes</h2>
          {d.slowest_routes.length === 0 ? <p className="text-sm text-mute">No traffic yet.</p> : (
            <div className="overflow-x-auto rounded-xl border border-line">
              <table className="w-full text-left text-sm">
                <thead className="bg-paper text-mute"><tr><th className="px-3 py-2 font-semibold">Route</th><th className="px-3 py-2 text-right font-semibold">p95</th><th className="px-3 py-2 text-right font-semibold">Requests</th><th className="px-3 py-2 text-right font-semibold">Server errors</th></tr></thead>
                <tbody className="divide-y divide-line">
                  {d.slowest_routes.map((r) => <tr key={r.route}><td className="max-w-md truncate px-3 py-2 font-medium">{r.route}</td><td className="px-3 py-2 text-right tabular-nums">{ms(r.p95_ms)}</td><td className="px-3 py-2 text-right tabular-nums">{r.requests.toLocaleString()}</td><td className="px-3 py-2 text-right tabular-nums">{r.errors}</td></tr>)}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </div>
  );
}
