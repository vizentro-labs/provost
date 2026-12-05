import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useParams } from "react-router-dom";
import { ArrowLeft, Check, Circle, CircleDot, Paperclip, Send, Trash2 } from "lucide-react";
import { api, download, qs, type Page, type Ticket } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useToast } from "@/components/Toast";
import { ago, cn, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { Status } from "@/components/ui/badge";
import { DraftList } from "@/components/DraftList";
import { AttachButton, CommentFiles, DraftChips, fmtSize, useDraftFiles } from "@/components/Files";
import { Loading } from "@/components/ui/page";
import { List } from "@/components/ui/list";

export function MyRequests() {
  const [open, setOpen] = useState(true);
  const q = useQuery({ queryKey: ["my-tickets", open], queryFn: () => api<Page<Ticket>>(`/api/v1/tickets${qs({ requester_id: "me", open: open ? true : undefined, limit: 50 })}`) });
  return (
    <div className="max-w-3xl">
      <h1 className="text-3xl font-semibold">My requests</h1>
      <div className="mt-5"><DraftList /></div>
      <div role="group" aria-label="Filter" className="mt-5 flex gap-4 border-b border-line">
        {[[true, "Open"], [false, "All"]].map(([v, l]) => (
          <button key={String(l)} aria-pressed={open === v} onClick={() => setOpen(v as boolean)} className={cn("-mb-px cursor-pointer border-b-2 pb-2 font-medium", open === v ? "border-navy text-navy" : "border-transparent text-mute hover:text-ink")}>{l as string}</button>
        ))}
      </div>
      {q.isPending && <Loading shape="list" className="mt-5" />}
      {q.data && q.data.data.length === 0 && <p className="mt-5 text-mute">{open ? "You have nothing open." : "You have not sent any requests yet."} <Link className="font-medium text-blue hover:underline" to="/portal">Get help</Link></p>}
      <ul className="mt-2">{q.data?.data.map((t) => (
        <li key={t.id}><Link to={`/portal/t/${t.number}`} className="flex items-baseline gap-4 rounded-xl px-3 py-3 hover:bg-paper">
          <span className="min-w-0 flex-1"><span className="block truncate font-semibold">{t.title}</span><span className="text-sm text-mute">{t.number}</span></span>
          <Status s={t.status} /><span className="w-20 text-right text-sm text-mute">{ago(t.updated_at)}</span>
        </Link></li>
      ))}</ul>
    </div>
  );
}

const STEPS = [
  { id: "sent", label: "Sent" },
  { id: "work", label: "In progress" },
  { id: "done", label: "Resolved" },
  { id: "closed", label: "Closed" },
];
const stepOf = (status: string) => (status === "closed" || status === "cancelled" ? 3 : status === "resolved" ? 2 : status === "new" ? 0 : 1);
const SAYS: Record<string, string> = {
  new: "Waiting for someone to pick it up", open: "Someone is working on it", pending: "Waiting for your reply", resolved: "Marked as resolved. Reply if it is not fixed.",
  closed: "Closed", cancelled: "Cancelled", scheduled: "Scheduled", implementing: "Being carried out", review: "Being reviewed", known_error: "Known problem, being worked on",
};
const size = fmtSize;

type Att = { id: string; filename: string; size_bytes: number; created_at: string; uploader_id: string };
type Ev = { id: string; type: string; actor_id: string | null; data: { from?: string; to?: string; body?: string }; created_at: string };

export function MyRequest() {
  const { number } = useParams();
  const qc = useQueryClient();
  const toast = useToast();
  const { me } = useAuth();
  const flash = (useLocation().state ?? {}) as { sent?: boolean; message?: string };
  const [body, setBody] = useState("");
  const pick = useRef<HTMLInputElement>(null);
  const draft = useDraftFiles(number ?? "");
  const t = useQuery({ queryKey: ["ticket", number], queryFn: () => api<Ticket>(`/api/v1/tickets/${number}`), refetchInterval: 30_000 });
  const comments = useQuery({ queryKey: ["comments", number], queryFn: () => api<{ data: { id: string; author_id: string; body: string; created_at: string; attachments?: { id: string; filename: string; content_type?: string; size_bytes: number }[] }[] }>(`/api/v1/tickets/${number}/comments`), refetchInterval: 30_000 });
  const files = useQuery({ queryKey: ["attachments", number], queryFn: () => api<{ data: Att[] }>(`/api/v1/tickets/${number}/attachments`) });
  const events = useQuery({ queryKey: ["timeline", number], queryFn: () => api<{ data: Ev[] }>(`/api/v1/tickets/${number}/timeline?limit=100`), refetchInterval: 30_000 });
  const reply = useMutation({
    mutationFn: () => api(`/api/v1/tickets/${number}/comments`, { method: "POST", body: { body: body.trim() ? body : undefined, attachment_ids: draft.ids } }),
    onSuccess: () => { toast("Reply sent"); setBody(""); draft.clear(); qc.invalidateQueries({ queryKey: ["comments", number] }); qc.invalidateQueries({ queryKey: ["attachments", number] }); },
  });
  const upload = useMutation({
    mutationFn: async (list: File[]) => { for (const f of list) { const fd = new FormData(); fd.append("file", f); await api(`/api/v1/tickets/${number}/attachments`, { method: "POST", body: fd }); } },
    onSuccess: () => { toast("File added"); qc.invalidateQueries({ queryKey: ["attachments", number] }); },
    onError: (e) => toast((e as Error).message),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api(`/api/v1/attachments/${id}`, { method: "DELETE" }),
    onSuccess: () => { toast("File removed"); qc.invalidateQueries({ queryKey: ["attachments", number] }); },
  });
  if (t.isError) return <p className="text-red">We could not find that request.</p>;
  if (!t.data) return <Loading shape="ticket" />;
  const k = t.data;
  const step = stepOf(k.status);
  const live = !["closed", "cancelled"].includes(k.status);
  const feed = [
    ...(events.data?.data ?? []).filter((e) => e.type !== "ticket.commented" && !(e.type === "ticket.created" && t.data?.description)).map((e) => ({ kind: "event" as const, id: e.id, at: e.created_at, e })),
    ...(comments.data?.data ?? []).map((c) => ({ kind: "comment" as const, id: c.id, at: c.created_at, c })),
  ].sort((a, b) => a.at.localeCompare(b.at));
  return (
    <div className="mx-auto max-w-3xl">
      <Link to="/portal/requests" className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />My requests</Link>
      {flash.sent && (
        <div role="status" className="mb-6 flex gap-3 rounded-xl bg-green-tint p-4 text-green">
          <Check size={20} className="mt-0.5 shrink-0" aria-hidden /><div><p className="font-semibold">Sent</p>{flash.message && <p className="mt-0.5 text-ink">{flash.message}</p>}</div>
        </div>
      )}
      <p className="text-sm text-mute">{k.number}</p>
      <h1 className="text-3xl font-semibold">{k.title}</h1>
      <div className="mt-3 flex flex-wrap items-center gap-3 text-sm"><Status s={k.status} /><span className="text-mute">{SAYS[k.status] ?? k.status}</span><span className="text-mute">· Sent {ago(k.created_at)}</span>{k.submitted_by && k.submitted_by !== k.requester_id && <span className="text-mute">· {k.submitted_by === me?.user?.id ? "Raised by you for someone else" : "Raised for you by a colleague"}</span>}</div>

      <ol aria-label="Progress" className="mt-6 grid grid-cols-4 gap-2">
        {STEPS.map((st, i) => {
          const done = i < step || (i === step && step >= 2), now = i === step;
          return (
            <li key={st.id} aria-current={now ? "step" : undefined} className="flex flex-col gap-1.5">
              <span className={cn("h-1.5 rounded-full", i <= step ? "bg-navy" : "bg-line")} />
              <span className={cn("flex items-center gap-1.5 text-sm", now ? "font-semibold text-ink" : "text-mute")}>{done ? <Check size={14} className="text-green" aria-hidden /> : now ? <CircleDot size={14} className="text-navy" aria-hidden /> : <Circle size={14} aria-hidden />}{st.label}</span>
            </li>
          );
        })}
      </ol>

      {k.resolution && <div className="mt-6 rounded-xl bg-green-tint p-4"><p className="font-semibold text-green">Resolved</p><p className="mt-1 whitespace-pre-wrap">{k.resolution}</p></div>}

      <h2 className="mb-3 mt-8 text-lg font-semibold">Updates</h2>
      <ol className="flex flex-col gap-3">
        {k.description && <li className="ml-auto max-w-[34rem] rounded-2xl bg-tint px-4 py-2.5"><p className="mb-0.5 text-xs text-mute">You, {when(k.created_at)}</p><p className="whitespace-pre-wrap">{k.description}</p></li>}
        {feed.map((x) => x.kind === "event" ? (
        <li key={x.id} className="flex items-center gap-2 text-sm text-mute"><span className="h-2 w-2 shrink-0 rounded-full bg-navy" aria-hidden />
          {x.e.type === "ticket.created" ? "You sent this request" : x.e.type === "ticket.transitioned" ? `Marked ${(x.e.data.to ?? "").replace("_", " ")}` : "Updated"}<span className="ml-auto shrink-0 text-xs">{when(x.at)}</span></li>
      ) : (
        <li key={x.id} className={cn("max-w-[34rem] rounded-2xl px-4 py-2.5", x.c.author_id === me?.user?.id ? "ml-auto bg-tint" : "bg-paper")}>
          <p className="mb-0.5 text-xs text-mute">{x.c.author_id === me?.user?.id ? "You" : "Service desk"}, {when(x.c.created_at)}</p>
          {!(x.c.attachments?.length && x.c.body === "(attached files)") && <p className="whitespace-pre-wrap">{x.c.body}</p>}
          <CommentFiles files={x.c.attachments} />
        </li>
      ))}
      </ol>
      {live && (
        <div className="mt-6">
          <label htmlFor="reply" className="sr-only">Reply</label>
          <Textarea id="reply" name="reply" value={body} onChange={(e) => setBody(e.target.value)} placeholder="Add a reply…" />
          <DraftChips draft={draft} />
          <div className="mt-2 flex items-center gap-2">
            <Button variant="primary" disabled={(!body.trim() && !draft.ids.length) || draft.busy || reply.isPending} onClick={() => reply.mutate()}><Send size={15} aria-hidden />Send reply</Button>
            <AttachButton draft={draft} className="border border-line" />
          </div>
        </div>
      )}

      <h2 className="mb-2 mt-8 text-lg font-semibold">Files</h2>
      <List>
        {files.data?.data.length === 0 && <li className="px-4 py-3 text-mute">No files yet. Screenshots and documents help us solve things faster.</li>}
        {files.data?.data.map((f) => (
          <li key={f.id} className="flex items-center gap-3 px-4 py-2.5">
            <Paperclip size={16} className="shrink-0 text-mute" aria-hidden />
            <button onClick={() => download(`/api/v1/attachments/${f.id}`, f.filename).catch((e) => toast(e.message))} className="min-w-0 flex-1 cursor-pointer truncate text-left font-medium text-blue hover:underline">{f.filename}</button>
            <span className="shrink-0 text-sm text-mute">{size(f.size_bytes)} · {ago(f.created_at)}</span>
            {f.uploader_id === me?.user?.id && live && <button onClick={() => remove.mutate(f.id)} aria-label={`Remove ${f.filename}`} className="grid h-8 w-8 shrink-0 cursor-pointer place-items-center rounded-lg text-mute hover:bg-red-tint hover:text-red"><Trash2 size={15} aria-hidden /></button>}
          </li>
        ))}
      </List>
      {live && <>
        <input ref={pick} type="file" multiple hidden aria-label="Choose files" onChange={(e) => { const l = [...(e.target.files ?? [])]; e.target.value = ""; if (l.length) upload.mutate(l); }} />
        <Button className="mt-3" onClick={() => pick.current?.click()} busy={upload.isPending}><Paperclip size={15} aria-hidden />{upload.isPending ? "Uploading…" : "Add a file"}</Button>
      </>}

    </div>
  );
}
