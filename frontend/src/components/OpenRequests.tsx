import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CheckCircle2 } from "lucide-react";
import { Link } from "react-router-dom";
import { api, qs, type Page, type Ticket } from "@/lib/api";
import { ListHead, ListRow, RequestTrack, SAYS } from "@/components/portal";
import { Loading } from "@/components/ui/skeleton";
import { ago } from "@/lib/utils";

/** The person's open requests on the portal home, each with where it stands. */
export function OpenRequests() {
  const q = useQuery({ queryKey: ["my-tickets", "latest"], queryFn: () => api<Page<Ticket>>(`/api/v1/tickets${qs({ requester_id: "me", open: true, limit: 5 })}`) });
  const rows = q.data?.data ?? [];
  return (
    <section aria-label="Your open requests">
      <ListHead title="Your open requests" count={q.isPending ? undefined : rows.length}
        action={<Link to="/portal/requests" className="inline-flex items-center gap-1 text-sm font-medium text-blue hover:underline">All your requests<ArrowRight size={13} aria-hidden /></Link>} />
      {q.isPending ? <Loading shape="list" label="Loading your requests…" /> : rows.length === 0 ? (
        <p className="flex items-center gap-2 py-4 text-mute"><CheckCircle2 size={16} className="text-green" aria-hidden />Nothing open. Requests you send show up here, with where each one stands.</p>
      ) : (
        <ul>
          {rows.map((t, i) => (
            <ListRow key={t.id} index={i} to={`/portal/t/${t.number}`} title={t.title} sub={`${t.number} · ${SAYS[t.status] ?? t.status} · updated ${ago(t.updated_at)}`}
              aside={<span className="hidden md:block"><RequestTrack status={t.status} /></span>} />
          ))}
        </ul>
      )}
    </section>
  );
}
