import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, ArrowRight, Send } from "lucide-react";
import { api, type FieldDef, type Template, type Ticket } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Requester, type PersonLite } from "@/components/WhoFor";
import { FormBlocks, type Answers } from "@/components/FormBlocks";
import { isShown, layoutOf, pagesOf } from "@/lib/formBlocks";
import type { FileRef } from "@/components/Files";
import { useAuth } from "@/lib/auth";
import { FormLayout, TONE } from "@/components/FormLayout";
import { cn } from "@/lib/utils";
import { HelpRail } from "@/components/HelpRail";
import { DraftBadge } from "@/components/DraftBadge";
import { isBlank, useDraft, useDrafts } from "@/lib/drafts";
import { Loading } from "@/components/ui/page";

const BUILT_IN: Record<string, { name: string; description: string; kind: string }> = {
  incident: { name: "Submit an incident", description: "Tell us what is broken and what you were doing. The service desk will pick it up.", kind: "incident" },
  request: { name: "Request a general ticket", description: "Describe what you need. The service desk will pick it up.", kind: "request" },
};

// One component serves the two built-in forms (/portal/new/:kind) and admin-built forms (/portal/f/:slug).
export default function PortalForm({ builtIn }: { builtIn?: boolean }) {
  const { slug, kind } = useParams();
  const form = useQuery({
    queryKey: ["form", slug], enabled: !builtIn,
    queryFn: () => api<{ form: Template; fields: FieldDef[] }>(`/api/v1/forms/${slug}`),
    retry: false,
  });
  const base = builtIn ? BUILT_IN[kind ?? ""] : undefined;
  const tpl = form.data?.form;
  const fields = form.data?.fields ?? [];
  const required = useMemo(() => new Set(tpl?.form_required ?? []), [tpl]);

  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [custom, setCustom] = useState<Record<string, unknown>>({});
  const [files, setFiles] = useState<FileRef[]>([]);
  const [uploading, setUploading] = useState(false);
  const [page, setPage] = useState(0);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [key] = useState(() => crypto.randomUUID()); // retrying a double click cannot create two tickets

  const [who, setWho] = useState<PersonLite | null>(null);
  const [choosing, setChoosing] = useState(false);
  const { me } = useAuth();
  const ws = useQuery({ queryKey: ["workspace"], queryFn: () => api<{ requesters_submit_for_others: boolean }>("/api/v1/workspace"), retry: false, staleTime: 5 * 60_000 });
  const canOthers = ws.data?.requesters_submit_for_others ?? false;

  // Coming back to a draft: fill the form in once.
  const [sp] = useSearchParams();
  const draftId = sp.get("draft");
  const drafts = useDrafts();
  const draft = draftId ? drafts.data?.data.find((d) => d.id === draftId) : undefined;
  const hydrated = useRef(false);
  useEffect(() => {
    if (!draft || hydrated.current) return;
    hydrated.current = true;
    setTitle(draft.title ?? ""); setBody(draft.data.body ?? ""); setCustom(draft.data.custom ?? {});
    if (draft.data.who) setWho(draft.data.who);
    setFiles(draft.data.files ?? []);
  }, [draft]);

  const nav = useNavigate();
  const formKey = builtIn ? String(kind) : `f:${slug}`;
  const saver = useDraft({ form: formKey, title, data: { body, custom, who, files }, id: draftId });
  const blocks = useMemo(() => builtIn ? layoutOf({ ask_title: true, ask_description: true }) : tpl ? layoutOf(tpl) : [], [builtIn, tpl]);
  const shown = blocks.filter((b) => isShown(b, custom));
  const has = (type: string) => shown.some((b) => b.type === type);
  const asked = shown.flatMap((b) => (b.type === "field" && b.key ? [b.key] : []));
  const submit = useMutation({
    mutationFn: async () => {
      const answers = Object.fromEntries(asked.filter((k) => custom[k] !== undefined && custom[k] !== "").map((k) => [k, custom[k]]));
      const forWho = who && has("requester") ? { requester_id: who.id } : {};
      return api<Ticket>("/api/v1/tickets", {
        method: "POST", headers: { "Idempotency-Key": key },
        body: tpl
          ? { template_id: tpl.id, ...(has("summary") ? { title } : {}), ...(has("details") ? { description: body } : {}), custom: answers, ...(has("files") ? { file_ids: files.map((f) => f.id) } : {}), ...forWho }
          : { kind, title, description: body, ...forWho },
      });
    },
    onSuccess: async (t) => {
      await saver.discard();
      nav(`/portal/t/${t.number}`, { state: { sent: true, message: who ? `The service desk has it. ${who.name || who.email} will get the updates too.` : tpl?.success_message || "The service desk has your request and will reply here." } });
    },
    onError: (e: Error & { errors?: Record<string, string> }) => {
      const byField = Object.fromEntries(Object.entries(e.errors ?? {}).map(([k, v]) => [k === "file_ids" ? "files" : k.replace(/^custom\./, ""), v]));
      showErrors({ ...byField, _: Object.keys(byField).length ? "Check the answers marked above." : e.message });
    },
  });

  const pages = pagesOf(blocks, custom);
  const current = Math.min(page, pages.length - 1);
  const last = current === pages.length - 1;
  // Where each possible error shows, so it is never left on a page the person cannot see.
  const keyOf: Record<string, string> = { summary: "title", requester: "who", files: "files" };
  const pageOf = (error: string) => pages.findIndex((p) => p.items.some(({ block: b }) => (b.type === "field" ? b.key : keyOf[b.type]) === error));
  function showErrors(next: Record<string, string>) {
    setErrors(next);
    const first = Math.min(...Object.keys(next).map(pageOf).filter((n) => n >= 0));
    if (Number.isFinite(first)) setPage(first);
  }

  const missing: Record<string, string> = {};
  if (has("summary") && !title.trim()) missing.title = "Add a short summary.";
  if (shown.some((b) => b.type === "files" && b.required) && !files.length) missing.files = "Attach at least one file.";
  if (choosing) missing.who = "Pick a person from the list, or cancel."; // never send for the wrong person mid-search
  for (const f of fields) if (required.has(f.key) && asked.includes(f.key)) { const v = custom[f.key]; if (v === undefined || v === "" || (Array.isArray(v) && !v.length)) missing[f.key] = "This is required."; }

  if (draftId && drafts.isPending) return <Loading label="Loading draft…" />;
  if (!builtIn && form.isError) return <p className="text-red">This form is not available. It may have been removed, or you may not have access.</p>;
  if (!builtIn && form.isPending) return <Loading label="Loading form…" />;
  if (builtIn && !base) return <p className="text-red">Unknown form.</p>;

  const name = tpl?.name ?? base!.name;
  const description = tpl?.description ?? base!.description;
  const incident = (tpl?.kind ?? base!.kind) === "incident";
  const tone = incident ? "red" : "green";


  return (
    <FormLayout backTo="/portal" title={name} description={description} tone={tone} tag={incident ? "Incident" : "Request"}
      steps={["Tell us", "The service desk picks it up", "Follow it in My requests"]} rail={<HelpRail typing={title} tone={tone} />}>
      <form className="rounded-xl border border-line bg-white p-6 sm:p-8" noValidate onSubmit={(e) => {
        e.preventDefault();
        // Enter, "Next" and "Send" all arrive here. Before the last page only this page has to be complete.
        const need = last ? missing : Object.fromEntries(Object.entries(missing).filter(([k]) => pageOf(k) === current));
        if (Object.keys(need).length) return showErrors(need);
        setErrors({});
        if (!last) setPage(current + 1);
        else if (!uploading) submit.mutate();
      }}>
        <FormBlocks blocks={blocks} fields={fields} required={required} errors={errors} page={current} onBusy={setUploading}
          upload={(f) => { const fd = new FormData(); fd.append("file", f); return api<FileRef>("/api/v1/uploads", { method: "POST", body: fd }); }}
          answers={{ title, body, custom, files }}
          onChange={(p: Partial<Answers>) => {
            if (p.title !== undefined) setTitle(p.title);
            if (p.body !== undefined) setBody(p.body);
            if (p.custom) setCustom(p.custom);
            if (p.files) setFiles(p.files);
            // An answer that changes takes its error message with it.
            const touched = [...(p.title !== undefined ? ["title"] : []), ...(p.files ? ["files"] : []), ...Object.keys(p.custom ?? {}).filter((k) => p.custom![k] !== custom[k])];
            if (touched.length) setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => k !== "_" && !touched.includes(k))));
          }}
          requester={<Requester me={me?.user} value={who} onChange={setWho} canChange={canOthers} choosing={choosing} onChoosing={setChoosing} error={choosing ? errors.who : undefined} />} />
        {errors._ && <p role="alert" className="mt-5 text-red">{errors._}</p>}
        <div className="mt-8 flex flex-wrap items-center gap-4">
          {current > 0 && <Button type="button" className="h-11 px-5" onClick={() => setPage(current - 1)}><ArrowLeft size={16} aria-hidden />Back</Button>}
          {last
            ? <Button key="send" type="submit" variant="primary" className={cn("h-11 px-5", TONE[tone].button)} disabled={uploading} busy={submit.isPending}><Send size={16} aria-hidden />{submit.isPending ? "Sending…" : "Send to the service desk"}</Button>
            : <Button key="next" type="submit" variant="primary" className={cn("h-11 px-5", TONE[tone].button)}>Next<ArrowRight size={16} aria-hidden /></Button>}
          <Button type="button" variant="ghost" className="h-11 px-4" disabled={uploading || saver.status === "saving" || isBlank([title, body, custom, who, files.map((f) => f.id)])} onClick={() => saver.save()}>Save as draft</Button>
          <span className="ml-auto"><DraftBadge status={saver.status} seeAt="/portal/requests" /></span>
        </div>
      </form>
    </FormLayout>
  );
}
