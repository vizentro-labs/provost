import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Bot, Check, X } from "lucide-react";
import { api, type Page } from "@/lib/api";
import { ago, when } from "@/lib/utils";
import { useToast } from "@/components/Toast";
import { Tag } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/input";
import { List } from "@/components/ui/list";

export type ActionRequest = {
  id: string; agent_name: string; app: string; action: string; action_label: string; method: string; path: string; body: Record<string, unknown> | null; raw_body: string; names?: Record<string, string>;
  target_type: string; target_ref: string; target_label: string; status: string; approvers: string[]; decided_by: string | null; decided_at: string | null; comment: string;
  result_status: number | null; result: string; can_decide: boolean; created_at: string; expires_at: string;
};

/** Agent actions waiting for this person, shared by the approvals page and the count in the rail. */
export function useWaitingActions() {
  return useQuery({ queryKey: ["action-requests", "pending"], refetchInterval: 60_000, retry: false, queryFn: () => api<Page<ActionRequest>>("/api/v1/action-requests?status=pending&limit=100"),
    select: (d) => d.data.filter((r) => r.can_decide) });
}

const OUTCOME: Record<string, { label: string; tone: "neutral" | "ok" | "warn" | "bad" }> = {
  running: { label: "Running", tone: "warn" }, done: { label: "Approved and done", tone: "ok" }, failed: { label: "Approved, but it failed", tone: "bad" }, stale: { label: "Not done: it had changed", tone: "warn" },
  rejected: { label: "Rejected", tone: "neutral" }, expired: { label: "Expired", tone: "neutral" }, unknown: { label: "Check it by hand", tone: "bad" },
};

const link = (r: ActionRequest) => r.target_type === "ticket" ? `/ticket/${r.target_label.split(" ")[0]}` : r.target_type === "asset" ? `/cmdb/${r.target_ref}` : null;
const word = (k: string) => { const w = k.replace(/_ids?$/, "").replace(/_/g, " "); return w[0]!.toUpperCase() + w.slice(1); };

function Value({ v, names }: { v: unknown; names: Record<string, string> }) {
  if (v === null || v === "") return <span className="text-mute">Empty</span>;
  if (typeof v === "boolean") return <>{v ? "Yes" : "No"}</>;
  if (Array.isArray(v) && v.every((x) => typeof x !== "object")) return <>{v.map((x) => names[String(x)] ?? String(x)).join(", ") || "None"}</>;
  if (typeof v === "object") return <pre className="overflow-x-auto whitespace-pre-wrap break-words font-mono text-[12px]">{JSON.stringify(v, (_k, x) => (typeof x === "string" ? names[x] ?? x : x), 2)}</pre>;
  return <span className="whitespace-pre-wrap break-words">{names[String(v)] ?? String(v)}</span>;
}

/** What the agent sent, field by field and in full. */
function Fields({ r }: { r: ActionRequest }) {
  const body = Object.entries(r.body ?? {});
  const article = r.path.match(/^\/api\/v1\/tickets\/[^/]+\/kb\/([^/?]+)/)?.[1]; // named only in the path
  if (article) body.unshift(["article", article]);
  if (!body.length) return <p className="text-mute">{r.method === "DELETE" ? "This removes it." : "No further details."}</p>;
  return (
    <dl className="grid gap-x-4 gap-y-1.5 sm:grid-cols-[9rem_minmax(0,1fr)]">
      {body.map(([k, v]) => <div key={k} className="contents"><dt className="text-mute">{word(k)}</dt><dd className="min-w-0"><Value v={v} names={r.names ?? {}} /></dd></div>)}
    </dl>
  );
}

/** The readable fields, and the stored request itself: approving runs exactly this. */
function Details({ r }: { r: ActionRequest }) {
  return (
    <>
      <Fields r={r} />
      <details className="mt-3">
        <summary className="w-fit cursor-pointer text-mute hover:text-ink">Raw request</summary>
        <pre tabIndex={0} aria-label="Raw request" className="mt-2 max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-paper p-3 font-mono text-[12px]">{`${r.method} ${r.path}${r.raw_body && `\n\n${r.raw_body}`}`}</pre>
      </details>
    </>
  );
}

