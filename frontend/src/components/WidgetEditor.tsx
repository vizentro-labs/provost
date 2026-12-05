import { useState } from "react";
import { BarChart3, Hash, LineChart, Table2, type LucideIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { QueryBuilder, selectCls } from "@/components/QueryBuilder";
import { WidgetBody } from "@/components/WidgetCard";
import { uid, type Widget, type WidgetType } from "@/lib/reports";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";

const TYPES: { id: WidgetType; label: string; hint: string; icon: LucideIcon }[] = [
  { id: "stat", label: "Number", hint: "One figure", icon: Hash },
  { id: "bar", label: "Bars", hint: "Compare groups", icon: BarChart3 },
  { id: "line", label: "Trend", hint: "Change over time", icon: LineChart },
  { id: "table", label: "Ticket list", hint: "The tickets themselves", icon: Table2 },
];

const fresh = (): Widget => ({ id: uid(), type: "bar", title: "", span: 1, query: { filters: [], metric: "count", group_by: "status" } });

// Picks a sensible grouping when the type changes, so the preview is never an invalid combination.
function retype(w: Widget, type: WidgetType): Widget {
  const q = { ...w.query };
  if (type === "line") q.group_by = "created_day";
  else if (type === "stat") q.group_by = "";
  else if (type === "bar" && (!q.group_by || q.group_by.startsWith("created_"))) q.group_by = "status";
  if (type === "table") { q.mode = "rows"; q.sort ||= "priority"; q.limit ||= 10; } else q.mode = "aggregate";
  return { ...w, type, query: q, span: type === "table" || type === "line" ? Math.max(w.span, 2) : w.span };
}

export function WidgetEditor({ initial, onSave, onClose }: { initial?: Widget; onSave: (w: Widget) => void; onClose: () => void }) {
  const [w, setW] = useState<Widget>(initial ?? fresh());
  const title = w.title.trim();
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={initial ? "Edit widget" : "Add widget"} className="top-[6%] max-h-[88vh] w-[min(94vw,46rem)] overflow-y-auto">
        <fieldset className="mb-4">
          <legend className="mb-1.5 text-sm font-semibold">Show it as</legend>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {TYPES.map(({ id, label, hint, icon: I }) => (
              <button key={id} type="button" aria-pressed={w.type === id} onClick={() => setW(retype(w, id))}
                className={cn("flex cursor-pointer flex-col items-start gap-0.5 rounded-lg border p-2.5 text-left", w.type === id ? "border-blue bg-tint" : "border-line hover:bg-paper")}>
                <span className="flex items-center gap-1.5 text-sm font-semibold"><I size={16} aria-hidden />{label}</span><span className="text-xs text-mute">{hint}</span>
              </button>
            ))}
          </div>
        </fieldset>
        <div className="mb-4 flex flex-wrap gap-3">
          <label className="min-w-48 flex-1 text-sm font-semibold">Title<Input className="mt-1 font-normal" value={w.title} onChange={(e) => setW({ ...w, title: e.target.value })} placeholder="e.g. Open network incidents" /></label>
          <label className="text-sm font-semibold">Width
            <Select className={cn(selectCls, "mt-1 block font-normal")} value={w.span} onChange={(e) => setW({ ...w, span: Number(e.target.value) })}>
              <option value={1}>One third</option><option value={2}>Two thirds</option><option value={3}>Full width</option>
            </Select>
          </label>
        </div>
        <h3 className="mb-2 text-sm font-semibold">Which tickets</h3>
        <QueryBuilder value={w.query} onChange={(q) => setW({ ...w, query: q })} aggregate={w.type !== "table"} />
        <div className="mt-4 rounded-xl border border-line bg-paper/60 p-3">
          <p className="mb-2 text-xs text-mute">Preview, with the tickets you can see</p>
          <WidgetBody w={w} />
        </div>
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!title} onClick={() => onSave({ ...w, title })}>{initial ? "Save widget" : "Add to dashboard"}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
