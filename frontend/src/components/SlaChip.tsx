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
