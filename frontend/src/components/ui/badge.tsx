import { Archive, Bug, CalendarClock, CheckCircle2, CircleDot, ClipboardList, Eye, GitBranch, PauseCircle, Sparkles, TriangleAlert, Wrench, XCircle, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

const words = (s: string) => { const t = s.replace(/_/g, " "); return t.charAt(0).toUpperCase() + t.slice(1); };

// Every state is an icon plus a word, coloured only where the colour means something.
const STATUS: Record<string, { icon: LucideIcon; cls: string }> = {
  new: { icon: Sparkles, cls: "text-blue" },
  open: { icon: CircleDot, cls: "text-blue" },
  pending: { icon: PauseCircle, cls: "text-amber" },
  resolved: { icon: CheckCircle2, cls: "text-green" },
  closed: { icon: Archive, cls: "text-mute" },
  cancelled: { icon: XCircle, cls: "text-mute" },
  known_error: { icon: Bug, cls: "text-amber" },
  scheduled: { icon: CalendarClock, cls: "text-blue" },
  implementing: { icon: Wrench, cls: "text-blue" },
  review: { icon: Eye, cls: "text-blue" },
};
export function Status({ s, className }: { s: string; className?: string }) {
  const m = STATUS[s] ?? STATUS.open!, I = m.icon;
  return <span className={cn("inline-flex items-center gap-1 whitespace-nowrap text-[12.5px] font-semibold", m.cls, className)}><I size={13} aria-hidden />{words(s)}</span>;
}

const KIND: Record<string, LucideIcon> = { incident: TriangleAlert, request: ClipboardList, problem: Bug, change: GitBranch };
/** The ticket type as an icon. Incidents carry the alert colour; the word is in the tooltip and the accessible name. */
export function KindTile({ kind, className }: { kind: string; className?: string }) {
  const I = KIND[kind] ?? TriangleAlert;
  return <span title={words(kind)} className={cn("inline-grid h-5 w-5 shrink-0 place-items-center", kind === "incident" ? "text-red" : "text-mute", className)}><I size={15} aria-label={words(kind)} /></span>;
}
/** The ticket type as icon and word. */
export function Kind({ kind, className }: { kind: string; className?: string }) {
  const I = KIND[kind] ?? TriangleAlert;
  return <span className={cn("inline-flex items-center gap-1 text-[12.5px] font-semibold", kind === "incident" ? "text-red" : "text-mute", className)}><I size={13} aria-hidden />{words(kind)}</span>;
}

/** Priority: a square that fills as it rises, plus the word. */
export function Priority({ p, className }: { p: number; className?: string }) {
  const label = ["", "Critical", "High", "Medium", "Low"][p] ?? `P${p}`;
  const box = p === 1 ? "bg-red" : p === 2 ? "bg-[#d9730d]" : p === 3 ? "bg-faint" : "border-[1.5px] border-faint";
  const tone = p === 1 ? "text-red" : p === 2 ? "text-amber" : "text-ink";
  return <span className={cn("inline-flex items-center gap-1.5 whitespace-nowrap text-[12.5px] font-medium", tone, className)} title={`Priority ${p}`}><i aria-hidden className={cn("inline-block h-[9px] w-[9px] rounded-[2px]", box)} />{label}</span>;
}

export function Tag({ tone = "neutral", className, ...p }: React.HTMLAttributes<HTMLSpanElement> & { tone?: "neutral" | "ok" | "warn" | "bad" | "info" | "agent" }) {
  const t = { neutral: "bg-paper text-mute border-line", ok: "bg-green-tint text-green border-transparent", warn: "bg-amber-tint text-amber border-transparent", bad: "bg-red-tint text-red border-transparent", info: "bg-tint text-blue border-transparent", agent: "bg-violet text-white border-transparent" }[tone];
  return <span className={cn("inline-flex h-5 items-center gap-1 whitespace-nowrap rounded border px-1.5 text-[11.5px] font-semibold [&_svg]:h-3 [&_svg]:w-3", t, className)} {...p} />;
}
