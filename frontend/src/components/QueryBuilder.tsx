import { useEffect, useRef } from "react";
import { Plus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DIMENSIONS, FIELDS, METRICS, OPS, PERIODS, type Filter, type ReportQuery } from "@/lib/reports";
import { useDirectory } from "@/lib/directory";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";

export const selectCls = "h-9 rounded-lg border border-line bg-white px-2.5 text-sm text-ink focus-visible:border-blue";

function MultiPick({ options, value, onChange, label }: { options: { id: string; label: string }[]; value: string[]; onChange: (v: string[]) => void; label: string }) {
  const chosen = options.filter((o) => value.includes(o.id)).map((o) => o.label);
  const el = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const close = (e: Event) => { if (el.current?.open && (e instanceof KeyboardEvent ? e.key === "Escape" : !el.current.contains(e.target as Node))) el.current.open = false; };
    document.addEventListener("pointerdown", close); document.addEventListener("keydown", close);
    return () => { document.removeEventListener("pointerdown", close); document.removeEventListener("keydown", close); };
  }, []);
  return (
    <details ref={el} className="group relative">
      <summary className={cn(selectCls, "flex min-w-40 max-w-64 cursor-pointer list-none items-center truncate")} aria-label={label}>
        <span className="truncate">{chosen.length ? chosen.join(", ") : <span className="text-mute">Choose…</span>}</span>
      </summary>
      <div className="absolute left-0 z-20 mt-1 max-h-60 w-60 overflow-y-auto rounded-xl border border-line bg-white p-1.5 shadow-xl">
        {options.map((o) => (
          <label key={o.id} className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-paper">
            <Checkbox checked={value.includes(o.id)} onChange={(e) => onChange(e.target.checked ? [...value, o.id] : value.filter((x) => x !== o.id))} />
            {o.label}
          </label>
        ))}
        {!options.length && <p className="px-2 py-1.5 text-sm text-mute">Nothing to choose from.</p>}
      </div>
    </details>
  );
}

function FilterRow({ f, onChange, onRemove }: { f: Filter; onChange: (f: Filter) => void; onRemove: () => void }) {
  const { teams, people } = useDirectory();
  const spec = FIELDS.find((x) => x.id === f.field)!;
  const needsValue = f.op !== "is_null" && f.op !== "not_null";
  const list = f.op === "in" || f.op === "not_in";
  const options =
    spec.kind === "team" ? teams.map((t) => ({ id: t.id, label: t.name })) :
    spec.kind === "person" ? [{ id: "me", label: "Me" }, ...people.map((p) => ({ id: p.id, label: p.name || p.email || p.id }))] :
    spec.options ?? [];
  const asStrings = (Array.isArray(f.value) ? f.value : []).map(String);
  const setField = (field: string) => { const s = FIELDS.find((x) => x.id === field)!; onChange({ field, op: s.ops[0]!, value: s.ops[0] === "in" || s.ops[0] === "not_in" ? [] : "" }); };
  const setOp = (op: string) => onChange({ field: f.field, op, value: op === "in" || op === "not_in" ? [] : op === "is_null" || op === "not_null" ? undefined : "" });
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Select className={selectCls} value={f.field} onChange={(e) => setField(e.target.value)} aria-label="Field">{FIELDS.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}</Select>
      <Select className={selectCls} value={f.op} onChange={(e) => setOp(e.target.value)} aria-label="Condition">{spec.ops.map((o) => <option key={o} value={o}>{OPS[o]}</option>)}</Select>
      {needsValue && list && (
        <MultiPick label={`${spec.label} values`} options={options} value={asStrings} onChange={(v) => onChange({ ...f, value: spec.kind === "priority" ? v.map(Number) : v })} />
      )}
      {needsValue && !list && spec.kind === "date" && <Input type="date" className="w-40" value={String(f.value ?? "")} onChange={(e) => onChange({ ...f, value: e.target.value })} aria-label="Date" />}
      {needsValue && !list && spec.kind !== "date" && <Input className="w-48" value={String(f.value ?? "")} onChange={(e) => onChange({ ...f, value: e.target.value })} aria-label="Value" />}
      <button type="button" onClick={onRemove} aria-label="Remove condition" className="grid h-8 w-8 cursor-pointer place-items-center rounded-lg text-mute hover:bg-paper hover:text-red"><X size={16} aria-hidden /></button>
    </div>
  );
}

export function QueryBuilder({ value, onChange, aggregate = true }: { value: ReportQuery; onChange: (q: ReportQuery) => void; aggregate?: boolean }) {
  const set = (p: Partial<ReportQuery>) => onChange({ ...value, ...p });
  return (
    <div className="space-y-3">
      <div className="space-y-2">
        {value.filters.length === 0 && <p className="text-sm text-mute">No conditions: every ticket you can see.</p>}
        {value.filters.map((f, i) => (
          <FilterRow key={i} f={f} onChange={(n) => set({ filters: value.filters.map((x, j) => (j === i ? n : x)) })} onRemove={() => set({ filters: value.filters.filter((_, j) => j !== i) })} />
        ))}
        <Button size="sm" onClick={() => set({ filters: [...value.filters, { field: "status", op: "in", value: [] }] })}><Plus size={14} aria-hidden />Add condition</Button>
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <label className="flex items-center gap-2 text-sm">Created
          <Select className={selectCls} value={value.days ?? 0} onChange={(e) => set({ days: Number(e.target.value) })}>{PERIODS.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}</Select>
        </label>
        {aggregate && <>
          <label className="flex items-center gap-2 text-sm">Measure
            <Select className={selectCls} value={value.metric ?? "count"} onChange={(e) => set({ metric: e.target.value })}>{METRICS.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}</Select>
          </label>
          <label className="flex items-center gap-2 text-sm">Group by
            <Select className={selectCls} value={value.group_by ?? ""} onChange={(e) => set({ group_by: e.target.value })}>{DIMENSIONS.map((d) => <option key={d.id} value={d.id}>{d.label}</option>)}</Select>
          </label>
        </>}
      </div>
    </div>
  );
}

// Drops conditions that are not finished yet, so half-built rows never reach the server.
export function ready(q: ReportQuery): ReportQuery {
  return {
    ...q,
    filters: q.filters.filter((f) => {
      if (f.op === "is_null" || f.op === "not_null") return true;
      if (Array.isArray(f.value)) return f.value.length > 0;
      return f.value !== undefined && f.value !== "";
    }),
  };
}
