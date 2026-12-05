import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { api, type Ticket } from "@/lib/api";
import { useUsers } from "@/lib/users";
import { when } from "@/lib/utils";

/** The facts beside a ticket on its full page: who it is for, who owns it and what it affects. */
export function TicketDetails({ t }: { t: Ticket }) {
  const user = useUsers();
  const teams = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: { id: string; name: string }[] }>("/api/v1/teams"), retry: false });
  const ci = useQuery({ queryKey: ["ci", t.ci_id], queryFn: () => api<{ name: string }>(`/api/v1/cis/${t.ci_id}`), enabled: !!t.ci_id, retry: false });
  const requester = user(t.requester_id);
  const rows: [string, React.ReactNode][] = [
    ["Requester", requester?.name ?? requester?.email ?? "—"],
    ["Team", teams.data?.data.find((x) => x.id === t.team_id)?.name ?? "—"],
    ["Asset", t.ci_id ? <Link to={`/cmdb/${t.ci_id}`} className="font-medium text-blue hover:underline">{ci.data?.name ?? "View asset"}</Link> : "None linked"],
    ["Category", t.category ?? "—"],
    ["Labels", t.labels?.length ? t.labels.join(", ") : "—"],
    ["Last updated", when(t.updated_at)],
  ];
  return (
    <aside aria-label="Ticket details" className="h-fit rounded-xl border border-line p-4 lg:order-last">
      <h3 className="mb-3 text-base font-semibold">Details</h3>
      <dl className="flex flex-col gap-3 text-sm">
        {rows.map(([k, v]) => <div key={k}><dt className="text-mute">{k}</dt><dd className="break-words font-medium">{v}</dd></div>)}
      </dl>
    </aside>
  );
}
