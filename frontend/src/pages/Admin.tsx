import { useMemo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { BarChart3, CircleCheck, Table2, TriangleAlert, OctagonAlert } from "lucide-react";
import { Bars, Line, PointsTable, Stat } from "@/components/charts";
import { WidgetCard } from "@/components/WidgetCard";
import { Button } from "@/components/ui/button";
import { EmptyState, Loading } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";
import { SetupChecklist } from "@/components/SetupChecklist";
import { api } from "@/lib/api";
import { OPEN, type Point, type Widget } from "@/lib/reports";
import { settingsPath } from "@/lib/settings";
import { ago, cn, when } from "@/lib/utils";

type Overview = {
  server: { started_at: string; uptime_seconds: number; database_ms: number; mcp_enabled: boolean };
  queue: { queued: number; running: number; dead: number; oldest_waiting_seconds: number | null; events_waiting: number; webhooks: number };
  people: { humans: number; ai_agents: number; service_accounts: number; deactivated: number; active_tokens: number; by_role: { role: string; count: number }[] };
  teams: { id: string; name: string; members: number; open_tickets: number; default: boolean }[];
  tickets: { open: number; created_24h: number; resolved_7d: number; without_team: number; audit_events_24h: number };
};
type Pt = { at: string; requests: number; errors: number; p50_ms: number; p95_ms: number; p99_ms: number };
type Monitoring = { since: string; interval_seconds: number; points: Pt[]; slowest_routes: { route: string; requests: number; errors: number; p95_ms: number }[] };

const uptime = (s: number) => (s >= 86400 ? `${Math.floor(s / 86400)}d ${Math.floor((s % 86400) / 3600)}h` : s >= 3600 ? `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m` : `${Math.floor(s / 60)}m`);
const ms = (v: number) => (v >= 1000 ? `${(v / 1000).toFixed(2)} s` : `${Math.round(v)} ms`);
const hhmm = (s: string) => new Date(s).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

// The ticket charts are ordinary dashboard widgets, so they open in search and switch to a table like any other.
const OPENED: Widget = { id: "adm-opened", type: "line", title: "Tickets opened per day, last 30 days", span: 2, query: { filters: [], group_by: "created_day", days: 30, metric: "count" } };
const BY_TEAM: Widget = { id: "adm-team", type: "bar", title: "Open by team", span: 1, query: { filters: [OPEN], group_by: "team", metric: "count" } };

type Tone = "ok" | "warn" | "bad";
// State is always an icon and a word, never colour alone.
function Status({ tone, children }: { tone: Tone; children: ReactNode }) {
  const I = tone === "ok" ? CircleCheck : tone === "warn" ? TriangleAlert : OctagonAlert;
  return <span className={cn("inline-flex items-center gap-1.5 text-[12.5px] font-medium", tone === "ok" ? "text-green" : tone === "warn" ? "text-amber" : "text-red")}><I size={13} aria-hidden />{children}</span>;
}

/** A white panel with a title, like a dashboard widget. */
function Panel({ title, action, className, index = 0, children }: { title: ReactNode; action?: ReactNode; className?: string; index?: number; children: ReactNode }) {
  return (
    <section className={cn("rise-in min-w-0 rounded-xl border border-line bg-white p-4", className)} style={{ animationDelay: `${index * 50}ms` }}>
      <header className="mb-3 flex min-h-7 items-center gap-1"><h2 className="min-w-0 flex-1 truncate text-sm font-semibold text-mute">{title}</h2>{action}</header>
      {children}
    </section>
  );
}

/** A tiny trend line under a number: the shape of the last 24 hours, no axes. */
function Spark({ values, tone = "blue" }: { values: number[]; tone?: "blue" | "red" }) {
  if (values.length < 2 || values.every((v) => v === 0)) return <div className="h-8" />;
  const max = Math.max(...values), w = 100, h = 28;
  const pts = values.map((v, i) => `${(i / (values.length - 1)) * w},${h - (max ? (v / max) * (h - 3) : 0) - 1.5}`).join(" ");
  const stroke = tone === "red" ? "var(--color-red)" : "var(--color-blue)";
  return (
    <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" aria-hidden className="h-8 w-full">
      <polygon points={`0,${h} ${pts} ${w},${h}`} fill={tone === "red" ? "var(--color-red-tint)" : "var(--color-tint)"} className="fade-in" />
      <polyline points={pts} fill="none" stroke={stroke} strokeWidth="1.5" vectorEffect="non-scaling-stroke" pathLength={1} className="draw" />
    </svg>
  );
}

/** One headline number with its status and the last 24 hours as a sparkline. */
function Kpi({ label, value, shown, status, spark, index }: { label: string; value: number; shown?: string; status: ReactNode; spark?: ReactNode; index: number }) {
  return (
    <Panel title={label} index={index}>
      {shown ? <p className="display text-xl font-bold leading-none text-ink">{shown}</p> : <Stat value={value} label={label} />}
      <div className="mt-2">{status}</div>
      <div className="mt-3">{spark ?? <div className="h-8" />}</div>
    </Panel>
  );
}

/** Buckets a per-minute series into `n` sums (or maxima), so a sparkline shows a day as a few dozen points. */
function bucket(values: number[], n: number, how: "sum" | "max" = "sum") {
  if (values.length <= n) return values;
  const size = values.length / n;
  return Array.from({ length: n }, (_, i) => {
    const part = values.slice(Math.floor(i * size), Math.floor((i + 1) * size));
    return how === "max" ? Math.max(0, ...part) : part.reduce((a, b) => a + b, 0);
  });
}

function ResponseTime({ m, index }: { m: Monitoring; index: number }) {
  const [table, setTable] = useState(false);
  const points = useMemo<Point[]>(() => m.points.map((p) => ({ key: p.at, label: hhmm(p.at), value: p.p95_ms })), [m]);
  return (
    <Panel title="Response time, p95 per minute" className="lg:col-span-2" index={index}
      action={<button onClick={() => setTable((t) => !t)} aria-pressed={table} aria-label={table ? "Show chart" : "Show as table"} title={table ? "Show chart" : "Show as table"} className="grid h-7 w-7 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper hover:text-ink">{table ? <BarChart3 size={15} aria-hidden /> : <Table2 size={15} aria-hidden />}</button>}>
      {!m.points.some((p) => p.requests > 0)
        ? <EmptyState bare title="No traffic yet.">The chart fills in as this server answers requests.</EmptyState>
        : table ? <div className="max-h-56 overflow-y-auto"><PointsTable points={[...points].reverse()} first="Time" /></div> : <Line points={points} />}
      <p className="mt-1 text-xs text-mute">Milliseconds. This server only, since it started. <Link to={settingsPath("observability", "performance")} className="font-medium text-blue hover:underline">Performance</Link></p>
    </Panel>
  );
}

function Health({ d, index }: { d: Overview; index: number }) {
  const q = d.queue, lag = q.oldest_waiting_seconds ?? 0;
  const rows: { name: string; value: string; tone: Tone; word: string }[] = [
    { name: "Database", value: `${d.server.database_ms.toFixed(1)} ms`, tone: d.server.database_ms < 100 ? "ok" : "warn", word: d.server.database_ms < 100 ? "Responding" : "Slow" },
    { name: "Background jobs", value: `${q.queued + q.running} waiting`, tone: q.dead ? "bad" : lag > 120 ? "warn" : "ok", word: q.dead ? `${q.dead} failed` : lag > 120 ? `${Math.round(lag / 60)} min behind` : "Keeping up" },
    { name: "Webhooks", value: `${q.webhooks} active`, tone: q.events_waiting > 100 ? "warn" : "ok", word: q.events_waiting > 100 ? `${q.events_waiting} queued` : "Delivering" },
    { name: "AI tools (MCP)", value: d.server.mcp_enabled ? "On" : "Off", tone: "ok", word: d.server.mcp_enabled ? "Serving" : "Not in use" },
  ];
  return (
    <Panel title="System health" index={index}>
      <ul className="divide-y divide-line-soft">
        {rows.map((r) => (
          <li key={r.name} className="flex items-center gap-3 py-2.5 first:pt-0">
            <span className="min-w-0 flex-1"><span className="block font-medium text-ink">{r.name}</span><span className="block text-[12.5px] tabular-nums text-mute">{r.value}</span></span>
            <Status tone={r.tone}>{r.word}</Status>
          </li>
        ))}
      </ul>
    </Panel>
  );
}

function Access({ d, index }: { d: Overview; index: number }) {
  const facts = [["People", d.people.humans], ["AI agents", d.people.ai_agents], ["API tokens", d.people.active_tokens]] as const;
  return (
    <Panel title="People and access" index={index} action={<Link to={settingsPath("security", "people")} className="text-[12.5px] font-medium text-blue hover:underline">Manage</Link>}>
      <dl className="mb-4 grid grid-cols-3 gap-2">
        {facts.map(([k, v]) => <div key={k}><dt className="text-[12px] text-mute">{k}</dt><dd className="display text-lg font-bold tabular-nums text-ink">{v}</dd></div>)}
      </dl>
      {d.people.by_role.length ? <Bars points={d.people.by_role.map((r) => ({ key: r.role, label: r.role, value: r.count }))} /> : <p className="text-mute">No one yet.</p>}
      {d.people.deactivated > 0 && <p className="mt-2 text-[12.5px] text-mute">{d.people.deactivated} deactivated, not counted.</p>}
    </Panel>
  );
}

function SlowRoutes({ m, index }: { m: Monitoring; index: number }) {
  const rows = m.slowest_routes.slice(0, 6);
  return (
    <Panel title="Slowest routes" className="lg:col-span-2" index={index}>
      {rows.length === 0 ? <EmptyState bare title="No traffic yet.">Routes are ranked once requests come in.</EmptyState> : (
        <Table>
          <thead><tr><Th>Route</Th><Th className="text-right">Requests</Th><Th className="text-right">Errors</Th><Th className="text-right">p95</Th></tr></thead>
          <tbody>{rows.map((r) => (
            <tr key={r.route}><Td className="w-full max-w-[26rem] truncate font-mono text-[12.5px]" title={r.route}>{r.route}</Td><Td className="text-right tabular-nums">{r.requests.toLocaleString()}</Td><Td className={cn("text-right tabular-nums", r.errors > 0 && "text-red")}>{r.errors}</Td><Td className="text-right tabular-nums">{ms(r.p95_ms)}</Td></tr>
          ))}</tbody>
        </Table>
      )}
    </Panel>
  );
}

function Activity({ d, index }: { d: Overview; index: number }) {
  const audit = useQuery({ queryKey: ["audit-recent"], queryFn: () => api<{ data: { id?: string; action: string; entity_type: string; created_at: string }[] }>("/api/v1/audit?limit=8"), retry: false });
  const list = audit.data?.data ?? [];
  return (
    <Panel title={<>Recent activity <span className="font-normal">· {d.tickets.audit_events_24h} in 24 h</span></>} index={index}
      action={<Link to={settingsPath("security", "audit")} className="text-[12.5px] font-medium text-blue hover:underline">Audit log</Link>}>
      {audit.isError ? <p className="text-mute">Activity is not available.</p> : list.length === 0 ? <p className="text-mute">Nothing yet.</p> : (
        <ol className="relative">
          <span aria-hidden className="absolute bottom-2 left-[3px] top-2 w-px bg-line" />
          {list.map((a, i) => (
            <li key={a.id ?? i} className="relative flex items-center gap-3 py-1.5">
              <span aria-hidden className="h-[7px] w-[7px] shrink-0 rounded-full bg-blue ring-2 ring-white" />
              <span className="min-w-0 flex-1 truncate"><span className="font-medium text-ink">{a.action}</span> <span className="text-mute">{a.entity_type}</span></span>
              <span className="shrink-0 text-[12px] text-mute" title={when(a.created_at)}>{ago(a.created_at)}</span>
            </li>
          ))}
        </ol>
      )}
    </Panel>
  );
}

/** Admin overview: is the platform healthy, how is it performing, and what is it carrying. Refreshes every 30 seconds. */
export default function Admin() {
  const o = useQuery({ queryKey: ["admin-overview"], queryFn: () => api<Overview>("/api/v1/admin/overview"), refetchInterval: 30_000 });
  const mon = useQuery({ queryKey: ["monitoring"], queryFn: () => api<Monitoring>("/api/v1/admin/monitoring"), refetchInterval: 60_000, retry: false });
  if (o.isPending) return <div className="mx-auto max-w-7xl px-6 py-6"><Loading shape="dashboard" /></div>;
  if (o.isError) return <p className="p-6 text-red">{(o.error as Error).message}</p>;
  const d = o.data, m = mon.data;
  const pts = m?.points ?? [];
  const requests = pts.reduce((n, p) => n + p.requests, 0);
  const errors = pts.reduce((n, p) => n + p.errors, 0);
  const lastBusy = [...pts].reverse().find((p) => p.requests > 0);
  const errRate = requests ? (errors / requests) * 100 : 0;
  const issues = (d.queue.dead ? 1 : 0) + (d.server.database_ms >= 100 ? 1 : 0) + (d.queue.events_waiting > 100 ? 1 : 0);
  const emptyDefault = d.teams.some((t) => t.default && t.members === 0);

  return (
    <div className="mx-auto max-w-7xl px-6 py-6">
      <header className="mb-6 flex flex-wrap items-end gap-3">
        <div className="mr-auto">
          <h1 className="display text-lg font-bold">Platform overview</h1>
          <p className="mt-1 text-mute">This server, live. Refreshes every 30 seconds.</p>
        </div>
        <Status tone={issues ? "warn" : "ok"}>{issues ? `${issues} thing${issues === 1 ? "" : "s"} need${issues === 1 ? "s" : ""} attention` : "All systems normal"}</Status>
      </header>

      <SetupChecklist people={d.people.humans} onTeams={d.teams.reduce((n, t) => n + t.members, 0)} />

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Kpi index={0} label="Uptime" value={d.server.uptime_seconds} shown={uptime(d.server.uptime_seconds)} status={<Status tone="ok">Since {when(d.server.started_at)}</Status>}
          spark={<p className="pt-2 text-[12.5px] text-mute">{d.server.mcp_enabled ? "AI tools (MCP) on" : "AI tools (MCP) off"} · {d.teams.length} team{d.teams.length === 1 ? "" : "s"}</p>} />
        <Kpi index={1} label="Requests, 24 h" value={requests} status={<Status tone="ok">{lastBusy ? `${lastBusy.requests} in the last busy minute` : "Waiting for traffic"}</Status>}
          spark={<Spark values={bucket(pts.map((p) => p.requests), 48)} />} />
        <Kpi index={2} label="Response time, p95" value={lastBusy?.p95_ms ?? 0} shown={lastBusy ? ms(lastBusy.p95_ms) : "–"}
          status={<Status tone={!lastBusy || lastBusy.p95_ms < 500 ? "ok" : "warn"}>{!lastBusy ? "No requests yet" : lastBusy.p95_ms < 500 ? "Fast" : "Slow"}</Status>}
          spark={<Spark values={bucket(pts.map((p) => p.p95_ms), 48, "max")} />} />
        <Kpi index={3} label="Errors, 24 h" value={errors} status={<Status tone={errRate < 1 ? "ok" : errRate < 5 ? "warn" : "bad"}>{`${errRate.toFixed(errRate < 1 && errRate > 0 ? 2 : 0)}% of requests`}</Status>}
          spark={<Spark tone="red" values={bucket(pts.map((p) => p.errors), 48)} />} />

        {m ? <ResponseTime m={m} index={4} /> : <Panel title="Response time, p95 per minute" className="lg:col-span-2" index={4}><Loading shape="line" /></Panel>}
        <div className="grid gap-4 sm:col-span-2 lg:col-span-2 lg:grid-cols-2">
          <Health d={d} index={5} />
          <Access d={d} index={6} />
        </div>

        <div className="sm:col-span-2 lg:col-span-3"><WidgetCard w={{ ...OPENED, span: 3 }} index={7} /></div>
        <WidgetCard w={BY_TEAM} index={8} />

        {m ? <SlowRoutes m={m} index={9} /> : <Panel title="Slowest routes" className="lg:col-span-2" index={9}><Loading shape="table" /></Panel>}
        <div className="sm:col-span-2 lg:col-span-2"><Activity d={d} index={10} /></div>
      </div>

      {(emptyDefault || d.tickets.without_team > 0 || d.teams.length === 0) && (
        <div className="mt-4 space-y-1.5">
          {d.teams.length === 0 && <EmptyState title="No teams yet." action={<Button size="sm" asChild><Link to="/admin/teams">Create a team</Link></Button>}>Teams own tickets. Until there is one, everything lands with the default service desk.</EmptyState>}
          {emptyDefault && <p className="flex items-center gap-1.5 text-sm text-amber"><TriangleAlert size={14} aria-hidden />The default service desk has no members, so nobody will see tickets routed to it.</p>}
          {d.tickets.without_team > 0 && <p className="flex items-center gap-1.5 text-sm text-amber"><TriangleAlert size={14} aria-hidden />{d.tickets.without_team} open tickets have no team, so they never reach a queue. Set a default team under Forms and routing.</p>}
        </div>
      )}
    </div>
  );
}