/** Agent actions waiting for approval, and the ones lately decided. Shows nothing when there are none. */
export function ActionRequests() {
  const qc = useQueryClient();
  const toast = useToast();
  const waiting = useWaitingActions();
  const closed = useQuery({ queryKey: ["action-requests", "closed"], retry: false, queryFn: () => api<Page<ActionRequest>>("/api/v1/action-requests?status=closed&limit=10") });
  const [rejecting, setRejecting] = useState<ActionRequest | null>(null);
  const [reason, setReason] = useState("");
  const decide = useMutation({
    mutationFn: (v: { r: ActionRequest; decision: string; comment?: string }) => api<ActionRequest>(`/api/v1/action-requests/${v.r.id}/decision`, { method: "POST", body: { decision: v.decision, comment: v.comment ?? "" } }),
    onSuccess: (d) => { toast(d.status === "done" ? "Approved and done" : OUTCOME[d.status]?.label ?? "Decided"); setRejecting(null); setReason(""); },
    onSettled: () => qc.invalidateQueries({ queryKey: ["action-requests"] }),
  });
  const rows = waiting.data ?? [], past = closed.data?.data ?? [];
  return (
    <>
      {rows.length > 0 && (
        <section className="mb-8">
          <h2 className="mb-2 text-[13px] font-semibold">Agents asking to act</h2>
          <ul className="flex flex-col gap-2">
            {rows.map((r) => { const to = link(r); const busy = decide.isPending && decide.variables?.r.id === r.id; return (
              <li key={r.id} className="rounded-lg border border-line bg-white">
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                  <div className="min-w-0 flex-1 basis-64">
                    <p className="font-semibold">{r.action_label}{r.target_label && <>: {to ? <Link className="hover:text-blue" to={to}>{r.target_label}</Link> : r.target_label}</>}</p>
                    <p className="flex flex-wrap items-center gap-x-2 text-mute"><Tag tone="agent"><Bot aria-hidden />{r.app || r.agent_name}</Tag>{r.app && <span>for {r.agent_name}</span>}<span>asked {ago(r.created_at)}, expires {when(r.expires_at)}</span></p>
                  </div>
                  <Button variant="danger" disabled={decide.isPending} onClick={() => setRejecting(r)}><X size={16} aria-hidden />Reject</Button>
                  <Button variant="primary" disabled={decide.isPending} busy={busy} onClick={() => decide.mutate({ r, decision: "approved" })}><Check size={16} aria-hidden />Approve</Button>
                </div>
                <div className="border-t border-line-soft px-4 py-3"><Details r={r} /></div>
              </li>
            ); })}
          </ul>
        </section>
      )}
      {decide.isError && !rejecting && <p role="alert" className="mb-4 text-sm text-red">{decide.error.message}</p>}
      {past.length > 0 && (
        <section className="mb-8">
          <h2 className="mb-2 text-[13px] font-semibold">Agent actions lately decided</h2>
          <List>
            {past.map((r) => { const o = OUTCOME[r.status] ?? OUTCOME.unknown!; return (
              <li key={r.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5">
                <div className="min-w-0 flex-1 basis-64">
                  <p className="font-medium">{r.action_label}{r.target_label && `: ${r.target_label}`}</p>
                  <p className="text-mute">{r.app || r.agent_name}{r.decided_by && `, decided by ${r.decided_by} ${ago(r.decided_at!)}`}{["failed", "unknown", "stale"].includes(r.status) && r.result && `. ${r.result.charAt(0).toUpperCase()}${r.result.slice(1)}`}</p>
                </div>
                <Tag tone={o.tone}>{o.label}</Tag>
              </li>
            ); })}
          </List>
        </section>
      )}
      <Dialog open={!!rejecting} onOpenChange={(o) => !o && setRejecting(null)}>
        {rejecting && (
          <DialogContent title="Reject this action?">
            <label htmlFor="why-agent" className="mb-1.5 block text-sm font-medium">Why? The agent can read this (optional)</label>
            <Textarea id="why-agent" value={reason} maxLength={5000} onChange={(e) => setReason(e.target.value)} />
            {decide.isError && <p role="alert" className="mt-2 text-sm text-red">{decide.error.message}</p>}
            <div className="mt-4 flex justify-end gap-2">
              <Button onClick={() => setRejecting(null)}>Cancel</Button>
              <Button variant="danger" busy={decide.isPending} onClick={() => decide.mutate({ r: rejecting, decision: "rejected", comment: reason })}>Reject</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </>
  );
}
