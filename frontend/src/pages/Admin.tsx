import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Activity, Bot, CircleCheck, Database, KeyRound, TriangleAlert, Users, type LucideIcon } from "lucide-react";
import { Bars } from "@/components/charts";
import { api } from "@/lib/api";
import { ago, cn, when } from "@/lib/utils";
import { Loading } from "@/components/ui/page";
import { List } from "@/components/ui/list";
import { SetupChecklist } from "@/components/SetupChecklist";

type Overview = {
  server: { started_at: string; uptime_seconds: number; database_ms: number; mcp_enabled: boolean };
  queue: { queued: number; running: number; dead: number; oldest_waiting_seconds: number | null; events_waiting: number; webhooks: number };
  people: { humans: number; ai_agents: number; service_accounts: number; deactivated: number; active_tokens: number; by_role: { role: string; count: number }[] };
  teams: { id: string; name: string; members: number; open_tickets: number; default: boolean }[];
  tickets: { open: number; created_24h: number; resolved_7d: number; without_team: number; audit_events_24h: number };
};

const uptime = (s: number) => (s >= 86400 ? `${Math.floor(s / 86400)}d ${Math.floor((s % 86400) / 3600)}h` : s >= 3600 ? `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m` : `${Math.floor(s / 60)}m`);

// State is always an icon and a word, never colour alone.
function Tile({ label, value, note, icon: I, tone = "ok" }: { label: string; value: string | number; note?: string; icon: LucideIcon; tone?: "ok" | "warn" | "bad" }) {
  const T = tone === "ok" ? CircleCheck : TriangleAlert;
  return (
    <div className="rounded-xl border border-line p-4">
      <p className="flex items-center gap-2 text-sm font-semibold text-mute"><I size={15} aria-hidden />{label}</p>
      <p className="display mt-2 text-3xl font-semibold leading-none">{value}</p>
      {note && <p className={cn("mt-2 flex items-center gap-1.5 text-sm", tone === "ok" ? "text-green" : tone === "warn" ? "text-amber" : "text-red")}><T size={14} aria-hidden />{note}</p>}
    </div>
  );
}

