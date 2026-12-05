import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUp, LayoutGrid, RotateCcw } from "lucide-react";
import { api, type FieldDef, type Template, type Ticket } from "@/lib/api";
import { cn } from "@/lib/utils";
import { AgentMascot } from "@/components/AgentMascot";
import { useAuth } from "@/lib/auth";
import { isShown, offeredOptions } from "@/lib/formBlocks";
import { WhoFor } from "@/components/WhoFor";

// With a model configured on the server (see PROVOST_AI_* settings) this is a chat that proposes a ticket for the person
// to send. Without one it falls back to the guided intake below, which raises the ticket for the person. It works with the same forms and routing as the web form:
// it picks the best matching form, asks for each field in turn, and submits with the person's own access.
// The guided intake does not guess at fixes.

type Chip = { label: string; value: string };
type Proposal = { kind: "incident" | "request"; title: string; description: string; form_slug?: string };
type Msg = { proposal?: Proposal; failed?: boolean; id: number; who: "bot" | "me"; text: string; chips?: Chip[]; ticket?: Ticket };
type Stage = "describe" | "field" | "impact" | "urgency" | "confirm" | "sending" | "done";
type Draft = { text: string; kind: "incident" | "request"; tpl?: Template; fields: FieldDef[]; required: string[]; idx: number; custom: Record<string, unknown>; names?: Record<string, string>; impact: number; urgency: number };

const REQUEST_WORDS = /\b(need|needs|request|install|access to|access for|new (laptop|account|phone|monitor|mouse|keyboard)|can i (get|have)|please (add|create|set up|give)|onboard|licen[cs]e|permission)\b/i;
const words = (s: string) => new Set(s.toLowerCase().split(/[^a-z0-9]+/).filter((w) => w.length > 3));
const titleOf = (t: string) => { const one = t.trim().split(/\n|(?<=[.!?])\s/)[0]!; return one.length > 90 ? one.slice(0, 87).trimEnd() + "…" : one; };
const missing = (f: FieldDef, v: unknown) => v === undefined || v === "" || (Array.isArray(v) && !v.length);

