import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { BookOpen, Bot, Check, ExternalLink, Lock, Network, Paperclip, Send, TriangleAlert, UserRound } from "lucide-react";
import { api, type Ticket } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useUsers } from "@/lib/users";
import { ago, cn, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { KindTile, Priority, Status } from "@/components/ui/badge";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Avatar } from "@/components/Shell";
import { Viewing } from "@/components/Presence";
import { RelatedTickets } from "@/components/Related";
import { TicketAnswers } from "@/components/TicketAnswers";
import { ReplyPicker } from "@/components/Replies";
import { AttachButton, CommentFiles, DraftChips, TicketFiles, useDraftFiles } from "@/components/Files";
import { useToast } from "@/components/Toast";
import { describeEvent } from "@/lib/history";
import { Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { TicketDetails } from "@/components/TicketDetails";

const list = <T,>(r: any): T[] => (Array.isArray(r) ? r : r?.data ?? []);
const fmt = (m: number) => { const a = Math.abs(m); return a >= 2880 ? `${Math.round(a / 1440)}d` : a >= 120 ? `${Math.round(a / 60)}h` : `${a}m`; };

// The ticket's clock: a ring that empties as the due time nears. It is the one place colour escalates (white, amber, red).
function SlaRing({ t }: { t: any }) {
  const start = new Date(t.started_at).getTime(), due = new Date(t.due_at).getTime(), now = Date.now();
  const used = Math.max(0, Math.min(1, (now - start) / Math.max(1, due - start)));
  const done = t.state === "met" || t.state === "met_late";
  const left = Math.round((due - now) / 60000);
  const over = t.state === "breached" || t.state === "met_late" || (!done && left < 0);
  const color = over ? "#ff8a80" : !done && used > 0.8 ? "#ffc266" : "#ffffff";
  const r = 15, c = 2 * Math.PI * r;
  return (
    <div className="flex items-center gap-3" role="img" aria-label={`${t.metric.replace("_", " ")}: ${done ? t.state : over ? "overdue" : fmt(left) + " left"}`}>
      <svg width="40" height="40" viewBox="0 0 40 40" aria-hidden>
        <circle cx="20" cy="20" r={r} fill="none" stroke="rgb(255 255 255 / .18)" strokeWidth="4" />
        <circle cx="20" cy="20" r={r} fill="none" stroke={color} strokeWidth="4" strokeLinecap="round" strokeDasharray={c} strokeDashoffset={c * (done ? 0 : used)} transform="rotate(-90 20 20)" />
      </svg>
      <div className="leading-tight">
        <div className="text-xs text-white/90">{t.metric.replace("_", " ")}</div>
        <div className="text-sm font-semibold" style={{ color }}>{done ? t.state.replace("_", " ") : over ? `${fmt(left)} overdue` : `${fmt(left)} left`}</div>
      </div>
    </div>
  );
}

export function TicketPanel({ number, full }: { number: string; full?: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [confirmCancel, setConfirmCancel] = useState(false);
  const { me } = useAuth();
  const user = useUsers();
  const [note, setNote] = useState("");
  const [internal, setInternal] = useState(false);
  const [resolving, setResolving] = useState(false);
  const [resolution, setResolution] = useState("");
  const [err, setErr] = useState("");
  const draft = useDraftFiles(number);

  const t = useQuery({ queryKey: ["ticket", number], queryFn: () => api<Ticket>(`/api/v1/tickets/${number}`) });
  const comments = useQuery({ queryKey: ["comments", number], queryFn: () => api(`/api/v1/tickets/${number}/comments`) });
  const timeline = useQuery({ queryKey: ["timeline", number], queryFn: () => api(`/api/v1/tickets/${number}/timeline`) });
  const sla = useQuery({ queryKey: ["sla", number], queryFn: () => api(`/api/v1/tickets/${number}/sla`) });
  const kb = useQuery({ queryKey: ["kb-suggest", number], queryFn: () => api(`/api/v1/tickets/${number}/kb/suggest`), retry: false });

  const refresh = () => { ["ticket", "comments", "timeline", "sla"].forEach((k) => qc.invalidateQueries({ queryKey: [k, number] })); qc.invalidateQueries({ queryKey: ["tickets"] }); qc.invalidateQueries({ queryKey: ["stats"] }); };
  const comment = useMutation({
    mutationFn: () => api(`/api/v1/tickets/${number}/comments`, { method: "POST", body: { body: note.trim() ? note : undefined, internal, attachment_ids: draft.ids } }),
    onSuccess: () => { toast(internal ? "Note saved" : "Reply sent"); setNote(""); setErr(""); draft.clear(); qc.invalidateQueries({ queryKey: ["attachments", number] }); refresh(); }, onError: (e: Error) => setErr(e.message),
  });
  const move = useMutation({
    mutationFn: (v: { to: string; resolution?: string }) => api(`/api/v1/tickets/${number}/transitions`, { method: "POST", body: v }),
    onSuccess: (_d, v) => { toast(v.to === "resolved" ? `${number} resolved` : `${number} marked ${v.to.replace("_", " ")}`); setResolving(false); setConfirmCancel(false); setResolution(""); setErr(""); refresh(); }, onError: (e: Error) => setErr(e.message),
  });
  const take = useMutation({
    mutationFn: () => api(`/api/v1/tickets/${number}`, { method: "PATCH", body: { assignee_id: me?.user?.id }, headers: { "If-Match": `"${t.data?.version}"` } }),
    onSuccess: () => { toast(`Took ${number}`); refresh(); }, onError: (e: Error) => setErr(e.message),
  });

  if (t.isPending) return <Loading label="Loading ticket…" shape="ticket" className="p-6" />;
  if (t.isError) return <p className="p-6 text-red">{(t.error as Error).message}</p>;
  const k = t.data;
  const articles = list<any>(kb.data).slice(0, 3);
  const assignee = user(k.assignee_id);
  const timers = list<any>(sla.data);

  const log = [
    ...list<any>(comments.data).map((c) => ({ id: c.id, at: c.created_at, kind: "comment" as const, c })),
    ...list<any>(timeline.data).filter((e) => !/comment/.test(String(e.type))).map((e) => ({ id: e.id, at: e.created_at, kind: "event" as const, e })),
  ].sort((a, b) => a.at.localeCompare(b.at));

  return (
    <div className="flex flex-col">
      <header className="on-navy surface-navy px-6 pb-5 pt-5 text-white">
        <div className="mb-3 flex items-center gap-2 text-sm text-white/90">
          <KindTile kind={k.kind} className="h-7 w-7 bg-white/12 text-white" />
          <span className="font-semibold">{k.number}</span>
          {!full && <Link to={`/ticket/${k.number}`} className="ml-auto flex items-center gap-1 hover:text-white"><ExternalLink size={14} aria-hidden />Full page</Link>}
        </div>
        <h2 className="text-[22px] font-semibold leading-tight text-balance">{k.title}</h2>
        <Viewing number={number} />
        <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2 text-sm">
          <Status s={k.status} className="!bg-white !text-navy" />
          <span className="inline-flex"><Priority p={k.priority} className="!text-white" /></span>
          <span className="flex items-center gap-1.5 text-white/90"><UserRound size={14} aria-hidden />{assignee?.name ?? (k.assignee_id ? "Assigned" : "Unassigned")}</span>
          <span className="text-white/80">Opened {ago(k.created_at)}</span>
        </div>
        {timers.length > 0 && <div className="mt-4 flex flex-wrap gap-x-8 gap-y-3">{timers.map((s) => <SlaRing key={s.metric} t={s} />)}</div>}
        <div className="mt-4 flex flex-wrap items-center gap-2">
          {k.transitions?.map((to) => to === "resolved"
            ? <Button key={to} variant="solidOnNavy" onClick={() => setResolving(true)}><Check size={16} aria-hidden />Resolve</Button>
            : <Button key={to} variant="onNavy" onClick={() => (to === "cancelled" ? setConfirmCancel(true) : move.mutate({ to }))} disabled={move.isPending}>Mark {to.replace("_", " ")}</Button>)}
          {!k.assignee_id && <Button variant="onNavy" onClick={() => take.mutate()} disabled={take.isPending}><UserRound size={16} aria-hidden />Take it</Button>}
          {k.ci_id && <Button variant="onNavy" asChild><Link to={`/cmdb/${k.ci_id}`}><Network size={16} aria-hidden />Impact</Link></Button>}
          {err && !resolving && <span role="alert" className="text-sm text-[#ffb4ab]">{err}</span>}
        </div>
      </header>

      <div className={cn("px-6 py-6", full && "grid gap-7 lg:grid-cols-[minmax(0,1fr)_16rem] lg:items-start")}>
        {full && <TicketDetails t={k} />}
        <div className="flex min-w-0 flex-col gap-7">
        {k.description && <p className="max-w-[68ch] whitespace-pre-wrap text-[15px] leading-relaxed">{k.description}</p>}
        {k.resolution && (
          <div className="flex gap-3 rounded-xl bg-green-tint p-4 text-green"><Check size={18} className="mt-0.5 shrink-0" aria-hidden />
            <div><div className="font-semibold">Resolved</div><p className="max-w-[68ch] whitespace-pre-wrap text-ink">{k.resolution}</p></div></div>
        )}

        <TicketAnswers custom={k.custom} />

        {articles.length > 0 && (
          <div>
            <h3 className="mb-2 flex items-center gap-2 text-base font-semibold"><BookOpen size={16} className="text-navy" aria-hidden />Articles that may help</h3>
            <ul className="flex flex-col gap-1">{articles.map((a) => <li key={a.id}><Link className="font-medium text-blue underline-offset-2 hover:underline" to={`/knowledge/${a.slug}`}>{a.title}</Link></li>)}</ul>
          </div>
        )}

        <div>
          <h3 className="mb-3 text-base font-semibold">Activity</h3>
          <ol className="flex flex-col gap-4">
            {log.map((x) => {
              if (x.kind === "event") return <li key={x.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 pl-1 text-sm text-mute"><span className="grid h-6 w-6 place-items-center"><span className="h-2 w-2 rounded-full bg-line ring-4 ring-white" /></span>{x.e.type === "ticket.attachment_added" ? <span className="flex min-w-0 items-center gap-1.5"><Paperclip size={14} aria-hidden /><span className="truncate">{describeEvent(x.e, (id) => user(id)?.name)}</span></span> : x.e.type === "ticket.sla_breached" ? <span className="flex min-w-0 items-center gap-1.5 text-red"><TriangleAlert size={14} aria-hidden />{describeEvent(x.e, (id) => user(id)?.name)}</span> : <span className="min-w-0 flex-1 basis-48 text-pretty">{describeEvent(x.e, (id) => user(id)?.name)}</span>}<span className="ml-auto text-xs">{when(x.at)}</span></li>;
              const a = user(x.c.author_id), agent = a?.kind && a.kind !== "human";
              const mine = x.c.author_id === me?.user?.id;
              return (
                <li key={x.id} className="flex gap-3">
                  <Avatar name={a?.name ?? a?.email ?? "?"} className={agent ? "bg-navy text-white" : ""} />
                  <div className={cn("min-w-0 max-w-[68ch] flex-1 rounded-2xl rounded-tl-md px-4 py-2.5", x.c.internal ? "bg-amber-tint" : mine ? "bg-tint" : "bg-paper")}>
                    <div className="mb-0.5 flex items-center gap-2 text-sm">
                      <span className="font-semibold">{mine ? "You" : a?.name ?? "Someone"}</span>
                      {agent && <span className="inline-flex items-center gap-1 rounded bg-navy px-1.5 text-xs font-semibold text-white"><Bot size={12} aria-hidden />AI agent</span>}
                      {x.c.internal && <span className="inline-flex items-center gap-1 text-xs font-semibold text-amber"><Lock size={12} aria-hidden />Internal note</span>}
                      <span className="ml-auto text-xs text-mute">{ago(x.at)}</span>
                    </div>
                    {!(x.c.attachments?.length && x.c.body === "(attached files)") && <p className="whitespace-pre-wrap">{x.c.body}</p>}
                    <CommentFiles files={x.c.attachments} />
                  </div>
                </li>
              );
            })}
          </ol>
          <div className="mt-5 rounded-2xl border border-line p-3 focus-within:border-blue">
            <label htmlFor="note" className="sr-only">Comment</label>
            <Textarea id="note" value={note} onChange={(e) => setNote(e.target.value)} placeholder={internal ? "Write a note only your team can see…" : "Reply to the requester…"} name="comment" className="min-h-16 border-0 px-1 focus-visible:outline-none" />
            <DraftChips draft={draft} />
            <div className="mt-1 flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-3">
                <AttachButton draft={draft} />
                <ReplyPicker current={note} fillWith={{ requester: user(k.requester_id)?.name?.split(" ")[0] ?? "there", number: k.number, agent: me?.user?.name?.split(" ")[0] ?? "" }} onInsert={(t) => setNote((n) => (n.trim() ? n.replace(/\s*$/, "\n\n") + t : t))} />
                <label className="flex cursor-pointer items-center gap-2 text-sm text-mute"><Checkbox checked={internal} onChange={(e) => setInternal(e.target.checked)} /><Lock size={14} aria-hidden />Internal note</label>
              </div>
              <Button variant="primary" disabled={(!note.trim() && !draft.ids.length) || draft.busy || comment.isPending} onClick={() => comment.mutate()}><Send size={15} aria-hidden />{internal ? "Save note" : "Send reply"}</Button>
            </div>
          </div>
        </div>

        <RelatedTickets number={number} status={k.status} onChanged={refresh} />

        <TicketFiles number={number} who={me?.user?.id} canAdd={!["closed", "cancelled"].includes(k.status)} canRemove nameOf={(id) => user(id)?.name} />
        </div>
      </div>

      <Dialog open={confirmCancel} onOpenChange={setConfirmCancel}>
        <DialogContent title={`Cancel ${k.number}?`}>
          <p className="text-mute">The requester is told it was cancelled. You can reopen it later if you need to.</p>
          {err && <p role="alert" className="mt-2 text-sm text-red">{err}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setConfirmCancel(false)}>Keep ticket</Button>
            <Button variant="danger" disabled={move.isPending} onClick={() => move.mutate({ to: "cancelled" })}>Cancel ticket</Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={resolving} onOpenChange={setResolving}>
        <DialogContent title={`Resolve ${k.number}`}>
          <label htmlFor="res" className="mb-1.5 block text-sm font-medium">What fixed it?</label>
          <Textarea id="res" value={resolution} onChange={(e) => setResolution(e.target.value)} />
          {err && <p role="alert" className="mt-2 text-sm text-red">{err}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setResolving(false)}>Cancel</Button>
            <Button variant="primary" disabled={!resolution.trim() || move.isPending} onClick={() => move.mutate({ to: "resolved", resolution })}><Check size={16} aria-hidden />Resolve ticket</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
