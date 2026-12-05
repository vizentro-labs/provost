import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitMerge, Link2, Plus, Search, X } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Status } from "@/components/ui/badge";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api, qs, type Page, type Ticket } from "@/lib/api";
import { Select } from "@/components/ui/select";

type LinkRow = { linked_id: string; number: string; title: string; status: string; type: string; direction: "out" | "in" };
const LABELS: Record<string, [string, string]> = {
  related: ["Related to", "Related to"], duplicate_of: ["Duplicate of", "Duplicated by"], caused_by: ["Caused by", "Caused"], blocks: ["Blocks", "Blocked by"],
};
const TYPES = [{ id: "related", label: "Related to" }, { id: "duplicate_of", label: "Duplicate of" }, { id: "caused_by", label: "Caused by" }, { id: "blocks", label: "Blocks" }];

/** Find another ticket by number or words in its title. */
function TicketPicker({ exclude, onPick, autoFocus }: { exclude: string; onPick: (t: Ticket) => void; autoFocus?: boolean }) {
  const [term, setTerm] = useState("");
  const found = useQuery({ queryKey: ["ticket-pick", term], enabled: term.trim().length >= 2, staleTime: 15_000, queryFn: () => api<Page<Ticket>>(`/api/v1/tickets${qs({ q: term.trim(), limit: 8 })}`) });
  return (
    <div>
      <div className="relative"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input autoFocus={autoFocus} aria-label="Find a ticket" autoComplete="off" className="pl-9" placeholder="Number or words in the title…" value={term} onChange={(e) => setTerm(e.target.value)} /></div>
      {term.trim().length >= 2 && (
        <ul className="mt-1 max-h-48 overflow-y-auto rounded-lg border border-line">
          {found.isPending && <li className="px-3 py-2 text-sm text-mute">Searching…</li>}
          {found.data && found.data.data.filter((t) => t.number !== exclude).length === 0 && <li className="px-3 py-2 text-sm text-mute">No ticket found.</li>}
          {found.data?.data.filter((t) => t.number !== exclude).map((t) => (
            <li key={t.id}><button type="button" onClick={() => onPick(t)} className="flex w-full cursor-pointer items-center gap-2 px-3 py-2 text-left text-sm hover:bg-paper"><span className="font-semibold">{t.number}</span><span className="min-w-0 flex-1 truncate">{t.title}</span><Status s={t.status} /></button></li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function RelatedTickets({ number, status, onChanged }: { number: string; status: string; onChanged: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [adding, setAdding] = useState(false);
  const [type, setType] = useState("related");
  const [merging, setMerging] = useState<Ticket | null | "pick">(null);
  const links = useQuery({ queryKey: ["links", number], queryFn: () => api<{ data: LinkRow[] }>(`/api/v1/tickets/${number}/links`), retry: false });
  const rows = links.data?.data ?? [];
  const live = !["closed", "cancelled"].includes(status);
  const refresh = () => qc.invalidateQueries({ queryKey: ["links", number] });
  const add = useMutation({
    mutationFn: (t: Ticket) => api(`/api/v1/tickets/${number}/links`, { method: "POST", body: { ticket: t.number, type } }),
    onSuccess: () => { setAdding(false); refresh(); toast("Linked"); }, onError: (e) => toast((e as Error).message),
  });
  const remove = useMutation({
    mutationFn: (l: LinkRow) => api(`/api/v1/tickets/${l.direction === "out" ? number : l.number}/links`, { method: "DELETE", body: { ticket: l.direction === "out" ? l.number : number, type: l.type } }),
    onSuccess: refresh,
  });
  const merge = useMutation({
    mutationFn: (into: Ticket) => api(`/api/v1/tickets/${number}/merge`, { method: "POST", body: { into: into.number } }),
    onSuccess: (_d, into) => { setMerging(null); refresh(); onChanged(); toast(`Merged into ${into.number}`); },
  });
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-base font-semibold">Related tickets <span className="font-normal text-mute">({rows.length})</span></h3>
        <div className="flex gap-2">
          <Button size="sm" onClick={() => setAdding(!adding)}><Plus size={14} aria-hidden />Link a ticket</Button>
          {live && <Button size="sm" onClick={() => setMerging("pick")}><GitMerge size={14} aria-hidden />Merge into…</Button>}
        </div>
      </div>
      {adding && (
        <div className="mb-3 space-y-2 rounded-xl border border-line p-3">
          <label className="flex items-center gap-2 text-sm font-semibold">This ticket is<Select className={selectCls} value={type} onChange={(e) => setType(e.target.value)}>{TYPES.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}</Select></label>
          <TicketPicker exclude={number} autoFocus onPick={(t) => add.mutate(t)} />
        </div>
      )}
      <ul className="divide-y divide-line rounded-xl border border-line">
        {rows.length === 0 && <li className="px-4 py-3 text-mute">Nothing linked yet.</li>}
        {rows.map((l) => (
          <li key={`${l.direction}${l.type}${l.linked_id}`} className="flex items-center gap-3 px-4 py-2.5 text-sm">
            <Link2 size={15} className="shrink-0 text-mute" aria-hidden />
            <span className="w-28 shrink-0 text-mute">{LABELS[l.type]?.[l.direction === "out" ? 0 : 1] ?? l.type}</span>
            <Link to={`/ticket/${l.number}`} className="shrink-0 font-semibold text-blue hover:underline">{l.number}</Link>
            <span className="min-w-0 flex-1 truncate">{l.title}</span><Status s={l.status} />
            <button onClick={() => remove.mutate(l)} aria-label={`Unlink ${l.number}`} className="grid h-7 w-7 shrink-0 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>
          </li>
        ))}
      </ul>
      {merging && (
        <Dialog open onOpenChange={(o) => !o && setMerging(null)}>
          <DialogContent title={`Merge ${number} into another ticket`}>
            {merging === "pick" ? (
              <div className="space-y-3"><p className="text-sm text-mute">Choose the ticket that should carry on. {number} is closed as a duplicate.</p><TicketPicker exclude={number} autoFocus onPick={(t) => setMerging(t)} /></div>
            ) : (
              <div className="space-y-3 text-sm">
                <p>Merge <b>{number}</b> into <b>{merging.number}</b>: {merging.title}?</p>
                <ul className="list-disc space-y-1 pl-5 text-mute"><li>{number} is linked as a duplicate and cancelled.</li><li>Its requester is told the work continues on {merging.number}.</li><li>{merging.number} gets an internal note with who raised it and what they said.</li></ul>
                {merge.isError && <p role="alert" className="text-red">{(merge.error as Error).message}</p>}
                <div className="flex justify-end gap-2"><Button onClick={() => setMerging("pick")}>Back</Button><Button variant="primary" disabled={merge.isPending} onClick={() => merge.mutate(merging)}><GitMerge size={15} aria-hidden />{merge.isPending ? "Merging…" : "Merge"}</Button></div>
              </div>
            )}
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
