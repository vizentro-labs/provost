import { useState } from "react";
import { ArrowRight, Send } from "lucide-react";
import { Button } from "@/components/ui/button";
import { FormBlocks, type Answers } from "@/components/FormBlocks";
import { Requester } from "@/components/WhoFor";
import { useAuth } from "@/lib/auth";
import { layoutOf, pagesOf } from "@/lib/formBlocks";
import type { FieldDef, Template } from "@/lib/api";

const nothing = () => {};

/** The form as the person asking will see it, following the editor as it changes. It can be tried out; nothing is sent. */
export function FormPreview({ form, fields, canRaiseForOthers }: { form: Partial<Template>; fields: FieldDef[]; canRaiseForOthers: boolean }) {
  const { me } = useAuth();
  const [answers, setAnswers] = useState<Answers>({ title: "", body: "", custom: {}, files: [] });
  const [page, setPage] = useState(0);
  const blocks = layoutOf(form);
  const pages = pagesOf(blocks, answers.custom);
  const current = Math.min(page, pages.length - 1);
  const hidden = !form.active || !form.requester_visible;

  return (
    <aside aria-labelledby="preview-heading" className="min-w-0 rounded-2xl bg-paper p-4 sm:p-6 lg:sticky lg:top-4 lg:max-h-[calc(100dvh-2rem)] lg:overflow-y-auto">
      {/* No wider than the real form page, so what is seen here is what people get. */}
      <div className="mx-auto max-w-[46rem]">
      <h2 id="preview-heading" className="text-sm font-semibold text-mute">Preview: try it, nothing is sent</h2>
      {hidden && <p className="mt-1 text-sm text-amber">People can’t open this yet: it is {!form.active ? "switched off" : "not shown in the portal"}.</p>}
      <p className="mt-4 break-words text-2xl font-semibold">{form.name?.trim() || "Untitled form"}</p>
      {form.description && <p className="mt-1 break-words text-mute">{form.description}</p>}

      <div aria-label="Form preview" className="mt-5 flex min-w-0 flex-col gap-5 rounded-xl border border-line bg-white p-5 sm:p-6">
        <FormBlocks idPrefix="preview" blocks={blocks} page={current} fields={fields}
          // Nothing leaves the browser from a preview.
          upload={async (f) => ({ id: crypto.randomUUID(), filename: f.name, size_bytes: f.size })} required={new Set(form.form_required ?? [])}
          answers={answers} onChange={(p) => setAnswers((a) => ({ ...a, ...p }))}
          requester={<fieldset disabled><Requester me={me?.user} value={null} onChange={nothing} canChange={canRaiseForOthers} choosing={false} onChoosing={nothing} /></fieldset>} />
        <div className="flex flex-wrap items-center gap-3">
          {current > 0 && <Button type="button" className="h-11 px-5" onClick={() => setPage(current - 1)}>Back</Button>}
          {current < pages.length - 1
            ? <Button type="button" variant="primary" className="h-11 px-5" onClick={() => setPage(current + 1)}>Next<ArrowRight size={16} aria-hidden /></Button>
            : <span aria-hidden className="inline-flex h-11 items-center gap-1.5 rounded-lg bg-navy px-5 text-sm font-semibold text-white"><Send size={16} />Send to the service desk</span>}
        </div>
      </div>

      <p className="mt-3 break-words text-sm text-mute">After sending: “{form.success_message?.trim() || "The service desk has your request and will reply here."}”</p>
      </div>
    </aside>
  );
}
