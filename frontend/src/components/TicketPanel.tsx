import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation } from "react-router-dom";
import { AlarmClockOff, ArrowUpRight, BookOpen, Bot, Check, Hand, Link2, Lock, Maximize2, Network, Paperclip, Send, X } from "lucide-react";
import { api, type Ticket } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useUsers } from "@/lib/users";
import { ago, cn, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { Kind, Priority, Status, Tag } from "@/components/ui/badge";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Tab, TabCount, TabList, TabPanel, Tabs } from "@/components/ui/tabs";
import { Avatar } from "@/components/AppHeader";
import { Viewing } from "@/components/Presence";
import { RelatedTickets } from "@/components/Related";
import { TicketAnswers } from "@/components/TicketAnswers";
import { ReplyPicker } from "@/components/Replies";
import { AttachButton, CommentFiles, DraftChips, TicketFiles, useDraftFiles } from "@/components/Files";
import { useToast } from "@/components/Toast";
import { describeEvent } from "@/lib/history";
import { Loading } from "@/components/ui/page";
import { TicketDetails } from "@/components/TicketDetails";
import { TicketApprovals } from "@/components/TicketApprovals";

const list = <T,>(r: any): T[] => (Array.isArray(r) ? r : r?.data ?? []);
const fmt = (m: number) => { const a = Math.abs(m); return a >= 2880 ? `${Math.round(a / 1440)}d` : a >= 120 ? `${Math.floor(a / 60)}h ${a % 60 ? `${a % 60}m` : ""}`.trim() : `${a}m`; };
const hhmm = (t: number) => { const d = new Date(t), same = d.toDateString() === new Date().toDateString(); return d.toLocaleString([], same ? { hour: "2-digit", minute: "2-digit", hour12: false } : { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }); };
const metricName = (m: string) => { const t = m.replace(/_/g, " "); return t.charAt(0).toUpperCase() + t.slice(1); };

type Timer = { metric: string; started_at: string; due_at: string; paused_at?: string | null; met_at?: string | null; breached_at?: string | null; state: string };
type Dot = { at: number; tone: "requester" | "staff" | "agent" | "bad"; label: string };

/** What a timer says in words: the meaning never depends on the drawing. */
function timerWords(s: Timer) {
  const due = new Date(s.due_at).getTime(), left = Math.round((due - Date.now()) / 60000);
  if (s.state === "met") return { text: "Met", tone: "text-green" };
  if (s.state === "met_late") return { text: `Met ${fmt(Math.round((new Date(s.met_at ?? s.due_at).getTime() - due) / 60000))} late`, tone: "text-amber" };
  if (s.state === "paused") return { text: "Paused", tone: "text-mute" };
  if (s.state === "breached" || left < 0) return { text: `${fmt(left)} past target`, tone: "text-red" };
  return { text: `${fmt(left)} left`, tone: left < 60 ? "text-amber" : "text-ink" };
}

