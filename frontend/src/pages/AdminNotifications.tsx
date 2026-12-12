import { useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Copy, Plus, Send, Trash2, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Tag } from "@/components/ui/badge";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { when } from "@/lib/utils";
import { PageHeader, EmptyState } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";

type Channel = { id: string; name: string; type: string; url_host: string; events: string[]; active: boolean };
type Hook = { id: string; url: string; events: string[]; active: boolean; created_at: string };

const EVENTS: [string, string][] = [
  ["ticket.created", "A ticket is created"],
  ["ticket.commented", "A public reply is added"],
  ["ticket.transitioned", "A ticket changes status"],
  ["ticket.updated", "A ticket is edited"],
  ["ticket.sla_warning", "An SLA target is three quarters used"],
  ["ticket.sla_breached", "An SLA target is missed"],
];
const ALL = "ticket.*";

const TYPES: Record<string, { label: string; field: string; placeholder: string; help: string }> = {
  slack: { label: "Slack", field: "Incoming webhook URL", placeholder: "https://hooks.slack.com/services/…", help: "In Slack, create an app, turn on Incoming Webhooks and add one to the channel you want." },
  teams: { label: "Microsoft Teams", field: "Workflow webhook URL", placeholder: "https://…logic.azure.com/…", help: "In Teams, open the channel’s Workflows and use “Post to a channel when a webhook request is received”." },
  discord: { label: "Discord", field: "Webhook URL", placeholder: "https://discord.com/api/webhooks/…", help: "In Discord, open the channel’s Integrations, choose Webhooks, create one and copy its URL." },
  email: { label: "Email", field: "Addresses, separated by commas", placeholder: "oncall@example.com, lead@example.com", help: "One message to everyone listed, such as a shared inbox or an on-call list. Needs a mail relay on the server." },
};

function EventPicker({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const all = value.includes(ALL);
  return (
    <fieldset>
      <legend className="mb-1 text-sm font-semibold">Send a message when</legend>
      <label className="flex min-h-9 cursor-pointer items-center gap-2 text-sm">
        <Checkbox checked={all} onChange={(e) => onChange(e.target.checked ? [ALL] : ["ticket.created"])} className="h-4 w-4 accent-navy" />Anything happens to a ticket
      </label>
      {!all && EVENTS.map(([v, l]) => (
        <label key={v} className="flex min-h-9 cursor-pointer items-center gap-2 pl-6 text-sm">
          <Checkbox checked={value.includes(v)} onChange={(e) => onChange(e.target.checked ? [...value, v] : value.filter((x) => x !== v))} className="h-4 w-4 accent-navy" />{l}
        </label>
      ))}
    </fieldset>
  );
}

function ChannelForm({ onDone }: { onDone: () => void }) {
  const [type, setType] = useState("slack");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<string[]>(["ticket.created", "ticket.sla_breached"]);
  const qc = useQueryClient();
  const toast = useToast();
  const t = TYPES[type];
  const mail = useQuery({ queryKey: ["email-ready"], queryFn: () => api<{ email_configured: boolean }>("/api/v1/me/notifications"), staleTime: 60_000 });
  const save = useMutation({
    mutationFn: () => api("/api/v1/notification-channels", { method: "POST", body: { name: name.trim(), type, url: url.trim(), events } }),
    onSuccess: () => { toast(`Added ${name.trim()}`); qc.invalidateQueries({ queryKey: ["channels"] }); onDone(); },
  });
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-5">
      <label className="flex flex-col gap-1 text-sm font-semibold">Where
        <Select value={type} onChange={(e) => { setType(e.target.value); setUrl(""); }} className={`${selectCls} w-full`}>
          {Object.entries(TYPES).map(([k, v]) => <option key={k} value={k}>{v.label}</option>)}
        </Select>
      </label>
      <label className="block text-sm font-semibold">Name
        <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} className="mt-1" placeholder={`e.g. ${t.label} for the service desk`} />
      </label>
      <label className="block text-sm font-semibold">{t.field}
        <Input value={url} onChange={(e) => setUrl(e.target.value)} required className="mt-1" placeholder={t.placeholder} type={type === "email" ? "text" : "url"} autoComplete="off" spellCheck={false} aria-describedby="chan-help" />
        <span id="chan-help" className="mt-1 block text-sm font-normal text-mute">{t.help} It is stored encrypted and never shown again.</span>
      </label>
      {type === "email" && mail.data && !mail.data.email_configured && (
        <p role="note" className="flex items-start gap-2 rounded-lg bg-amber-tint px-4 py-2.5 text-sm text-amber"><TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden />This server has no mail relay yet, so email will fail until PROVOST_SMTP_HOST is set.</p>
      )}
      <EventPicker value={events} onChange={setEvents} />
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={events.length === 0} busy={save.isPending}>Add channel</Button>
      </div>
    </form>
  );
}

