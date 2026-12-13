import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, X } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useUsers } from "@/lib/users";
import { ago, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { useToast } from "@/components/Toast";
import { StaffSearch, type Person } from "@/components/StaffSearch";

type Approval = { id: string; approver_id: string; requested_by: string; status: "pending" | "approved" | "rejected" | "cancelled"; comment: string; decided_at: string | null; created_at: string };

const TONE = { pending: "warn", approved: "ok", rejected: "bad", cancelled: "neutral" } as const;
const WORD = { pending: "Waiting", approved: "Approved", rejected: "Rejected", cancelled: "Withdrawn" };

/**
 * A ticket's approvals: who was asked, what they decided, and a way to ask someone. The person asked decides on their
 * Approvals page; whoever asked (or an admin) can cancel while it waits.
 */
export function TicketApprovals({ number, requesterId, closed }: { number: string; requesterId?: string; closed?: boolean }) {
  const { me, isAdmin } = useAuth();
  const user = useUsers();
  const toast = useToast();
  const qc = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [who, setWho] = useState<Person | null>(null);
  const [note, setNote] = useState("");
  const list = useQuery({ queryKey: ["ticket-approvals", number], queryFn: () => api<{ data: Approval[] }>(`/api/v1/tickets/${number}/approvals`) });
  const refresh = () => { qc.invalidateQueries({ queryKey: ["ticket-approvals", number] }); qc.invalidateQueries({ queryKey: ["approvals"] }); qc.invalidateQueries({ queryKey: ["timeline", number] }); };
  const ask = useMutation({
    mutationFn: () => api(`/api/v1/tickets/${number}/approvals`, { method: "POST", body: { approver_id: who!.id, comment: note.trim() } }),
    onSuccess: () => { toast(`Asked ${who?.name || who?.email} to approve`); setAsking(false); setWho(null); setNote(""); refresh(); },
  });
  const cancel = useMutation({ mutationFn: (id: string) => api(`/api/v1/approvals/${id}`, { method: "DELETE" }), onSuccess: () => { toast("Approval request withdrawn"); refresh(); } });
  const rows = list.data?.data ?? [];
  const live = rows.filter((a) => a.status === "pending").map((a) => a.approver_id);
  const name = (id: string) => { const u = user(id); return u?.name || u?.email || "Someone"; };
  const err = (ask.error as { errors?: Record<string, string> } | null)?.errors?.approver_id;

  return (
    <div className="flex flex-col gap-4">
      {list.isError && <p role="alert" className="text-red">{(list.error as Error).message}</p>}
      {list.data && rows.length === 0 && !asking && <p className="text-mute">No one has been asked to approve this ticket.</p>}
      {rows.length > 0 && (
        <ul className="divide-y divide-line-soft rounded-lg border border-line bg-white">
          {rows.map((a) => (
            <li key={a.id} className="flex items-start gap-3 px-4 py-3">
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-2"><span className="font-semibold">{name(a.approver_id)}</span><Tag tone={TONE[a.status]}>{WORD[a.status]}</Tag></span>
                <span className="mt-0.5 block text-[12.5px] text-mute" title={when(a.decided_at ?? a.created_at)}>
                  Asked by {a.requested_by === me?.user?.id ? "you" : name(a.requested_by)} {ago(a.created_at)}{a.decided_at && a.status !== "cancelled" ? ` · decided ${ago(a.decided_at)}` : ""}
                </span>
                {a.comment && <span className="mt-1.5 block whitespace-pre-wrap">{a.comment}</span>}
              </span>
              {a.status === "pending" && (a.requested_by === me?.user?.id || isAdmin) && (
                <Button size="sm" variant="ghost" onClick={() => cancel.mutate(a.id)} disabled={cancel.isPending}><X size={14} aria-hidden />Withdraw</Button>
              )}
            </li>
          ))}
        </ul>
      )}

      {asking ? (
        <form className="flex flex-col gap-3 rounded-lg border border-line bg-white p-4" onSubmit={(e) => { e.preventDefault(); if (who) ask.mutate(); }}>
          <p className="font-semibold">Ask for approval</p>
          {who
            ? <div className="flex items-center gap-2 rounded-lg bg-tint px-3 py-2"><Check size={15} className="text-green" aria-hidden /><span className="font-semibold">{who.name || who.email}</span><span className="text-mute">{who.name ? who.email : ""}</span>
                <button type="button" onClick={() => setWho(null)} aria-label="Choose someone else" className="ml-auto grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-white"><X size={14} aria-hidden /></button></div>
            : <StaffSearch label="Approver" exclude={[...live, me?.user?.id ?? "", requesterId ?? ""]} onPick={setWho} />}
          <label className="block text-sm font-semibold">Note for them <span className="font-normal text-mute">(optional)</span>
            <Textarea className="mt-1 font-normal" rows={3} maxLength={5000} value={note} onChange={(e) => setNote(e.target.value)} placeholder="What they are approving, and anything they should check." />
          </label>
          {(err || (ask.isError && !err)) && <p role="alert" className="text-sm text-red">{err ? `${err[0]!.toUpperCase()}${err.slice(1)}.` : (ask.error as Error).message}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" onClick={() => { setAsking(false); setWho(null); }}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!who} busy={ask.isPending}>Send request</Button>
          </div>
        </form>
      ) : !closed && (
        <div><Button onClick={() => setAsking(true)}>Ask for approval</Button></div>
      )}
      <p className="text-[12.5px] text-mute">The person asked sees it on their Approvals page. The requester of the ticket cannot approve it.</p>
    </div>
  );
}