export function Assistant({ below }: { below?: React.ReactNode }) {
  const qc = useQueryClient();
  const nav = useNavigate();
  const forms = useQuery({ queryKey: ["portal-forms"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });
  const [msgs, setMsgs] = useState<Msg[]>([{ id: 0, who: "bot", text: "Hi. Tell me what is going on and I will raise it with the right team. A sentence or two is plenty." }]);
  const [stage, setStage] = useState<Stage>("describe");
  const [draft, setDraft] = useState<Draft | null>(null);
  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [key, setKey] = useState(() => crypto.randomUUID());
  const log = useRef<HTMLDivElement>(null);
  const field = stage === "field" && draft ? draft.fields[draft.idx] : undefined;
  const nextId = useRef(1);
  const { isAdmin } = useAuth();
  const status = useQuery({ queryKey: ["assistant-status"], queryFn: () => api<{ enabled: boolean }>("/api/v1/assistant"), staleTime: 60_000, retry: false });
  const ai = status.data?.enabled === true;
  const chatNo = useRef(0); // a reply that arrives after "New chat" is dropped

  const say = (who: Msg["who"], text: string, extra: Partial<Msg> = {}) => setMsgs((m) => [...m, { id: nextId.current++, who, text, ...extra }]);
  useEffect(() => { log.current?.scrollTo({ top: log.current.scrollHeight, behavior: "smooth" }); }, [msgs.length]);

  const reset = () => { chatNo.current++; setBusy(false); nextId.current = 1; setMsgs([{ id: 0, who: "bot", text: "Okay, what is going on?" }]); setStage("describe"); setDraft(null); setInput(""); setKey(crypto.randomUUID()); };

  // Ask the next thing a form needs, or move on to the summary.
  const ask = (d: Draft) => {
    // Questions the form hides for these answers are not asked.
    const hidden = (key: string) => { const b = d.tpl?.layout?.find((x) => x.type === "field" && x.key === key); return !!b && !isShown(b, d.custom); };
    while (d.fields[d.idx] && hidden(d.fields[d.idx]!.key)) d = { ...d, idx: d.idx + 1 };
    const f = d.fields[d.idx];
    if (f) {
      const opt = !d.required.includes(f.key);
      let chips: Chip[] | undefined;
      const block = d.tpl?.layout?.find((x) => x.type === "field" && x.key === f.key);
      const options = block ? offeredOptions(f.options, block) : f.options;
      if (f.type === "select") chips = options.map((o) => ({ label: o, value: o }));
      else if (f.type === "boolean") chips = [{ label: "Yes", value: "yes" }, { label: "No", value: "no" }];
      else if (f.type === "multiselect") chips = [...options.filter((o) => !((d.custom[f.key] as string[]) ?? []).includes(o)).map((o) => ({ label: o, value: o })), ...(((d.custom[f.key] as string[]) ?? []).length ? [{ label: "That is all", value: "__done" }] : [])];
      if (opt) chips = [...(chips ?? []), { label: "Skip", value: "__skip" }];
      say("bot", f.label + (f.description ? ` ${f.description}` : "") + (opt ? " (optional)" : ""), { chips });
      setStage("field");
    } else if (!d.tpl) { setStage("impact"); say("bot", "How many people does this affect?", { chips: [{ label: "Just me", value: "3" }, { label: "My team", value: "2" }, { label: "A lot of people", value: "1" }] }); }
    else summary(d);
    setDraft(d);
  };

  const summary = (d: Draft) => {
    setStage("confirm"); setDraft(d);
    const lines = d.tpl ? [`Form: ${d.tpl.name}`] : [d.kind === "incident" ? "Something that is broken" : "A request"];
    for (const f of d.fields) { const v = d.custom[f.key]; if (!missing(f, v)) lines.push(`${f.label.replace(/\?$/, "")}: ${d.names?.[f.key] ?? (Array.isArray(v) ? v.join(", ") : String(v))}`); }
    say("bot", `Here is what I will send:\n${titleOf(d.text)}\n${lines.join("\n")}`, { chips: [{ label: "Send it", value: "send" }, { label: "Start over", value: "again" }] });
  };

  const describe = async (text: string) => {
    setBusy(true);
    const kind: Draft["kind"] = REQUEST_WORDS.test(text) ? "request" : "incident";
    const tw = words(text);
    const scored = (forms.data?.data ?? []).filter((t) => t.slug && t.active && t.requester_visible).map((t) => ({ t, s: [...words(`${t.name} ${t.description} ${t.title}`)].filter((w) => tw.has(w)).length })).sort((a, b) => b.s - a.s);
    const best = scored[0] && scored[0].s > 0 ? scored[0].t : undefined;
    let d: Draft = { text, kind, fields: [], required: [], idx: 0, custom: {}, impact: 2, urgency: 2 };
    try {
      if (best) {
        const f = await qc.fetchQuery({ queryKey: ["form", best.slug], queryFn: () => api<{ form: Template; fields: FieldDef[] }>(`/api/v1/forms/${best.slug}`), staleTime: 60_000 });
        const order = f.form.form_fields;
        d = { ...d, kind: f.form.kind as Draft["kind"], tpl: f.form, fields: order.map((k) => f.fields.find((x) => x.key === k)!).filter((x) => x && !x.agent_only && x.active), required: f.form.form_required };
        if (f.form.layout?.some((b) => b.type === "files" && b.required)) {
          say("bot", `“${f.form.name}” fits, and it needs a file attached, so please use the form itself. Choose it under “Or choose an item”.`);
          setBusy(false);
          return;
        }
        say("bot", `That sounds like “${f.form.name}”. I will use that form so it reaches the right team.${d.fields.length ? " I have a few quick questions." : ""}`);
      } else say("bot", kind === "incident" ? "Thanks, I will raise this as an incident." : "Thanks, I will raise this as a request.");
    } catch { say("bot", "I could not load the matching form, so I will raise this as a general ticket."); }
    setBusy(false);
    ask(d);
  };

  const answer = (raw: string, label?: string, name?: string) => {
    if (!draft) return;
    say("me", label ?? raw);
    const f = field;
    if (!f) return;
    const d = { ...draft, custom: { ...draft.custom }, names: { ...draft.names, ...(name ? { [f.key]: name } : {}) } };
    if (raw === "__skip") d.idx++;
    else if (f.type === "multiselect") {
      if (raw === "__done") d.idx++; else { d.custom[f.key] = [...((d.custom[f.key] as string[]) ?? []), raw]; }
    } else {
      if (f.type === "boolean") d.custom[f.key] = raw === "yes";
      else if (f.type === "number") { const n = Number(raw); if (Number.isNaN(n)) { say("bot", "That needs to be a number."); return; } d.custom[f.key] = n; }
      else d.custom[f.key] = raw;
      d.idx++;
    }
    ask(d);
  };

  const send = async () => {
    if (!draft) return;
    setStage("sending");
    const d = draft;
    try {
      const body = d.tpl
        ? { template_id: d.tpl.id, ...(d.tpl.ask_title ? { title: titleOf(d.text) } : {}), ...(d.tpl.ask_description ? { description: d.text } : {}), custom: d.custom }
        : { kind: d.kind, title: titleOf(d.text), description: d.text, impact: d.impact, urgency: d.urgency };
      const t = await api<Ticket>("/api/v1/tickets", { method: "POST", headers: { "Idempotency-Key": key }, body });
      qc.invalidateQueries({ queryKey: ["my-tickets"] });
      setStage("done");
      nav(`/portal/t/${t.number}`, { state: { sent: true, message: d.tpl?.success_message || "The service desk has it and will reply on the ticket." } });
    } catch (e) {
      setStage("confirm");
      say("bot", `I could not send that: ${(e as Error).message}`, { chips: [{ label: "Try again", value: "send" }, { label: "Start over", value: "again" }] });
    }
  };

  const chip = (c: Chip) => {
    if (stage === "field") return answer(c.value, c.label);
    say("me", c.label);
    if (stage === "impact" && draft) { setStage("urgency"); setDraft({ ...draft, impact: Number(c.value) }); say("bot", "Can you keep working?", { chips: [{ label: "Yes, I have a workaround", value: "3" }, { label: "Partly", value: "2" }, { label: "No, I am blocked", value: "1" }] }); }
    else if (stage === "urgency" && draft) summary({ ...draft, urgency: Number(c.value) });
    else if (c.value === "send") send();
    else if (c.value === "again") reset();
  };

  const chat = async (text: string) => {
    const mine = chatNo.current;
    const history = [...msgs.slice(1).filter((m) => !m.failed).map((m) => ({ role: m.who === "me" ? "user" : "assistant", content: (m.text + (m.proposal ? `\n[Ticket draft shown: ${m.proposal.title}]` : "")).slice(0, 2000) })), { role: "user", content: text }].slice(-29);
    while (history[0]!.role !== "user") history.shift();
    say("me", text);
    setBusy(true);
    try {
      const r = await api<{ reply: string; ticket?: Proposal }>("/api/v1/assistant/chat", { method: "POST", body: { messages: history } });
      if (mine !== chatNo.current) return;
      say("bot", r.reply, { proposal: r.ticket });
      if (r.ticket) setKey(crypto.randomUUID());
    } catch (e) {
      if (mine !== chatNo.current) return;
      say("bot", (e as Error).message, { failed: true });
    }
    setBusy(false);
  };

  const sendProposal = async (p: Proposal) => {
    setStage("sending");
    try {
      const t = await api<Ticket>("/api/v1/tickets", { method: "POST", headers: { "Idempotency-Key": key }, body: { kind: p.kind, title: p.title, description: p.description } });
      qc.invalidateQueries({ queryKey: ["my-tickets"] });
      nav(`/portal/t/${t.number}`, { state: { sent: true, message: "The service desk has it and will reply on the ticket." } });
    } catch (e) {
      setStage("describe");
      say("bot", `I could not send that: ${(e as Error).message}`, { failed: true });
    }
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const v = input.trim();
    if (!v || busy) return;
    setInput("");
    if (ai) { chat(v); return; }
    if (stage === "describe") { say("me", v); setDraft(null); describe(v); }
    else if (stage === "field") answer(v);
  };

  const last = msgs[msgs.length - 1];
  const sending = stage === "sending" || busy;
  const canType = stage === "describe" || (stage === "field" && !!field && !["select", "boolean", "multiselect", "user"].includes(field.type));
  const fresh = msgs.length === 1 && stage === "describe";
  const area = useRef<HTMLTextAreaElement>(null);
  const grow = () => { const a = area.current; if (a) { a.style.height = "auto"; a.style.height = Math.min(a.scrollHeight, 160) + "px"; } };
  useEffect(grow, [input]);
  useEffect(() => { if (canType && !sending) (area.current ?? document.getElementById("assistant-input"))?.focus(); }, [canType, sending, stage]);

  const composer = (
    <div className="w-full">
      {field?.type === "user" && !sending && (
        <div className="mb-3 rounded-xl border border-line bg-white p-2">
          <WhoFor key={field.key} value={null} onChange={(p) => p && answer(p.id, p.name || p.email, p.name || p.email)} />
          <p className="mt-1 px-1 text-sm text-mute">Search for the person, then pick them.</p>
        </div>
      )}
      {last?.chips && !sending && stage !== "done" && (
        <div className="mb-3 flex flex-wrap gap-2">
          {last.chips.map((c) => <button key={c.value} onClick={() => chip(c)} className={cn("cursor-pointer rounded-full border px-4 py-1.5 text-sm font-medium", c.value === "send" ? "border-navy bg-navy text-white hover:bg-navy-hi" : "border-line bg-white hover:bg-paper")}>{c.label}</button>)}
        </div>
      )}
      {stage === "done" ? (
        <button onClick={reset} className="flex h-12 w-full cursor-pointer items-center justify-center gap-2 rounded-full border border-line bg-white text-sm font-semibold hover:bg-paper"><RotateCcw size={15} aria-hidden />Raise something else</button>
      ) : (
        <form onSubmit={submit} className="flex items-end gap-2 rounded-[1.75rem] border border-line bg-white py-2 pl-5 pr-2 shadow-sm focus-within:border-blue focus-within:shadow-md">
          <label htmlFor="assistant-input" className="sr-only">Message</label>
          {field?.type === "number" || field?.type === "date" ? (
            <input id="assistant-input" type={field.type} value={input} onChange={(e) => setInput(e.target.value)} disabled={sending} className="bare h-10 min-w-0 flex-1 bg-transparent text-base outline-none" />
          ) : (
            <textarea ref={area} id="assistant-input" name="message" autoComplete="off" maxLength={ai ? 2000 : undefined} rows={1} value={input} onChange={(e) => setInput(e.target.value)} disabled={!canType || sending}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); submit(e); } }}
              placeholder={stage === "describe" ? (fresh ? "Describe what you need help with" : "Message") : canType ? "Type your answer" : "Choose an option above"}
              className="bare max-h-40 min-h-10 min-w-0 flex-1 resize-none bg-transparent py-2 text-base outline-none placeholder:text-mute disabled:cursor-not-allowed" />
          )}
          <button type="submit" aria-label="Send message" disabled={!canType || !input.trim() || sending} className="grid h-10 w-10 shrink-0 cursor-pointer place-items-center rounded-full bg-navy text-white transition-colors hover:bg-navy-hi disabled:cursor-default disabled:bg-line disabled:text-mute"><ArrowUp size={18} aria-hidden /></button>
        </form>
      )}
      {ai && <p className="mt-2 text-center text-xs text-mute">Your messages are sent to your organisation’s AI provider. Don’t include passwords.</p>}
      {status.data && !ai && (
        <p role="note" className="mt-3 rounded-xl bg-amber-tint px-4 py-2.5 text-center text-sm text-amber">
          {isAdmin ? <>The AI assistant is off until you connect your own AI key. <Link to="/admin/ai" className="font-semibold underline underline-offset-2">Add it under Admin, AI assistant</Link>. Until then, the guided assistant works.</> : "The AI assistant is off because your administrator has not connected an AI key. You can still raise a ticket here."}
        </p>
      )}
      <div className="mt-3 flex justify-center gap-2">
        {ai && !fresh && <button type="button" onClick={reset} className="inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-full border border-line bg-white px-3.5 text-[13px] font-medium text-ink hover:bg-paper pointer-coarse:h-11"><RotateCcw size={13} aria-hidden />New chat</button>}
        <Link to="/portal/catalog" className="inline-flex h-9 items-center gap-1.5 rounded-full border border-line bg-white px-3.5 text-[13px] font-medium pointer-coarse:h-11 text-ink hover:bg-paper"><LayoutGrid size={13} aria-hidden />Or choose an item</Link>
      </div>
    </div>
  );

  if (fresh) {
    return (
      <section aria-label="Assistant" className="flex min-h-full flex-col items-center justify-center gap-7 pb-16">
        <div className="text-center"><AgentMascot className="mx-auto mb-5 h-36 w-auto" thinking={busy} /><h1 className="text-4xl font-semibold">How can we help?</h1><p className="mt-2 text-lg text-mute">Tell me what is going on and I will raise it with the right team.</p></div>
        <div className="w-full max-w-3xl">{composer}</div>
        {below}
      </section>
    );
  }
  return (
    <section aria-label="Assistant" className="mx-auto flex h-full max-w-3xl flex-col">
      <div ref={log} role="log" aria-live="polite" className="min-h-0 flex-1 space-y-6 overflow-y-auto pb-6 pr-1">
        {msgs.slice(1).map((m) => (
          <div key={m.id} className={cn("msg-in", m.who === "me" && "flex justify-end")}>
            {m.who === "me"
              ? <p className="max-w-[80%] whitespace-pre-line rounded-3xl bg-paper px-4 py-2.5">{m.text}</p>
              : <div className="max-w-[90%] whitespace-pre-line text-[15.5px] leading-relaxed">{m.text}
                  {m.proposal && (
                    <div className="mt-3 whitespace-normal rounded-xl border border-line p-4">
                      <p className="text-sm text-mute">Draft {m.proposal.kind}</p>
                      <p className="font-semibold">{m.proposal.title}</p>
                      <p className="mt-1 whitespace-pre-wrap text-sm">{m.proposal.description}</p>
                      <div className="mt-3 flex flex-wrap gap-2">
                        <button type="button" disabled={stage === "sending" || m.id !== [...msgs].reverse().find((x) => x.proposal)?.id} onClick={() => sendProposal(m.proposal!)} className="h-9 cursor-pointer rounded-full bg-navy px-4 text-sm font-semibold text-white hover:bg-navy-hi disabled:cursor-default disabled:opacity-40">Send it</button>
                        {m.proposal.form_slug && <Link to={`/portal/f/${m.proposal.form_slug}`} className="inline-flex h-9 items-center rounded-full border border-line px-4 text-sm font-semibold hover:bg-paper">Use the matching form</Link>}
                      </div>
                    </div>
                  )}
                  {m.ticket && <Link to={`/portal/t/${m.ticket.number}`} className="mt-2 block font-semibold text-blue hover:underline">Open {m.ticket.number}</Link>}
                </div>}
          </div>
        ))}
        {busy && <p className="msg-in typing"><span /><span /><span /><span className="sr-only">The assistant is typing</span></p>}
      </div>
      <div key={msgs.length} className="mascot-hop mb-2 w-fit"><AgentMascot className="h-16 w-auto" thinking={busy || stage === "sending"} /></div>
      {composer}
    </section>
  );
}
