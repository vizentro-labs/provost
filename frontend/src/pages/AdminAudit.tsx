import { useInfiniteQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api, token } from "@/lib/api";
import { useToast } from "@/components/Toast";
import { when } from "@/lib/utils";

type Row = { id: string; actor_id: string | null; token_id: string | null; action: string; entity_type: string; entity_id: string | null; ip: string | null; data: Record<string, unknown>; created_at: string };
type Page = { data: Row[]; next_cursor?: string };

/** Admin: who changed what. Export is a paid feature; viewing is free. */
export default function AdminAudit() {
  const [action, setAction] = useState("");
  const toast = useToast();
  const q = useInfiniteQuery({
    queryKey: ["audit", action],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api<Page>(`/api/v1/audit?limit=50${action ? `&action=${encodeURIComponent(action)}` : ""}${pageParam ? `&cursor=${pageParam}` : ""}`),
    getNextPageParam: (p) => p.next_cursor || undefined,
  });
  const rows = q.data?.pages.flatMap((p) => p.data) ?? [];
  const download = async () => {
    const res = await fetch("/api/v1/audit/export", { headers: { Authorization: `Bearer ${token.get()}` } });
    if (!res.ok) { toast(res.status === 402 ? "Exporting the audit log needs a licence. See Admin, Licence." : "Could not export the audit log"); return; }
    const url = URL.createObjectURL(await res.blob());
    const a = Object.assign(document.createElement("a"), { href: url, download: "audit-log.ndjson" });
    a.click(); URL.revokeObjectURL(url);
  };
  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <div className="mb-2 flex flex-wrap items-center gap-3">
        <h1 className="display text-2xl font-semibold">Audit log</h1>
        <Button className="ml-auto" onClick={download}><Download size={15} aria-hidden />Export</Button>
      </div>
      <p className="mb-5 max-w-2xl text-mute">Every change to settings, people, roles and tickets, with who made it. Newest first. Exporting needs a licence; reading does not.</p>
      <label className="mb-4 block max-w-xs text-sm font-semibold">Action
        <Input value={action} onChange={(e) => setAction(e.target.value)} placeholder="For example ticket.linked" className="mt-1" autoComplete="off" spellCheck={false} />
      </label>
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isSuccess && rows.length === 0 && <p className="text-sm text-mute">Nothing recorded{action ? " for that action" : " yet"}.</p>}
      {rows.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-line">
          <table className="w-full text-left text-sm">
            <thead className="bg-paper text-mute"><tr><th className="px-3 py-2 font-semibold">When</th><th className="px-3 py-2 font-semibold">Action</th><th className="px-3 py-2 font-semibold">What</th><th className="px-3 py-2 font-semibold">From</th></tr></thead>
            <tbody className="divide-y divide-line">
              {rows.map((r) => (
                <tr key={r.id}>
                  <td className="whitespace-nowrap px-3 py-2 tabular-nums">{when(r.created_at)}</td>
                  <td className="px-3 py-2 font-medium">{r.action}</td>
                  <td className="max-w-md px-3 py-2"><span className="block truncate text-mute" title={JSON.stringify(r.data)}>{r.entity_type}{Object.keys(r.data ?? {}).length ? ` · ${JSON.stringify(r.data)}` : ""}</span></td>
                  <td className="whitespace-nowrap px-3 py-2 text-mute">{r.token_id ? "API token" : r.actor_id ? "Signed-in user" : "System"}{r.ip ? ` · ${r.ip}` : ""}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {q.hasNextPage && <Button className="mt-4" onClick={() => q.fetchNextPage()} disabled={q.isFetchingNextPage}>{q.isFetchingNextPage ? "Loading…" : "Show more"}</Button>}
    </div>
  );
}
