import { CheckCircle2, Clock, PauseCircle, TriangleAlert } from "lucide-react";
import { cn } from "@/lib/utils";
import type { Row } from "@/lib/reports";

const span = (ms: number) => {
  const m = Math.max(1, Math.round(Math.abs(ms) / 60000));
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  return h < 48 ? `${h}h ${m % 60 ? `${m % 60}m` : ""}`.trim() : `${Math.round(h / 24)}d`;
};

/** Time left on the resolution clock. Always icon plus words, never colour alone. */
export function SlaChip({ state, due, className }: { state: Row["sla_state"]; due: string | null; className?: string }) {
  if (state === "none" || (!due && state !== "paused")) return <span className={cn("text-mute", className)}>No SLA</span>;
  const left = due ? new Date(due).getTime() - Date.now() : 0;
  const base = "inline-flex items-center gap-1 whitespace-nowrap text-xs font-semibold";
  if (state === "met") return <span className={cn(base, "text-green", className)}><CheckCircle2 size={13} aria-hidden />Met</span>;
  if (state === "paused") return <span className={cn(base, "text-amber", className)}><PauseCircle size={13} aria-hidden />Paused</span>;
  if (state === "breached" || left < 0) return <span className={cn(base, "text-red", className)}><TriangleAlert size={13} aria-hidden />Breached {span(left)} ago</span>;
  return <span className={cn(base, left < 3_600_000 ? "text-amber" : "text-mute", className)}><Clock size={13} aria-hidden />{span(left)} left</span>;
}

// The queue's signature: every row's SLA drawn on one shared axis, now ± 6 hours, so "now" is the same x in every row
// and a line runs straight down the list. The bar runs from when the ticket was opened to its target; time past the
// target is red. The words beside it carry the meaning, so the bar is decoration for anyone who cannot see it.
const SPAN_H = 6;
const pos = (t: number) => Math.max(0, Math.min(100, 50 + ((t - Date.now()) / 3_600_000 / SPAN_H) * 50));

export function slaWords(state: Row["sla_state"], due: string | null): { text: string; tone: "over" | "warn" | "ok" | "none" | "met" | "paused" } {
  if (state === "met") return { text: "Met", tone: "met" };
  if (state === "paused") return { text: "Paused", tone: "paused" };
  if (state === "none" || !due) return { text: "No target", tone: "none" };
  const left = new Date(due).getTime() - Date.now();
  if (state === "breached" || left < 0) return { text: `${span(left)} over`, tone: "over" };
  return { text: span(left), tone: left < 3_600_000 ? "warn" : "ok" };
}

export function SlaAxis({ state, due, created }: { state: Row["sla_state"]; due: string | null; created: string }) {
  const w = slaWords(state, due);
  const start = pos(new Date(created).getTime());
  const end = due ? pos(new Date(due).getTime()) : 50;
  const over = w.tone === "over";
  return (
    <div className="grid h-11 grid-cols-[minmax(0,1fr)_68px] items-center gap-2" title={w.tone === "none" ? "No target" : due ? `Target ${new Date(due).toLocaleString()}` : undefined}>
      <div className="relative h-full" aria-hidden>
        <span className="absolute inset-x-0 top-1/2 h-px bg-line" />
        {w.tone !== "none" && w.tone !== "met" && (
          w.tone === "paused"
            ? <span className="absolute top-[calc(50%-3px)] h-1.5 rounded-[1px] border border-dashed border-faint" style={{ left: `${start}%`, width: `${Math.max(2, 50 - start)}%` }} />
            : <>
                <span className={cn("absolute top-[calc(50%-3px)] h-1.5 rounded-[1px]", over ? "bg-[#f1a29c]" : w.tone === "warn" ? "bg-[#f0b25c]" : "bg-[#9fb6ee]")} style={{ left: `${start}%`, width: `${Math.max(1, end - start)}%` }} />
                {over && <span className="absolute top-[calc(50%-3px)] h-1.5 bg-red" style={{ left: `${end}%`, width: `${Math.max(1, 50 - end)}%` }} />}
                {due && <span className="absolute top-[calc(50%-7px)] h-3.5 w-0.5 bg-ink" style={{ left: `${end}%` }} />}
              </>
        )}
        <span className="absolute inset-y-0 left-1/2 w-px bg-blue/55" />
      </div>
      <span className={cn("text-right text-xs font-semibold tabular-nums", over ? "text-red" : w.tone === "warn" ? "text-amber" : w.tone === "met" ? "text-green" : w.tone === "ok" ? "font-medium text-ink" : "font-normal text-mute")}>
        {over && <TriangleAlert size={12} className="mr-0.5 inline align-[-2px]" aria-hidden />}{w.text}
      </span>
    </div>
  );
}

/** The header for the axis column: "now" pinned to the line. */
export function SlaAxisHead() {
  const now = new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_68px] items-center gap-2">
      <div className="relative h-5"><span className="absolute left-1/2 top-0.5 -translate-x-1/2 whitespace-nowrap rounded-[3px] bg-blue px-1.5 text-[10.5px] font-semibold leading-4 text-white">Now {now}</span></div>
      <span className="text-right">Target</span>
    </div>
  );
}
