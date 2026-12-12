import { useState } from "react";
import { ArrowDown, ArrowUp, GripVertical, Settings2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input, Textarea } from "@/components/ui/input";
import { QUESTION_TYPES, offeredOptions, typeName } from "@/lib/formBlocks";
import { cn } from "@/lib/utils";
import type { Block, FieldDef } from "@/lib/api";
import { Select } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";

const selectCls = "h-9 w-full min-w-0 rounded-lg border border-line bg-white px-3 text-sm focus-visible:border-blue";
const STANDARD: Record<string, string> = { summary: "Summary", requester: "Requester", details: "Details", files: "Attachments" };
const LAYOUT: Record<string, string> = { heading: "Heading", text: "Instructions", divider: "Dividing line", page: "Page break" };
const labelCls = "block text-sm font-medium";

type Props = {
  blocks: Block[]; fields: FieldDef[]; required: string[];
  onChange: (blocks: Block[], required: string[]) => void;
  onNewQuestion: (type: string) => void;
  onEditQuestion: (q: FieldDef) => void;
};

/** The conditions a block can depend on: other questions with a small set of possible answers, or free text. */
function Condition({ b, blocks, fields, set }: { b: Block; blocks: Block[]; fields: FieldDef[]; set: (p: Partial<Block>) => void }) {
  const others = blocks.flatMap((x) => (x.type === "field" && x.key !== b.key ? fields.filter((f) => f.key === x.key) : []))
    .filter((f) => f.type !== "user");
  if (!others.length) return null;
  const on = others.find((f) => f.key === b.show_if?.key);
  const onBlock = blocks.find((x) => x.type === "field" && x.key === on?.key);
  const choices = on?.type === "boolean" ? [["true", "Yes"], ["false", "No"]] : on?.options?.length && onBlock ? offeredOptions(on.options, onBlock).map((o) => [o, o]) : null;
  return (
    <div className="grid gap-2 sm:col-span-2 sm:grid-cols-2">
      <label className={labelCls}>Show only if
        <Select searchable className={cn(selectCls, "mt-1 font-normal")} value={b.show_if?.key ?? ""} onChange={(e) => set({ show_if: e.target.value ? { key: e.target.value, equals: "" } : undefined })}>
          <option value="">Always show</option>{others.map((f) => <option key={f.key} value={f.key}>{f.label}</option>)}
        </Select>
      </label>
      {b.show_if && (
        <label className={labelCls}>…has the answer
          {choices ? (
            <Select className={cn(selectCls, "mt-1 font-normal")} value={b.show_if.equals} onChange={(e) => set({ show_if: { key: b.show_if!.key, equals: e.target.value } })}>
              <option value="">Choose…</option>{choices.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
            </Select>
          ) : <Input className="mt-1 font-normal" value={b.show_if.equals} onChange={(e) => set({ show_if: { key: b.show_if!.key, equals: e.target.value } })} />}
        </label>
      )}
    </div>
  );
}

export function BlockEditor({ blocks, fields, required, onChange, onNewQuestion, onEditQuestion }: Props) {
  const [open, setOpen] = useState<number | null>(null);
  const [drag, setDrag] = useState<number | null>(null);

  const move = (from: number, to: number) => {
    if (to < 0 || to >= blocks.length || from === to) return;
    const next = [...blocks];
    const [b] = next.splice(from, 1);
    next.splice(to, 0, b);
    setOpen(null);
    onChange(next, required);
  };
  const set = (i: number, p: Partial<Block>) => onChange(blocks.map((b, j) => (j === i ? { ...b, ...p } : b)), required);
  const remove = (i: number) => {
    const gone = blocks[i].type === "field" ? blocks[i].key : undefined;
    setOpen(null);
    // Anything that depended on a removed question shows always again.
    onChange(blocks.filter((_, j) => j !== i).map((b) => (gone && b.show_if?.key === gone ? { ...b, show_if: undefined } : b)), required.filter((k) => k !== gone));
  };
  const add = (value: string) => {
    if (value.startsWith("new:")) return onNewQuestion(value.slice(4));
    const block: Block = value.startsWith("field:") ? { type: "field", key: value.slice(6) }
      : value === "page" ? { type: "page" }
      : value === "heading" || value === "text" ? { type: value, text: value === "heading" ? "New section" : "Explain what to include." }
      : { type: value as Block["type"] };
    onChange([...blocks, block], required);
    setOpen(blocks.length);
  };

  const used = new Set(blocks.map((b) => (b.type === "field" ? `field:${b.key}` : b.type)));
  const unused = fields.filter((f) => !used.has(`field:${f.key}`));

  return (
    <div>
      <ol className="flex flex-col gap-2">
        {blocks.map((b, i) => {
          const f = b.type === "field" ? fields.find((x) => x.key === b.key) : undefined;
          const name = b.type === "page" ? (b.text ? `New page: ${b.text}` : "Page break") : b.type === "field" ? b.label || f?.label || b.key! : LAYOUT[b.type] ? (b.type === "divider" ? "Dividing line" : b.text || LAYOUT[b.type]) : b.label || STANDARD[b.type];
          const kind = b.type === "field" ? typeName(f?.type ?? "") : LAYOUT[b.type] ?? "Standard";
          const expanded = open === i;
          const settings = b.type !== "divider" && b.type !== "requester";
          return (
            <li key={b.type === "field" ? b.key : `${b.type}-${i}`}
              onDragOver={(e) => { if (drag !== null) e.preventDefault(); }}
              onDrop={(e) => { e.preventDefault(); if (drag !== null) move(drag, i); setDrag(null); }}
              className={cn("rounded-xl border border-line bg-white", drag === i && "opacity-50")}>
              <div className="flex flex-wrap items-center gap-x-1 gap-y-1 px-2 py-2">
                <span draggable onDragStart={(e) => { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", String(i)); setDrag(i); }} onDragEnd={() => setDrag(null)}
                  title="Drag to reorder" className="grid h-8 w-6 shrink-0 cursor-grab place-items-center text-mute"><GripVertical size={16} aria-hidden /></span>
                <div className="min-w-0 flex-1 basis-40">
                  <p className="truncate font-medium">{name}</p>
                  <p className="truncate text-sm text-mute">{kind}{b.half ? " · half width" : ""}{b.show_if ? " · shown conditionally" : ""}{b.choices?.length ? ` · ${b.choices.length} of its choices` : ""}</p>
                </div>
                <div className="ml-auto flex items-center gap-1">
                {b.type === "field" && (
                  <label className="mr-1 flex cursor-pointer items-center gap-1.5 text-sm"><Checkbox checked={required.includes(b.key!)}
                    onChange={(e) => onChange(blocks, e.target.checked ? [...required, b.key!] : required.filter((k) => k !== b.key))} />Required</label>
                )}
                {b.type === "files" && (
                  <label className="mr-1 flex cursor-pointer items-center gap-1.5 text-sm"><Checkbox checked={!!b.required} onChange={(e) => set(i, { required: e.target.checked || undefined })} />Required</label>
                )}
                {settings && <Button type="button" size="sm" variant="ghost" aria-expanded={expanded} aria-label={`Settings for ${name}`} onClick={() => setOpen(expanded ? null : i)}><Settings2 size={15} aria-hidden /></Button>}
                <Button type="button" size="sm" variant="ghost" aria-label={`Move ${name} up`} disabled={i === 0} onClick={() => move(i, i - 1)}><ArrowUp size={14} aria-hidden /></Button>
                <Button type="button" size="sm" variant="ghost" aria-label={`Move ${name} down`} disabled={i === blocks.length - 1} onClick={() => move(i, i + 1)}><ArrowDown size={14} aria-hidden /></Button>
                <Button type="button" size="sm" variant="ghost" aria-label={`Remove ${name}`} onClick={() => remove(i)}><X size={14} aria-hidden /></Button>
                </div>
              </div>
              {expanded && settings && (
                <div className="grid gap-3 border-t border-line p-3 sm:grid-cols-2">
                  {b.type === "page" ? (
                    <label className={cn(labelCls, "sm:col-span-2")}>Title of the new page <span className="font-normal text-mute">(optional)</span>
                      <Input className="mt-1 font-normal" value={b.text ?? ""} onChange={(e) => set(i, { text: e.target.value })} />
                    </label>
                  ) : b.type === "heading" || b.type === "text" ? (
                    <label className={cn(labelCls, "sm:col-span-2")}>{b.type === "heading" ? "Heading" : "Instructions"}
                      <Textarea className="mt-1 min-h-16 font-normal" value={b.text ?? ""} onChange={(e) => set(i, { text: e.target.value })} />
                    </label>
                  ) : (<>
                    <label className={labelCls}>Wording on this form
                      <Input className="mt-1 font-normal" value={b.label ?? ""} placeholder={f?.label ?? STANDARD[b.type]} onChange={(e) => set(i, { label: e.target.value || undefined })} />
                    </label>
                    <label className={labelCls}>Help text
                      <Input className="mt-1 font-normal" value={b.help ?? ""} placeholder={f?.description || "Optional"} onChange={(e) => set(i, { help: e.target.value || undefined })} />
                    </label>
                    {b.type !== "files" && f?.type !== "date" && f?.type !== "time" && f?.type !== "user" && f?.type !== "multiselect" && b.display !== "radio" && (
                      <label className={labelCls}>{f?.type === "boolean" ? "Checkbox text" : "Example inside the box"}
                        <Input className="mt-1 font-normal" value={b.placeholder ?? ""} onChange={(e) => set(i, { placeholder: e.target.value || undefined })} />
                      </label>
                    )}
                  </>)}
                  {f?.type === "select" && (
                    <label className={labelCls}>Show choices as
                      <Select className={cn(selectCls, "mt-1 font-normal")} value={b.display ?? ""} onChange={(e) => set(i, { display: e.target.value === "radio" ? "radio" : undefined })}>
                        <option value="">A drop-down list</option><option value="radio">Buttons, all visible</option>
                      </Select>
                    </label>
                  )}
                  {f && f.options.length > 0 && (
                    <fieldset className="sm:col-span-2">
                      <legend className={labelCls}>Choices offered on this form</legend>
                      <div className="mt-1 flex flex-wrap gap-x-5 gap-y-2 text-sm">
                        {f.options.map((o) => {
                          const offered = offeredOptions(f.options, b);
                          return (
                            <label key={o} className="flex cursor-pointer items-center gap-2">
                              <Checkbox checked={offered.includes(o)} disabled={offered.length === 1 && offered[0] === o}
                                onChange={(e) => { const next = f.options.filter((x) => (x === o ? e.target.checked : offered.includes(x))); set(i, { choices: next.length === f.options.length ? undefined : next }); }} />{o}
                            </label>
                          );
                        })}
                      </div>
                    </fieldset>
                  )}
                  {f && (
                    <div className="sm:col-span-2">
                      <Button type="button" size="sm" onClick={() => onEditQuestion(f)}>Edit the question and its choices…</Button>
                      <p className="mt-1 text-sm text-mute">That changes every form using it. The settings above change only this one.</p>
                    </div>
                  )}
                  {b.type !== "page" && <label className="flex cursor-pointer items-center gap-2 text-sm sm:col-span-2"><Checkbox checked={!!b.half} onChange={(e) => set(i, { half: e.target.checked || undefined })} />Half width, to sit beside its neighbour</label>}
                  {b.type !== "page" && <Condition b={b} blocks={blocks} fields={fields} set={(p) => set(i, p)} />}
                </div>
              )}
            </li>
          );
        })}
      </ol>
      {blocks.length === 0 && <p className="rounded-lg bg-paper p-4 text-mute">The form is empty. Add something below.</p>}
      <Select searchable aria-label="Add to the form" className={cn(selectCls, "mt-3 font-semibold text-navy sm:w-72")} value="" onChange={(e) => e.target.value && add(e.target.value)}>
        <option value="">+ Add to the form…</option>
        <optgroup label="New question">{QUESTION_TYPES.map(([v, l]) => <option key={v} value={`new:${v}`}>{l}</option>)}</optgroup>
        {unused.length > 0 && <optgroup label="From the question library">{unused.map((f) => <option key={f.key} value={`field:${f.key}`}>{f.label}</option>)}</optgroup>}
        <optgroup label="Layout">
          {Object.entries(LAYOUT).map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          {!used.has("files") && <option value="files">File upload</option>}
        </optgroup>
        {["summary", "requester", "details"].some((t) => !used.has(t)) && (
          <optgroup label="Standard">{["summary", "requester", "details"].filter((t) => !used.has(t)).map((t) => <option key={t} value={t}>{STANDARD[t]}</option>)}</optgroup>
        )}
      </Select>
    </div>
  );
}