function HookForm({ onDone, onSecret }: { onDone: () => void; onSecret: (s: string) => void }) {
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<string[]>([ALL]);
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: () => api<{ secret: string }>("/api/v1/webhooks", { method: "POST", body: { url: url.trim(), events } }),
    onSuccess: (r) => { qc.invalidateQueries({ queryKey: ["hooks"] }); onSecret(r.secret); onDone(); },
  });
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-5">
      <label className="block text-sm font-semibold">Address that receives the events
        <Input value={url} onChange={(e) => setUrl(e.target.value)} required type="url" className="mt-1" placeholder="https://example.com/provost-events" autoComplete="off" spellCheck={false} aria-describedby="hook-help" />
        <span id="hook-help" className="mt-1 block text-sm font-normal text-mute">Provost sends each event as signed JSON. Use this for anything else you run: Zapier, n8n, Mattermost, your own service.</span>
      </label>
      <EventPicker value={events} onChange={setEvents} />
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={events.length === 0} busy={save.isPending}>Add webhook</Button>
      </div>
    </form>
  );
}

const eventsText = (e: string[]) => (e.includes(ALL) ? "Everything" : e.map((x) => EVENTS.find(([v]) => v === x)?.[1] ?? x).join(", "));

/** Admin: where Provost sends messages, so a team hears about tickets where it already works. */
export default function AdminNotifications() {
  const qc = useQueryClient();
  const toast = useToast();
  const channels = useQuery({ queryKey: ["channels"], queryFn: () => api<{ data: Channel[] }>("/api/v1/notification-channels") });
  const hooks = useQuery({ queryKey: ["hooks"], queryFn: () => api<{ data: Hook[] }>("/api/v1/webhooks") });
  const [addingChannel, setAddingChannel] = useState(false);
  const [addingHook, setAddingHook] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<{ kind: "channel" | "hook"; id: string; name: string } | null>(null);
  const [results, setResults] = useState<Record<string, { ok: boolean; text: string }>>({});

  const test = useMutation({
    mutationFn: (c: Channel) => api(`/api/v1/notification-channels/${c.id}/test`, { method: "POST" }),
    onSuccess: (_d, c) => setResults((r) => ({ ...r, [c.id]: { ok: true, text: "Test message sent" } })),
    onError: (e: Error, c) => setResults((r) => ({ ...r, [c.id]: { ok: false, text: e.message } })),
  });
  const toggle = useMutation({
    mutationFn: (c: Channel) => api(`/api/v1/notification-channels/${c.id}`, { method: "PATCH", body: { active: !c.active } }),
    onSuccess: (_d, c) => { toast(`${c.name} ${c.active ? "paused" : "turned on"}`); qc.invalidateQueries({ queryKey: ["channels"] }); },
  });
  const del = useMutation({
    mutationFn: (d: NonNullable<typeof deleting>) => api(`/api/v1/${d.kind === "channel" ? "notification-channels" : "webhooks"}/${d.id}`, { method: "DELETE" }),
    onSuccess: (_x, d) => { toast(`Deleted ${d.name}`); setDeleting(null); qc.invalidateQueries({ queryKey: ["channels"] }); qc.invalidateQueries({ queryKey: ["hooks"] }); },
  });

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Notifications" description="Send ticket events to Slack, Microsoft Teams, Discord or an email list. You only need the channel’s webhook address; no account is shared with Provost.">
        <Button variant="primary" onClick={() => setAddingChannel(true)}><Plus size={15} aria-hidden />Add channel</Button>
      </PageHeader>

      {channels.isError && <p role="alert" className="text-sm text-red">{channels.error.message}</p>}
      {channels.isPending && <Loading shape="list" label="Loading channels…" />}
      {channels.data?.data.length === 0 && <EmptyState action={<Button onClick={() => setAddingChannel(true)}>Add channel</Button>}>No channels yet. Add one so your team hears about new and overdue tickets where it already works.</EmptyState>}
      {!!channels.data?.data.length && (
        <List>
          {channels.data.data.map((c) => {
            const r = results[c.id];
            return (
              <li key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
                <div className="min-w-0 flex-1 basis-64">
                  <span className="block truncate font-semibold">{c.name}</span>
                  <span className="block truncate text-sm text-mute">{TYPES[c.type]?.label ?? c.type} · {c.url_host} · {eventsText(c.events)}</span>
                  {r && <span role="status" className={`mt-1 inline-flex items-center gap-1 text-sm ${r.ok ? "text-green" : "text-red"}`}>{r.ok ? <CheckCircle2 size={14} aria-hidden /> : <TriangleAlert size={14} aria-hidden />}{r.text}</span>}
                </div>
                {!c.active && <Tag tone="warn">Paused</Tag>}
                <Button size="sm" onClick={() => test.mutate(c)} disabled={test.isPending && test.variables?.id === c.id}><Send size={14} aria-hidden />Send test</Button>
                <Button size="sm" onClick={() => toggle.mutate(c)}>{c.active ? "Pause" : "Turn on"}</Button>
                <Button variant="ghost" size="icon" aria-label={`Delete ${c.name}`} onClick={() => setDeleting({ kind: "channel", id: c.id, name: c.name })}><Trash2 size={15} aria-hidden /></Button>
              </li>
            );
          })}
        </List>
      )}

      <div className="mb-2 mt-10 flex flex-wrap items-center gap-3">
        <h2 className="text-lg font-semibold">Webhooks for anything else</h2>
        <Button className="ml-auto" onClick={() => setAddingHook(true)}><Plus size={15} aria-hidden />Add webhook</Button>
      </div>
      <p className="mb-4 max-w-2xl text-sm text-mute">For tools Provost has no channel for, it can post every event as signed JSON to an address you choose. Each webhook has a secret so the receiver can check the message really came from here.</p>
      {hooks.isPending && <Loading shape="list" label="Loading webhooks…" />}
      {hooks.data?.data.length === 0 && <EmptyState>None yet.</EmptyState>}
      {!!hooks.data?.data.length && (
        <List>
          {hooks.data.data.map((h) => (
            <li key={h.id} className="flex items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <span className="block truncate font-semibold">{h.url}</span>
                <span className="block truncate text-sm text-mute">{eventsText(h.events)} · added {when(h.created_at)}</span>
              </div>
              {!h.active && <Tag tone="warn">Off</Tag>}
              <Button variant="ghost" size="icon" aria-label={`Delete webhook ${h.url}`} onClick={() => setDeleting({ kind: "hook", id: h.id, name: h.url })}><Trash2 size={15} aria-hidden /></Button>
            </li>
          ))}
        </List>
      )}

      <Dialog open={addingChannel} onOpenChange={setAddingChannel}>
        {addingChannel && <DialogContent title="Add a channel" className="top-[6%] max-h-[88dvh] w-[min(94vw,38rem)] overflow-y-auto"><ChannelForm onDone={() => setAddingChannel(false)} /></DialogContent>}
      </Dialog>
      <Dialog open={addingHook} onOpenChange={setAddingHook}>
        {addingHook && <DialogContent title="Add a webhook" className="top-[6%] max-h-[88dvh] w-[min(94vw,38rem)] overflow-y-auto"><HookForm onDone={() => setAddingHook(false)} onSecret={setSecret} /></DialogContent>}
      </Dialog>
      <Dialog open={!!secret} onOpenChange={(o) => !o && setSecret(null)}>
        {secret && (
          <DialogContent title="Copy the signing secret now">
            <p className="mb-3 text-sm text-mute">This is the only time it is shown. Your receiver uses it to check each message’s signature.</p>
            <code className="block break-all rounded-lg bg-paper px-3 py-2 text-sm">{secret}</code>
            <div className="mt-5 flex justify-end gap-2">
              <Button onClick={() => { void navigator.clipboard?.writeText(secret); toast("Secret copied"); }}><Copy size={14} aria-hidden />Copy</Button>
              <Button variant="primary" onClick={() => setSecret(null)}>I have saved it</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
      <Dialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(null)}>
        {deleting && (
          <DialogContent title={deleting.kind === "channel" ? "Delete this channel?" : "Delete this webhook?"}>
            <p className="mb-5 text-sm text-mute">Messages stop going to “{deleting.name}”. Nothing already sent is recalled.</p>
            {del.isError && <p role="alert" className="mb-3 text-sm text-red">{del.error.message}</p>}
            <div className="flex justify-end gap-2">
              <Button onClick={() => setDeleting(null)}>Keep it</Button>
              <Button variant="danger" onClick={() => del.mutate(deleting)} disabled={del.isPending}>Delete</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
