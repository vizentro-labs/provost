import { useInfiniteQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api, token } from "@/lib/api";
import { useToast } from "@/components/Toast";
import { when } from "@/lib/utils";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";

type Row = { id: string; actor_id: string | null; token_id: string | null; action: string; entity_type: string; entity_id: string | null; ip: string | null; data: Record<string, unknown>; created_at: string };
type Page = { data: Row[]; next_cursor?: string };

const ID = /^[0-9a-f]{8}-[0-9a-f-]{27}$/i;
/** "title: Printer offline · priority: 2" from an entry's data, leaving out internal ids. */
function summary(v: unknown, key = ""): string[] {
  if (v === null || v === undefined || v === "" || (typeof v === "string" && ID.test(v))) return [];
  if (Array.isArray(v)) return v.every((x) => typeof x !== "object") ? summary(v.join(", "), key) : v.flatMap((x) => summary(x, key));
  if (typeof v === "object") return Object.entries(v).flatMap(([k, x]) => summary(x, k === "change" || k === "changes" ? key : k === "from" || k === "to" ? `${key} ${k}` : k));
  return [key ? `${key.replace(/_/g, " ").trim()}: ${v}` : String(v)];
}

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
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Audit log" description="Every change to settings, people, roles and tickets, with who made it. Newest first. Exporting needs a licence; reading does not.">
        <Button onClick={download}><Download size={15} aria-hidden />Export</Button>
      </PageHeader>
      <label className="mb-4 block max-w-xs text-sm font-semibold">Action
        <Input value={action} onChange={(e) => setAction(e.target.value)} placeholder="For example ticket.linked" className="mt-1" autoComplete="off" spellCheck={false} />
      </label>
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="table" label="Loading the audit log…" />}
      {q.isSuccess && rows.length === 0 && <EmptyState>Nothing recorded{action ? " for that action" : " yet"}.</EmptyState>}
      {rows.length > 0 && (
        <Table>
            <thead><tr><Th>When</Th><Th>Action</Th><Th>What</Th><Th>From</Th></tr></thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id}>
                  <Td className="whitespace-nowrap tabular-nums">{when(r.created_at)}</Td>
                  <Td className="font-medium">{r.action}</Td>
                  <Td className="max-w-md"><span className="block truncate text-mute" title={JSON.stringify(r.data)}>{[r.entity_type, ...summary(r.data)].join(" · ")}</span></Td>
                  <Td className="whitespace-nowrap text-mute">{r.token_id ? "API token" : r.actor_id ? "Signed-in user" : "System"}{r.ip ? ` · ${r.ip}` : ""}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
      )}
      {q.hasNextPage && rows.length > 0 && <Button className="mt-4" onClick={() => q.fetchNextPage()} busy={q.isFetchingNextPage}>{q.isFetchingNextPage ? "Loading…" : "Show more"}</Button>}
    </div>
  );
}
