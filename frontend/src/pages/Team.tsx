import { useEffect, useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Crown, X } from "lucide-react";
import { Avatar } from "@/components/AppHeader";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useDirectory } from "@/lib/directory";
import { OPEN, runReport, type Filter } from "@/lib/reports";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";
import { PageHeader, EmptyState } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";

type Member = { id: string; name: string; email: string; kind: string; lead: boolean };

// One count per person for a team: open tickets, and how many of those have breached.
function useByAssignee(team: string, extra: Filter[]) {
  return useQuery({
    queryKey: ["team-load", team, extra], staleTime: 30_000, refetchInterval: 60_000,
    queryFn: async () => { const r = await runReport({ filters: [OPEN, { field: "team_id", op: "in", value: [team] }, ...extra], group_by: "assignee", metric: "count", mode: "aggregate" }); return r.mode === "aggregate" ? r.points : []; },
  });
}

/** For team leads: who is on the team, what each person is carrying, and the roster. */
export default function TeamPage() {
  const { me } = useAuth();
  const { people } = useDirectory();
  const toast = useToast();
  const qc = useQueryClient();
  const led = (me?.teams ?? []).filter((t) => t.lead);
  const [teamId, setTeamId] = useState(led[0]?.id ?? "");
  useEffect(() => { if (!teamId && led[0]) setTeamId(led[0].id); }, [led, teamId]);
  useEffect(() => { document.title = "My team · Provost"; }, []);
  const team = led.find((t) => t.id === teamId);

  const members = useQuery({ queryKey: ["team-members", teamId], enabled: !!teamId, queryFn: () => api<{ data: Member[] }>(`/api/v1/teams/${teamId}/members`) });
  const load = useByAssignee(teamId, []);
  const breached = useByAssignee(teamId, [{ field: "sla", op: "in", value: ["breached"] }]);
  const refresh = () => { qc.invalidateQueries({ queryKey: ["team-members", teamId] }); qc.invalidateQueries({ queryKey: ["me"] }); };
  const add = useMutation({ mutationFn: (id: string) => api(`/api/v1/teams/${teamId}/members/${id}`, { method: "PUT" }), onSuccess: () => { refresh(); toast("Added to the team"); }, onError: (e) => toast((e as Error).message) });
  const rem = useMutation({ mutationFn: (id: string) => api(`/api/v1/teams/${teamId}/members/${id}`, { method: "DELETE" }), onSuccess: () => { refresh(); toast("Removed from the team"); }, onError: (e) => toast((e as Error).message) });

  if (!led.length) return <div className="mx-auto max-w-4xl px-6 py-6"><PageHeader title="My team" /><EmptyState>You are not a lead of any team. An admin can appoint you from Admin › Teams.</EmptyState></div>;
  const roster = members.data?.data ?? [];
  const ids = new Set(roster.map((m) => m.id));
  const open = (id: string | null) => load.data?.find((p) => p.key === (id ?? ""))?.value ?? 0;
  const late = (id: string | null) => breached.data?.find((p) => p.key === (id ?? ""))?.value ?? 0;
  const staff = people.filter((p) => p.kind !== "service" && !ids.has(p.id));
  const total = (load.data ?? []).reduce((n, p) => n + p.value, 0);

  return (
    <div className="mx-auto max-w-5xl px-6 py-6">
      <div className="mb-6 flex flex-wrap items-end gap-3">
        <div className="mr-auto"><h1 className="text-lg font-bold">{team?.name ?? "My team"}</h1><p className="text-mute">{total} open ticket{total === 1 ? "" : "s"} · {roster.length} member{roster.length === 1 ? "" : "s"}</p></div>
        {led.length > 1 && <Select searchable aria-label="Team" className={selectCls} value={teamId} onChange={(e) => setTeamId(e.target.value)}>{led.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>}
        <Link to={`/queue?view=team-${teamId}`} className="text-sm font-medium text-blue hover:underline">Open the team queue</Link>
      </div>

      <h2 className="mb-2 text-lg font-semibold">Workload</h2>
      {members.isPending || load.isPending ? <Loading shape="table" label="Loading workload…" /> : (
      <Table className="min-w-[28rem]">
          <thead><tr><Th>Person</Th><Th className="text-right">Open</Th><Th className="text-right">Breached</Th><Th><span className="sr-only">Roster</span></Th></tr></thead>
          <tbody>
            <tr><Td className="text-mute">Unassigned</Td><Td className="text-right font-semibold">{open(null)}</Td><Td className={cn("text-right", late(null) ? "font-semibold text-red" : "text-mute")}>{late(null)}</Td><Td /></tr>
            {roster.map((m) => (
              <tr key={m.id}>
                <Td><span className="flex items-center gap-2"><Avatar name={m.name || m.email} className="h-7 w-7 text-[10px]" /><span className="font-medium">{m.name || m.email}</span>{m.lead && <span className="inline-flex items-center gap-1 text-xs font-semibold text-navy"><Crown size={12} aria-hidden />Lead</span>}{m.kind !== "human" && <span className="rounded bg-violet-tint px-1.5 text-xs font-semibold text-violet">AI agent</span>}</span></Td>
                <Td className="text-right font-semibold">{open(m.id)}</Td>
                <Td className={cn("text-right", late(m.id) ? "font-semibold text-red" : "text-mute")}>{late(m.id)}</Td>
                <Td className="text-right">{!m.lead && <button onClick={() => { if (confirm(`Remove ${m.name || m.email} from ${team?.name}?`)) rem.mutate(m.id); }} aria-label={`Remove ${m.name || m.email}`} className="grid h-7 w-7 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      <div className="mt-4 flex flex-wrap items-center gap-2">
        <Select searchable className={selectCls} value="" onChange={(e) => e.target.value && add.mutate(e.target.value)} aria-label="Add a member"><option value="">Add a member…</option>{staff.map((p) => <option key={p.id} value={p.id}>{p.name || p.email}</option>)}</Select>
        <span className="text-sm text-mute">Only an admin can appoint another lead.</span>
      </div>
    </div>
  );
}
