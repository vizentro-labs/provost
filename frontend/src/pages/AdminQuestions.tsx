import { useState } from "react";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { QuestionDialog, useAllForms, useQuestions } from "@/components/QuestionDialog";
import { typeName } from "@/lib/formBlocks";
import type { FieldDef } from "@/lib/api";

/** Every question forms can use, so teams share one definition instead of making their own copies. */
export default function AdminQuestions() {
  const questions = useQuestions();
  const forms = useAllForms();
  const [find, setFind] = useState("");
  const [editing, setEditing] = useState<FieldDef | "new" | null>(null);
  const list = (questions.data ?? []).filter((q) => q.label.toLowerCase().includes(find.trim().toLowerCase()));
  const usedBy = (key: string) => (forms.data?.data ?? []).filter((t) => t.form_fields.includes(key)).map((t) => t.name);

  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <div className="mb-2 flex flex-wrap items-center gap-3">
        <h1 className="display text-2xl font-semibold">Questions</h1>
        <Button variant="primary" className="ml-auto" onClick={() => setEditing("new")}><Plus size={15} aria-hidden />New question</Button>
      </div>
      <p className="mb-5 max-w-2xl text-mute">Define a question once, such as an office list or a cost centre, and any team’s form can use it. Editing it here updates every form that does.</p>
      <Input aria-label="Find a question" placeholder="Find a question…" value={find} onChange={(e) => setFind(e.target.value)} className="mb-4 max-w-sm" />
      {questions.isError && <p role="alert" className="text-red">{questions.error.message}</p>}
      {questions.data && list.length === 0 && <p className="rounded-xl bg-paper p-5 text-mute">{find ? "Nothing matches." : "No questions yet. Create one here, or add one while building a form."}</p>}
      {list.length > 0 && (
        <ul className="divide-y divide-line rounded-xl border border-line">
          {list.map((q) => {
            const used = usedBy(q.key);
            return (
              <li key={q.id}>
                <button onClick={() => setEditing(q)} className="flex w-full cursor-pointer flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-left hover:bg-paper">
                  <span className="min-w-0 flex-1 basis-60">
                    <span className="block truncate font-semibold">{q.label}</span>
                    <span className="block truncate text-sm text-mute">{typeName(q.type)}{q.options.length ? `: ${q.options.join(", ")}` : ""}</span>
                  </span>
                  <span className="max-w-72 truncate text-sm text-mute">{used.length ? `On ${used.join(", ")}` : "Not on a form"}</span>
                  {q.agent_only && <Tag>Staff only</Tag>}
                  {!q.active && <Tag tone="warn">Off</Tag>}
                </button>
              </li>
            );
          })}
        </ul>
      )}
      {editing && <QuestionDialog question={editing === "new" ? undefined : editing} onClose={() => setEditing(null)} />}
    </div>
  );
}
