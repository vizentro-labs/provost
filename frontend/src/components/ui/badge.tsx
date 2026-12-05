import { Archive, Bug, CalendarClock, CheckCircle2, CircleDot, ClipboardList, Eye, Flag, GitBranch, PauseCircle, Sparkles, TriangleAlert, Wrench, XCircle, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

const STATUS: Record<string, { icon: LucideIcon; cls: string }> = {
  new: { icon: Sparkles, cls: "bg-tint text-blue" },
  open: { icon: CircleDot, cls: "bg-tint text-blue" },
  pending: { icon: PauseCircle, cls: "bg-amber-tint text-amber" },
  resolved: { icon: CheckCircle2, cls: "bg-green-tint text-green" },
  closed: { icon: Archive, cls: "bg-paper text-mute" },
  cancelled: { icon: XCircle, cls: "bg-paper text-mute" },
  known_error: { icon: Bug, cls: "bg-amber-tint text-amber" },
  scheduled: { icon: CalendarClock, cls: "bg-tint text-blue" },
  implementing: { icon: Wrench, cls: "bg-tint text-blue" },
  review: { icon: Eye, cls: "bg-tint text-blue" },
};
export function Status({ s, className }: { s: string; className?: string }) {
  const m = STATUS[s] ?? STATUS.open, I = m.icon;
  return <span className={cn("inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-semibold", m.cls, className)}><I size={13} aria-hidden />{s.replace("_", " ")}</span>;
}

const KIND: Record<string, LucideIcon> = { incident: TriangleAlert, request: ClipboardList, problem: Bug, change: GitBranch };
export function KindTile({ kind, className }: { kind: string; className?: string }) {
  const I = KIND[kind] ?? TriangleAlert;
  return <span title={kind} className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-tint text-navy", className)}><I size={16} aria-label={kind} /></span>;
}

export function Priority({ p, className }: { p: number; className?: string }) {
  const tone = p === 1 ? "text-red" : p === 2 ? "text-amber" : "text-mute";
  const label = ["", "Critical", "High", "Medium", "Low"][p] ?? `P${p}`;
  return <span className={cn("inline-flex items-center gap-1 text-xs font-semibold", tone, className)} title={`Priority ${p}`}><Flag size={13} fill={p <= 2 ? "currentColor" : "none"} aria-hidden />{label}</span>;
}

export function Tag({ tone = "neutral", className, ...p }: React.HTMLAttributes<HTMLSpanElement> & { tone?: "neutral" | "ok" | "warn" }) {
  const t = { neutral: "bg-paper text-mute", ok: "bg-green-tint text-green", warn: "bg-amber-tint text-amber" }[tone];
  return <span className={cn("rounded-md px-2 py-0.5 text-xs font-semibold", t, className)} {...p} />;
}
