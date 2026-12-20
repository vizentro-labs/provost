import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Check, GitBranch, X } from "lucide-react";
import { api } from "@/lib/api";
import { ago } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { ActionRequests, useWaitingActions } from "@/components/ActionRequests";
import { useToast } from "@/components/Toast";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";

export default function Approvals() {
  const qc = useQueryClient();
  const toast = useToast();
  const { data, isPending, error } = useQuery({ queryKey: ["approvals"], queryFn: () => api("/api/v1/approvals") });
  const [rejecting, setRejecting] = useState<any>(null);
  const [reason, setReason] = useState("");
  const [err, setErr] = useState("");
  const decide = useMutation({
    mutationFn: (v: { id: string; decision: string; comment?: string }) => api(`/api/v1/approvals/${v.id}/decision`, { method: "POST", body: { decision: v.decision, comment: v.comment ?? "" } }),
    onSuccess: (_d, v) => { toast(v.decision === "approved" ? "Change approved" : "Change rejected"); setRejecting(null); setReason(""); setErr(""); qc.invalidateQueries({ queryKey: ["approvals"] }); },
    onError: (e: Error) => setErr(e.message),
  });
  const rows: any[] = data?.data ?? [];
  const agents = useWaitingActions().data?.length ?? 0;
  return (
    <div className="mx-auto max-w-5xl px-6 py-6">
      <PageHeader title="Approvals" description="Changes, and things AI agents want to do, that need your decision before they go ahead." />
      {isPending && <Loading shape="list" label="Loading approvals…" />}
      {error && <p className="text-red">{(error as Error).message}</p>}
      {!isPending && rows.length === 0 && agents === 0 && (
        <EmptyState className="mb-8">You're all caught up. New requests will show up here and in the sidebar.</EmptyState>
      )}
      <ActionRequests />
      {rows.length > 0 && agents > 0 && <h2 className="mb-2 text-[13px] font-semibold">Changes</h2>}
      <ul className="flex flex-col gap-2">
        {rows.map((a) => (
          <li key={a.id} className="flex items-center gap-4 rounded-lg border border-line p-4">
            <span className="grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-tint text-navy"><GitBranch size={18} aria-hidden /></span>
            <div className="min-w-0 flex-1">
              <Link className="font-semibold hover:text-blue" to={`/ticket/${a.ticket}`}>{a.title}</Link>
              <p className="text-sm text-mute">{a.ticket}, requested {ago(a.created_at)}</p>
            </div>
            <Button variant="danger" onClick={() => setRejecting(a)}><X size={16} aria-hidden />Reject</Button>
            <Button variant="primary" disabled={decide.isPending} onClick={() => decide.mutate({ id: a.id, decision: "approved" })}><Check size={16} aria-hidden />Approve</Button>
          </li>
        ))}
      </ul>
      {err && !rejecting && <p role="alert" className="mt-3 text-sm text-red">{err}</p>}
      <Dialog open={!!rejecting} onOpenChange={(o) => !o && setRejecting(null)}>
        <DialogContent title={`Reject ${rejecting?.ticket ?? ""}`}>
          <label htmlFor="why" className="mb-1.5 block text-sm font-medium">Why? The requester will see this (optional)</label>
          <Textarea id="why" value={reason} onChange={(e) => setReason(e.target.value)} />
          {err && <p role="alert" className="mt-2 text-sm text-red">{err}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setRejecting(null)}>Cancel</Button>
            <Button variant="danger" onClick={() => decide.mutate({ id: rejecting.id, decision: "rejected", comment: reason })}>Reject change</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