// The ticket's clock: one horizontal axis from when it was opened to now (or the last target), with a lane per
// target and a lane of who acted when. It repeats the queue's axis, opened up to the ticket's own lifetime.
function Clock({ opened, timers, dots }: { opened: number; timers: Timer[]; dots: Dot[] }) {
  const now = Date.now();
  const end = Math.max(now, ...timers.map((s) => new Date(s.due_at).getTime()));
  const span = Math.max(60_000, end - opened);
  const x = (t: number) => `${Math.max(0, Math.min(100, ((t - opened) / span) * 100))}%`;
  const worst = timers.find((s) => s.state === "breached" || (s.state === "running" && new Date(s.due_at).getTime() < now));
  const toneOf = { requester: "bg-mute", staff: "bg-ink", agent: "bg-violet", bad: "bg-red" } as const;
  return (
    <section aria-label="Time on this ticket" className="border-b border-line px-5 py-3.5">
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <h3 className="font-semibold">Time on this ticket</h3>
        {worst ? <span className="flex items-center gap-1.5 font-semibold text-red"><AlarmClockOff size={14} aria-hidden />{metricName(worst.metric)} {timerWords(worst).text}</span>
          : timers[0] && <span className={cn("font-semibold", timerWords(timers[0]).tone)}>{metricName(timers[0].metric)} {timerWords(timers[0]).text}</span>}
      </div>
      {timers.map((s) => {
        const start = new Date(s.started_at).getTime(), due = new Date(s.due_at).getTime();
        const stop = s.met_at ? new Date(s.met_at).getTime() : s.paused_at ? new Date(s.paused_at).getTime() : now;
        const w = timerWords(s);
        return (
          <div key={s.metric} className="grid h-6 grid-cols-[84px_minmax(0,1fr)_96px] items-center gap-2.5">
            <span className="text-xs text-mute">{metricName(s.metric)}</span>
            <div className="relative h-full" aria-hidden>
              <span className="absolute inset-x-0 top-1/2 h-px bg-line" />
              <span className="absolute top-[calc(50%-4px)] h-2 rounded-[1px] bg-[#9fb6ee]" style={{ left: x(start), width: `calc(${x(Math.min(stop, due))} - ${x(start)})` }} />
              {stop > due && <span className="absolute top-[calc(50%-4px)] h-2 bg-red" style={{ left: x(due), width: `calc(${x(stop)} - ${x(due)})` }} />}
              <span className="absolute top-0.5 h-5 w-0.5 bg-ink" style={{ left: x(due) }} />
              <span className="absolute -bottom-0.5 -top-0.5 w-px bg-blue" style={{ left: x(now) }} />
            </div>
            <span className={cn("text-right text-xs font-semibold", w.tone)}>{w.text}</span>
          </div>
        );
      })}
      <div className="grid h-6 grid-cols-[84px_minmax(0,1fr)_96px] items-center gap-2.5">
        <span className="text-xs text-mute">Activity</span>
        <div className="relative h-full">
          <span className="absolute inset-x-0 top-1/2 h-px bg-line" aria-hidden />
          {dots.map((d, i) => <span key={i} title={`${d.label} · ${hhmm(d.at)}`} className={cn("absolute top-[calc(50%-5px)] h-2.5 w-2.5 -translate-x-1/2 rounded-full ring-2 ring-white", toneOf[d.tone])} style={{ left: x(d.at) }} />)}
          <span className="absolute -bottom-0.5 -top-0.5 w-px bg-blue" style={{ left: x(now) }} aria-hidden />
        </div>
        <span />
      </div>
      <div className="grid grid-cols-[84px_minmax(0,1fr)_96px] gap-2.5 text-[11px] text-faint">
        <span /><div className="flex justify-between"><span>{hhmm(opened)} opened</span><span>{end > now + 60_000 ? `${hhmm(end)} target` : `${hhmm(now)} now`}</span></div><span />
      </div>
      <div className="mt-1.5 flex flex-wrap gap-x-3.5 gap-y-1 text-[11.5px] text-mute">
        {(["requester", "staff", "agent", "bad"] as const).map((k) => <span key={k} className="flex items-center gap-1.5"><i className={cn("inline-block h-2 w-2 rounded-full", toneOf[k])} />{{ requester: "Requester", staff: "Staff", agent: "AI agent", bad: "Target missed" }[k]}</span>)}
      </div>
    </section>
  );
}

