import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { useToast } from "@/components/Toast";
import { ago } from "@/lib/utils";
import { draftHref, useDrafts, type Draft } from "@/lib/drafts";

const label = (d: Draft) => (d.form === "incident" ? "Incident" : d.form === "request" ? "Request" : d.form === "staff" ? "For someone" : "Form");

/** The person's unsent tickets. `staff` picks the console's drafts; otherwise the portal's. */
export function DraftList({ staff, exclude }: { staff?: boolean; exclude?: string | null }) {
  const qc = useQueryClient();
  const q = useDrafts();
  const toast = useToast();
  const [asking, setAsking] = useState<Draft | null>(null);
  const del = useMutation({ mutationFn: (id: string) => api(`/api/v1/drafts/${id}`, { method: "DELETE" }), onSuccess: () => { setAsking(null); toast("Draft deleted"); qc.invalidateQueries({ queryKey: ["drafts"] }); } });
  const rows = (q.data?.data ?? []).filter((d) => (d.form === "staff") === !!staff && d.id !== exclude);
  if (rows.length === 0) return null;
  return (
    <section className="mb-6" aria-labelledby="drafts-h">
      <h2 id="drafts-h" className="mb-1 text-sm font-semibold text-mute">Drafts</h2>
      <ul className="divide-y divide-line rounded-xl border border-line bg-white">
        {rows.map((d) => (
          <li key={d.id} className="flex items-center gap-3 px-4 py-2.5">
            <Link to={draftHref(d)} className="min-w-0 flex-1"><span className="block truncate font-semibold">{d.title || "Untitled draft"}</span><span className="text-sm text-mute">{label(d)} · saved {ago(d.updated_at)}</span></Link>
            <button type="button" onClick={() => { del.reset(); setAsking(d); }} aria-label={`Delete draft ${d.title || "Untitled"}`} className="grid h-8 w-8 cursor-pointer place-items-center rounded-lg text-mute hover:bg-paper hover:text-red"><Trash2 size={15} aria-hidden /></button>
          </li>
        ))}
      </ul>
      <Dialog open={!!asking} onOpenChange={(o) => !o && setAsking(null)}>
        <DialogContent title="Delete this draft?">
          <p className="text-mute">“{asking?.title || "Untitled draft"}” will be deleted. This cannot be undone.</p>
          {del.isError && <p role="alert" className="mt-3 text-sm text-red">{(del.error as Error).message}</p>}
          <div className="mt-5 flex justify-end gap-2"><Button type="button" onClick={() => setAsking(null)}>Keep it</Button><Button type="button" variant="danger" disabled={del.isPending} onClick={() => asking && del.mutate(asking.id)}>Delete draft</Button></div>
        </DialogContent>
      </Dialog>
    </section>
  );
}
