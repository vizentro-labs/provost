import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { api, qs, type Page, type Ticket } from "@/lib/api";
import { Status } from "@/components/ui/badge";
import { List } from "@/components/ui/list";

/** The person's latest open requests, under the question box. Shows nothing when there are none. */
export function OpenRequests() {
  const q = useQuery({ queryKey: ["my-tickets", "latest"], queryFn: () => api<Page<Ticket>>(`/api/v1/tickets${qs({ requester_id: "me", open: true, limit: 3 })}`) });
  const rows = q.data?.data ?? [];
  if (!rows.length) return null;
  return (
    <div className="w-full max-w-3xl px-1">
      <div className="mb-2 flex items-baseline justify-between"><h2 className="text-base font-semibold">Your open requests</h2><Link to="/portal/requests" className="text-sm font-medium text-blue hover:underline">See all</Link></div>
      <List>
        {rows.map((t) => <li key={t.id}><Link to={`/portal/t/${t.number}`} className="flex items-center gap-3 px-4 py-3 hover:bg-paper"><span className="min-w-0 flex-1 truncate font-medium">{t.title}</span><Status s={t.status} /></Link></li>)}
      </List>
    </div>
  );
}