export function TicketPanel({ number, full }: { number: string; full?: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const loc = useLocation();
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
  const approvals = useQuery({ queryKey: ["ticket-approvals", number], queryFn: () => api<{ data: { status: string }[] }>(`/api/v1/tickets/${number}/approvals`), retry: false });
  const sla = useQuery({ queryKey: ["sla", number], queryFn: () => api(`/api/v1/tickets/${number}/sla`) });
  const kb = useQuery({ queryKey: ["kb-suggest", number], queryFn: () => api(`/api/v1/tickets/${number}/kb/suggest`), retry: false });
  const teams = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: { id: string; name: string }[] }>("/api/v1/teams"), retry: false });

  const refresh = () => { ["ticket", "comments", "timeline", "sla"].forEach((k) => qc.invalidateQueries({ queryKey: [k, number] })); qc.invalidateQueries({ queryKey: ["tickets"] }); qc.invalidateQueries({ queryKey: ["queue"] }); qc.invalidateQueries({ queryKey: ["queue-count"] }); qc.invalidateQueries({ queryKey: ["stats"] }); };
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

  if (t.isPending) return <Loading label="Loading ticket…" shape="ticket" className="p-5" />;
  if (t.isError) return <p className="p-5 text-red">{(t.error as Error).message}</p>;
  const k = t.data;
  const articles = list<any>(kb.data).slice(0, 3);
  const assignee = user(k.assignee_id);
  const requester = user(k.requester_id);
  const timers = list<Timer>(sla.data);
  const team = teams.data?.data.find((x) => x.id === k.team_id)?.name;
  const back = loc.pathname.replace(/\/[A-Z]+-\d+$/, "") + loc.search;

  const log = [
    ...list<any>(comments.data).map((c) => ({ id: c.id, at: c.created_at as string, kind: "comment" as const, c })),
    ...list<any>(timeline.data).filter((e) => !/comment/.test(String(e.type)) && !(k.description && e.type === "ticket.created")).map((e) => ({ id: e.id, at: e.created_at as string, kind: "event" as const, e })),
  ].sort((a, b) => a.at.localeCompare(b.at));
  const dots: Dot[] = [
    { at: new Date(k.created_at).getTime(), tone: "requester", label: "Opened" },
    ...log.map((x): Dot => {
      if (x.kind === "event") return { at: new Date(x.at).getTime(), tone: x.e.type === "ticket.sla_breached" ? "bad" : "staff", label: describeEvent(x.e, (id) => user(id)?.name) };
      const a = user(x.c.author_id);
      return { at: new Date(x.at).getTime(), tone: a?.kind && a.kind !== "human" ? "agent" : x.c.author_id === k.requester_id ? "requester" : "staff", label: `${a?.name ?? "Someone"} ${x.c.internal ? "added a note" : "replied"}` };
    }),
  ];
  const others = (k.transitions ?? []).filter((to) => to !== "resolved");
  const firstName = requester?.name?.split(" ")[0];

  const conversation = (
    <>
      <ol className="flex flex-col gap-3.5 px-5 py-4">
        {k.description && (
          <li className="grid grid-cols-[24px_minmax(0,1fr)] gap-2.5">
            <Avatar name={requester?.name ?? requester?.email ?? "?"} />
            <div className="min-w-0">
              <div className="flex items-center gap-2 text-[12.5px]"><b className="font-semibold">{requester?.name ?? "Requester"}</b><span className="text-mute">raised this ticket</span><time className="ml-auto text-xs text-faint">{when(k.created_at)}</time></div>
              <p className="mt-0.5 max-w-[68ch] whitespace-pre-wrap leading-relaxed">{k.description}</p>
            </div>
          </li>
        )}
        {log.map((x) => {
          if (x.kind === "event") {
            const bad = x.e.type === "ticket.sla_breached", file = x.e.type === "ticket.attachment_added";
            return (
              <li key={x.id} className={cn("flex items-start gap-2 pl-[34px] text-[12.5px]", bad ? "font-medium text-red" : "text-mute")}>
                {bad ? <AlarmClockOff size={14} className="mt-px shrink-0" aria-hidden /> : file ? <Paperclip size={14} className="mt-px shrink-0" aria-hidden /> : <Link2 size={14} className="mt-px shrink-0 opacity-0" aria-hidden />}
                <span className="min-w-0 flex-1 text-pretty">{describeEvent(x.e, (id) => user(id)?.name)}</span>
                <time className="shrink-0 text-xs text-faint">{when(x.at)}</time>
              </li>
            );
          }
          const a = user(x.c.author_id), agent = a?.kind && a.kind !== "human";
          const mine = x.c.author_id === me?.user?.id;
          return (
            <li key={x.id} className="grid grid-cols-[24px_minmax(0,1fr)] gap-2.5">
              <Avatar name={a?.name ?? a?.email ?? "?"} className={agent ? "rounded-md bg-violet-tint text-violet" : ""} />
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px]">
                  <b className="font-semibold">{mine ? "You" : a?.name ?? "Someone"}</b>
                  {agent && <Tag tone="agent"><Bot aria-hidden />AI agent</Tag>}
                  {x.c.internal && <Tag className="border-[#f2cf9b] bg-white text-amber"><Lock aria-hidden />Internal</Tag>}
                  <time className="ml-auto text-xs text-faint">{ago(x.at)}</time>
                </div>
                <div className={cn("mt-1 max-w-[68ch] rounded-md", x.c.internal ? "bg-amber-tint px-3 py-2" : agent ? "bg-violet-tint px-3 py-2" : "")}>
                  {!(x.c.attachments?.length && x.c.body === "(attached files)") && <p className="whitespace-pre-wrap leading-relaxed">{x.c.body}</p>}
                  <CommentFiles files={x.c.attachments} />
                </div>
              </div>
            </li>
          );
        })}
      </ol>
      <div className="mx-5 mb-5 rounded-lg border border-line focus-within:border-blue">
        <div className="flex gap-0.5 px-1.5 pt-1.5" role="radiogroup" aria-label="Who sees this">
          {[false, true].map((v) => (
            <button key={String(v)} type="button" role="radio" aria-checked={internal === v} onClick={() => setInternal(v)}
              className={cn("flex h-7 cursor-pointer items-center gap-1.5 rounded px-2.5 font-medium", internal === v ? "bg-paper font-semibold text-ink" : "text-mute hover:text-ink")}>
              {v ? <><Lock size={13} aria-hidden />Internal note</> : <>Reply{firstName ? ` to ${firstName}` : ""}</>}
            </button>
          ))}
        </div>
        <label htmlFor="note" className="sr-only">{internal ? "Internal note" : "Reply"}</label>
        <Textarea id="note" value={note} onChange={(e) => setNote(e.target.value)} name="comment"
          onKeyDown={(e) => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && (note.trim() || draft.ids.length) && !comment.isPending) comment.mutate(); }}
          placeholder={internal ? "Write a note only your team can see…" : "Write a reply…"} className={cn("min-h-16 border-0 px-3 hover:border-0 focus-visible:outline-none", internal && "bg-amber-tint/40")} />
        <DraftChips draft={draft} />
        <div className="flex flex-wrap items-center gap-2 border-t border-line-soft px-1.5 py-1.5">
          <AttachButton draft={draft} />
          <ReplyPicker current={note} fillWith={{ requester: firstName ?? "there", number: k.number, agent: me?.user?.name?.split(" ")[0] ?? "" }} onInsert={(t) => setNote((n) => (n.trim() ? n.replace(/\s*$/, "\n\n") + t : t))} />
          <span className="ml-auto hidden text-xs text-mute sm:block">Ctrl Enter to send</span>
          <Button variant="primary" size="sm" disabled={(!note.trim() && !draft.ids.length) || draft.busy || comment.isPending} onClick={() => comment.mutate()}><Send size={13} aria-hidden />{internal ? "Save note" : "Send reply"}</Button>
        </div>
      </div>
    </>
  );

  return (
    <div className="flex min-h-full flex-col bg-white">
      <div className="flex h-11 shrink-0 items-center gap-2 border-b border-line pl-5 pr-2.5 text-mute">
        <span className="text-[12.5px] font-semibold text-ink">{k.number}</span>
        <button type="button" aria-label="Copy link to this ticket" title="Copy link" className="grid h-7 w-7 cursor-pointer place-items-center rounded-md hover:bg-paper hover:text-ink"
          onClick={() => { navigator.clipboard?.writeText(`${location.origin}/ticket/${k.number}`); toast("Link copied"); }}><Link2 size={14} aria-hidden /></button>
        <span className="ml-auto" />
        <Viewing number={number} />
        {!full && <Link to={`/ticket/${k.number}`} aria-label="Open full page" title="Open full page" className="grid h-7 w-7 place-items-center rounded-md hover:bg-paper hover:text-ink"><Maximize2 size={14} aria-hidden /></Link>}
        {!full && <Link to={back} aria-label="Close ticket" title="Close" className="grid h-7 w-7 place-items-center rounded-md hover:bg-paper hover:text-ink"><X size={15} aria-hidden /></Link>}
      </div>

      <header className="px-5 pb-3.5 pt-4">
        <Kind kind={k.kind} />
        <h2 className="mb-3 mt-1.5 text-xl font-bold leading-tight tracking-[-0.02em] text-balance">{k.title}</h2>
        <div className="flex flex-wrap items-center gap-1.5">
          {!k.assignee_id && <Button variant="primary" size="sm" onClick={() => take.mutate()} busy={take.isPending}><Hand size={13} aria-hidden />Take it</Button>}
          {k.transitions?.includes("resolved") && <Button size="sm" variant={k.assignee_id ? "primary" : "outline"} onClick={() => setResolving(true)}><Check size={13} aria-hidden />Resolve</Button>}
          {others.map((to) => <Button key={to} size="sm" onClick={() => (to === "cancelled" ? setConfirmCancel(true) : move.mutate({ to }))} disabled={move.isPending}>{to === "cancelled" ? "Cancel ticket" : `Mark ${to.replace("_", " ")}`}</Button>)}
          {k.ci_id && <Button size="sm" asChild><Link to={`/cmdb/${k.ci_id}`}><Network size={13} aria-hidden />Impact</Link></Button>}
          {err && !resolving && !confirmCancel && <span role="alert" className="text-[12.5px] text-red">{err}</span>}
        </div>
      </header>

      <dl className="grid grid-cols-2 border-y border-line sm:grid-cols-4">
        {([["Status", <Status s={k.status} />], ["Priority", <Priority p={k.priority} />], ["Team", team ?? <span className="text-mute">No team</span>], ["Assignee", assignee?.name ?? (k.assignee_id ? "Assigned" : <span className="text-mute">Unassigned</span>)]] as [string, React.ReactNode][]).map(([label, v], i) => (
          <div key={label} className={cn("min-w-0 px-5 py-2.5", i % 4 !== 3 && "sm:border-r sm:border-line-soft")}>
            <dt className="mb-0.5 text-[11.5px] text-mute">{label}</dt>
            <dd className="truncate font-medium">{v}</dd>
          </div>
        ))}
      </dl>

      {timers.length > 0 && <Clock opened={new Date(k.created_at).getTime()} timers={timers} dots={dots} />}

      {k.resolution && (
        <div className="mx-5 mt-4 flex gap-2.5 rounded-md bg-green-tint px-3.5 py-2.5 text-green"><Check size={16} className="mt-0.5 shrink-0" aria-hidden />
          <div><div className="font-semibold">Resolved</div><p className="max-w-[68ch] whitespace-pre-wrap text-ink">{k.resolution}</p></div></div>
      )}

      <div className={cn(full && "lg:grid lg:grid-cols-[minmax(0,1fr)_17rem] lg:items-start")}>
        {full && <div className="px-5 pt-4 lg:order-last lg:pl-0"><TicketDetails t={k} /></div>}
        <Tabs className="min-w-0">
          <TabList aria-label="Ticket sections" className="px-5">
            <Tab id="conversation">Conversation<TabCount n={list<any>(comments.data).length} /></Tab>
            <Tab id="details">Details</Tab>
            <Tab id="related">Related</Tab>
            <Tab id="approvals">Approvals<TabCount n={(approvals.data?.data ?? []).filter((a) => a.status === "pending").length} /></Tab>
            <Tab id="files">Files</Tab>
          </TabList>
          <TabPanel id="conversation">{conversation}</TabPanel>
          <TabPanel id="details" className="flex flex-col gap-5 px-5 py-4">
            <TicketAnswers custom={k.custom} />
            {articles.length > 0 && (
              <div>
                <h3 className="mb-1.5 flex items-center gap-2 font-semibold"><BookOpen size={14} className="text-mute" aria-hidden />Articles that may help</h3>
                <ul className="flex flex-col gap-1">{articles.map((a) => <li key={a.id}><Link className="font-medium text-blue underline-offset-2 hover:underline" to={`/knowledge/${a.slug}`}>{a.title}<ArrowUpRight size={12} className="ml-0.5 inline" aria-hidden /></Link></li>)}</ul>
              </div>
            )}
            {!full && <TicketDetails t={k} />}
            {!k.custom && !articles.length && <p className="text-mute">No form answers or suggested articles for this ticket.</p>}
          </TabPanel>
          <TabPanel id="related" className="px-5 py-4"><RelatedTickets number={number} status={k.status} onChanged={refresh} /></TabPanel>
          <TabPanel id="approvals" className="px-5 py-4"><TicketApprovals number={number} requesterId={k.requester_id} closed={["closed", "cancelled"].includes(k.status)} /></TabPanel>
          <TabPanel id="files" className="px-5 py-4"><TicketFiles number={number} who={me?.user?.id} canAdd={!["closed", "cancelled"].includes(k.status)} canRemove nameOf={(id) => user(id)?.name} /></TabPanel>
        </Tabs>
      </div>

      <Dialog open={confirmCancel} onOpenChange={setConfirmCancel}>
        <DialogContent title={`Cancel ${k.number}?`}>
          <p className="text-mute">The requester is told it was cancelled. You can reopen it later if you need to.</p>
          {err && <p role="alert" className="mt-2 text-red">{err}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setConfirmCancel(false)}>Keep ticket</Button>
            <Button variant="danger" disabled={move.isPending} onClick={() => move.mutate({ to: "cancelled" })}>Cancel ticket</Button>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={resolving} onOpenChange={setResolving}>
        <DialogContent title={`Resolve ${k.number}`}>
          <label htmlFor="res" className="mb-1.5 block font-medium">What fixed it?</label>
          <Textarea id="res" value={resolution} onChange={(e) => setResolution(e.target.value)} />
          {err && <p role="alert" className="mt-2 text-red">{err}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setResolving(false)}>Cancel</Button>
            <Button variant="primary" disabled={!resolution.trim() || move.isPending} onClick={() => move.mutate({ to: "resolved", resolution })}><Check size={14} aria-hidden />Resolve ticket</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