export default function Admin() {
  const o = useQuery({ queryKey: ["admin-overview"], queryFn: () => api<Overview>("/api/v1/admin/overview"), refetchInterval: 30_000 });
  const audit = useQuery({ queryKey: ["audit-recent"], queryFn: () => api<{ data: any[] }>("/api/v1/audit?limit=8"), retry: false });
  if (o.isPending) return <Loading shape="cards" className="mx-auto max-w-7xl px-6 py-8" />;
  if (o.isError) return <p className="p-6 text-red">{(o.error as Error).message}</p>;
  const d = o.data;
  const q = d.queue;
  const lag = q.oldest_waiting_seconds ?? 0;
  const emptyTeams = d.teams.filter((t) => t.members === 0);
  return (
    <div className="mx-auto max-w-7xl px-6 py-8">
      <h1 className="display mb-1 text-2xl font-semibold">Platform overview</h1>
      <p className="mb-6 text-mute">Refreshes every 30 seconds. Uptime is for the server you are connected to.</p>

      <SetupChecklist people={d.people.humans} onTeams={d.teams.reduce((n, t) => n + t.members, 0)} />

      <h2 className="mb-2 text-sm font-semibold text-mute">Health</h2>
      <div className="mb-8 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Tile icon={Activity} label="Uptime" value={uptime(d.server.uptime_seconds)} note={`Since ${when(d.server.started_at)}`} />
        <Tile icon={Database} label="Database" value={`${d.server.database_ms.toFixed(1)} ms`} note={d.server.database_ms < 100 ? "Responding" : "Slow"} tone={d.server.database_ms < 100 ? "ok" : "warn"} />
        <Tile icon={Activity} label="Background jobs" value={q.queued + q.running} note={q.dead ? `${q.dead} failed for good` : lag > 120 ? `Oldest waiting ${Math.round(lag / 60)} min` : "Keeping up"} tone={q.dead ? "bad" : lag > 120 ? "warn" : "ok"} />
        <Tile icon={Activity} label="Webhooks" value={q.webhooks} note={q.events_waiting > 100 ? `${q.events_waiting} events waiting` : "Delivering"} tone={q.events_waiting > 100 ? "warn" : "ok"} />
      </div>

      <h2 className="mb-2 text-sm font-semibold text-mute">People and access</h2>
      <div className="mb-8 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Tile icon={Users} label="People" value={d.people.humans} note={d.people.deactivated ? `${d.people.deactivated} deactivated` : undefined} />
        <Tile icon={Bot} label="AI agents" value={d.people.ai_agents} note={d.people.service_accounts ? `+ ${d.people.service_accounts} service accounts` : undefined} />
        <Tile icon={KeyRound} label="Active API tokens" value={d.people.active_tokens} />
        <section className="rounded-xl border border-line p-4"><h3 className="mb-2 text-sm font-semibold text-mute">By role</h3><Bars points={d.people.by_role.map((r) => ({ key: r.role, label: r.role, value: r.count }))} /></section>
      </div>

      <div className="mb-8 grid gap-6 lg:grid-cols-2">
        <section>
          <div className="mb-2 flex items-center"><h2 className="text-sm font-semibold text-mute">Teams</h2><Link to="/admin/teams" className="ml-auto text-sm font-medium text-blue hover:underline">Manage</Link></div>
          <List>
            {d.teams.map((t) => (
              <li key={t.id} className="flex items-center gap-3 px-4 py-2.5">
                <span className="font-semibold">{t.name}</span>{t.default && <span className="rounded-full bg-tint px-2 py-0.5 text-xs font-semibold text-navy">Default desk</span>}
                <span className="ml-auto text-sm text-mute">{t.members === 0 ? <span className="flex items-center gap-1 text-amber"><TriangleAlert size={13} aria-hidden />No members</span> : `${t.members} member${t.members === 1 ? "" : "s"}`} · {t.open_tickets} open</span>
              </li>
            ))}
            {d.teams.length === 0 && <li className="px-4 py-3 text-mute">No teams yet.</li>}
          </List>
          {emptyTeams.some((t) => t.default) && <p className="mt-2 flex items-center gap-1.5 text-sm text-amber"><TriangleAlert size={14} aria-hidden />The default service desk has no members, so nobody will see tickets routed to it.</p>}
        </section>
        <section>
          <h2 className="mb-2 text-sm font-semibold text-mute">Tickets</h2>
          <dl className="grid grid-cols-2 gap-3">
            {([["Open now", d.tickets.open], ["Opened in 24 h", d.tickets.created_24h], ["Resolved in 7 days", d.tickets.resolved_7d], ["Open, no team", d.tickets.without_team]] as const).map(([k, v]) => (
              <div key={k} className="rounded-xl border border-line p-4"><dt className="text-sm text-mute">{k}</dt><dd className="display mt-1 text-2xl font-semibold">{v}</dd></div>
            ))}
          </dl>
          {d.tickets.without_team > 0 && <p className="mt-2 flex items-center gap-1.5 text-sm text-amber"><TriangleAlert size={14} aria-hidden />Tickets without a team never reach a queue. Set a default service desk under Forms and routing.</p>}
        </section>
      </div>

      <section>
        <h2 className="mb-2 text-sm font-semibold text-mute">Recent activity <span className="font-normal">({d.tickets.audit_events_24h} in the last 24 hours)</span></h2>
        <List className="text-sm">
          {(audit.data?.data ?? []).map((a, i) => (
            <li key={a.id ?? i} className="flex flex-wrap items-center gap-x-3 px-4 py-2"><span className="font-semibold">{a.action}</span><span className="text-mute">{a.entity_type}</span><span className="ml-auto text-mute" title={when(a.created_at)}>{ago(a.created_at)}</span></li>
          ))}
          {audit.isError && <li className="px-4 py-3 text-mute">Activity is not available.</li>}
        </List>
      </section>
    </div>
  );
}
