import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { QUESTION_TYPES, typeName } from "@/lib/formBlocks";
import { api, type FieldDef, type Template } from "@/lib/api";
import { Checkbox } from "@/components/ui/checkbox";

// Questions belong to the workspace, not to one form: any team's form can use them.

export const useQuestions = () => useQuery({ queryKey: ["field-defs"], queryFn: () => api<{ data: FieldDef[] }>("/api/v1/custom-fields"), select: (r) => r.data.filter((d) => d.entity === "ticket") });
export const useAllForms = () => useQuery({ queryKey: ["templates"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });

const KINDS: [string, string][] = [["incident", "Incidents"], ["request", "Requests"], ["problem", "Problems"], ["change", "Changes"]];

const keyify = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_+|_+$/g, "").replace(/^(\d)/, "f_$1").slice(0, 36) || "question";
function freeKey(label: string, taken: Set<string>) {
  const base = keyify(label);
  let key = base;
  for (let n = 2; taken.has(key); n++) key = `${base}_${n}`;
  return key;
}

export function QuestionDialog({ question, initialType = "text", onClose, onSaved }: {
  question?: FieldDef; initialType?: string; onClose: () => void; onSaved?: (q: FieldDef) => void;
}) {
  const qc = useQueryClient();
  const all = useQuestions();
  const forms = useAllForms();
  const [label, setLabel] = useState(question?.label ?? "");
  const [help, setHelp] = useState(question?.description ?? "");
  const [type, setType] = useState(question?.type ?? initialType);
  const [options, setOptions] = useState((question?.options ?? []).join("\n"));
  const [kinds, setKinds] = useState<string[]>(question?.kinds ?? ["incident", "request"]);
  const [active, setActive] = useState(question?.active ?? true);
  const picks = type === "select" || type === "multiselect";
  const choices = options.split("\n").map((s) => s.trim()).filter(Boolean);
  const usedBy = question ? (forms.data?.data ?? []).filter((t) => t.form_fields.includes(question.key)) : [];
  const lockedKinds = new Set(usedBy.map((t) => t.kind)); // removing one of these would break that form
  const removed = (question?.options ?? []).filter((o) => !choices.includes(o));

  const save = useMutation({
    mutationFn: () => {
      const body = { label: label.trim(), description: help.trim(), kinds, ...(picks ? { options: [...new Set(choices)] } : {}) };
      return question
        ? api<FieldDef>(`/api/v1/custom-fields/${question.id}`, { method: "PATCH", body: { ...body, active } })
        : api<FieldDef>("/api/v1/custom-fields", { method: "POST", body: { ...body, type, key: freeKey(label, new Set((all.data ?? []).map((d) => d.key))) } });
    },
    onSuccess: async (saved) => {
      await qc.invalidateQueries({ queryKey: ["field-defs"] });
      qc.invalidateQueries({ queryKey: ["form"] });
      onSaved?.(saved);
      onClose();
    },
  });
  const ready = !!label.trim() && kinds.length > 0 && (!picks || choices.length > 0);
  const name = "mb-1.5 block text-sm font-medium";

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={question ? "Edit question" : "New question"} className="top-[6%] max-h-[88dvh] overflow-y-auto">
        <form onSubmit={(e) => { e.preventDefault(); e.stopPropagation(); if (ready) save.mutate(); }}>
          <div className="flex flex-col gap-4">
            {usedBy.length > 0 && <p className="rounded-lg bg-amber-tint px-3 py-2 text-sm text-amber">Used by {usedBy.map((t) => t.name).join(", ")}. Changes here show on {usedBy.length === 1 ? "it" : "all of them"}.</p>}
            <div><label htmlFor="q-label" className={name}>Question people see</label><Input id="q-label" autoFocus value={label} onChange={(e) => setLabel(e.target.value)} placeholder="Which office are you in?" maxLength={100} /></div>
            <div><label htmlFor="q-type" className={name}>Answer type</label>
              {question ? <p id="q-type" className="text-sm text-mute">{typeName(question.type)}. The type cannot change, so earlier answers stay readable.</p>
                : <Select id="q-type" aria-label="Answer type" value={type} onChange={(e) => setType(e.target.value)} className="w-full">{QUESTION_TYPES.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</Select>}
            </div>
            {picks && (
              <div><label htmlFor="q-opts" className={name}>Choices, one per line</label>
                <Textarea id="q-opts" className="min-h-28" value={options} onChange={(e) => setOptions(e.target.value)} placeholder={"Oslo\nLima\nRemote"} />
                {removed.length > 0 && <p className="mt-1 text-sm text-mute">Tickets that already answered {removed.join(", ")} keep it. Forms that narrow their choices may need checking.</p>}
              </div>
            )}
            <div><label htmlFor="q-help" className={name}>Help text <span className="font-normal text-mute">(optional)</span></label><Input id="q-help" value={help} onChange={(e) => setHelp(e.target.value)} maxLength={500} /></div>
            <fieldset>
              <legend className={name}>Can be used on</legend>
              <div className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
                {KINDS.map(([v, l]) => (
                  <label key={v} className="flex cursor-pointer items-center gap-2">
                    <Checkbox checked={kinds.includes(v)} disabled={lockedKinds.has(v)} onChange={(e) => setKinds(e.target.checked ? [...kinds, v] : kinds.filter((k) => k !== v))} />{l}
                  </label>
                ))}
              </div>
            </fieldset>
            {question && (
              <label className="flex cursor-pointer items-start gap-2 text-sm">
                <Checkbox className="mt-0.5" checked={active} disabled={usedBy.length > 0} onChange={(e) => setActive(e.target.checked)} />
                <span>Available{usedBy.length > 0 && <span className="block text-mute">Remove it from every form before turning it off.</span>}</span>
              </label>
            )}
            {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
          </div>
          <div className="mt-5 flex justify-end gap-2">
            <Button type="button" onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!ready} busy={save.isPending}>{question ? "Save question" : "Add question"}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
