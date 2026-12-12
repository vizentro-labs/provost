import { useEffect, useState } from "react";
import { cn } from "@/lib/utils";

/** One grey block standing in for content, with a soft band sweeping across it. Decorative: the group around it carries the label. */
export function Skeleton({ className, style }: { className?: string; style?: React.CSSProperties }) {
  return <div aria-hidden className={cn("skeleton rounded-md", className)} style={style} />;
}

export type Shape = "lines" | "list" | "table" | "rows" | "cards" | "ticket" | "block" | "form" | "stat" | "bars" | "line" | "dashboard";

const n = (count: number) => Array.from({ length: count }, (_, i) => i);
const BAR_WIDTHS = [86, 64, 52, 38, 24];

// The skeletons of one widget body, shaped like the chart that will replace them.
function WidgetShape({ type }: { type: "stat" | "bars" | "line" | "table" }) {
  if (type === "stat") return <Skeleton className="h-7 w-24" />;
  if (type === "bars") return <div className="space-y-2.5">{BAR_WIDTHS.map((w) => <div key={w} className="grid grid-cols-[7rem_1fr_2.75rem] items-center gap-3 px-1"><Skeleton className="h-3 w-20" /><Skeleton className="h-3" style={{ width: `${w}%` }} /><Skeleton className="ml-auto h-3 w-6" /></div>)}</div>;
  if (type === "line") {
    return (
      <div className="relative h-[168px] pl-9">
        {n(3).map((i) => <div key={i} className="absolute left-9 right-2 border-t border-line" style={{ top: 10 + i * 68 }} />)}
        <svg aria-hidden viewBox="0 0 100 40" preserveAspectRatio="none" className="absolute inset-y-3 left-9 right-2 h-[136px] w-[calc(100%-2.75rem)]">
          <path d="M0 30 L14 26 L28 28 L42 18 L56 21 L70 12 L84 16 L100 8" fill="none" stroke="var(--color-line)" strokeWidth="3" vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
        </svg>
        <Skeleton className="absolute inset-y-3 left-9 right-2 opacity-40" />
      </div>
    );
  }
  return <div className="space-y-3">{n(5).map((i) => <div key={i} className="grid grid-cols-[1.5rem_5rem_1fr_4rem] items-center gap-3"><Skeleton className="h-4 w-4" /><Skeleton className="h-3.5" /><Skeleton className="h-3.5" /><Skeleton className="h-3.5" /></div>)}</div>;
}

function Drawing({ shape }: { shape: Shape }) {
  switch (shape) {
    case "list":
      return <div className="divide-y divide-line-soft overflow-hidden rounded-lg border border-line bg-white">{n(5).map((i) => <div key={i} className="space-y-2 px-4 py-3.5"><Skeleton className="h-3.5 w-1/2" /><Skeleton className="h-3 w-1/3" /></div>)}</div>;
    case "table":
      return <div className="divide-y divide-line-soft overflow-hidden rounded-lg border border-line bg-white">{n(7).map((i) => <div key={i} className="grid grid-cols-[1rem_2fr_1fr_1fr] items-center gap-4 px-4 py-3.5"><Skeleton className="h-4 w-4" /><Skeleton className="h-3.5" /><Skeleton className="h-3.5" /><Skeleton className="h-3.5" /></div>)}</div>;
    case "rows":
      return <div className="divide-y divide-line-soft">{n(7).map((i) => <div key={i} className="grid grid-cols-[1rem_2fr_1fr_1fr] items-center gap-4 py-3.5"><Skeleton className="h-4 w-4" /><Skeleton className="h-3.5" style={{ width: `${90 - (i % 3) * 18}%` }} /><Skeleton className="h-3.5 w-2/3" /><Skeleton className="h-3.5 w-1/2" /></div>)}</div>;
    case "cards":
      return <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">{n(8).map((i) => <div key={i} className="space-y-3 rounded-lg border border-line bg-white p-4"><Skeleton className="h-3 w-1/2" /><Skeleton className="h-7 w-1/3" /></div>)}</div>;
    case "form":
      return <div className="max-w-2xl space-y-5 rounded-lg border border-line bg-white p-5">{n(4).map((i) => <div key={i} className="space-y-2"><Skeleton className="h-3 w-28" /><Skeleton className="h-8" /></div>)}<Skeleton className="h-8 w-28" /></div>;
    case "ticket":
      return <div className="space-y-5"><Skeleton className="h-3 w-24" /><Skeleton className="h-7 w-3/4" /><div className="flex gap-2"><Skeleton className="h-7 w-20" /><Skeleton className="h-7 w-20" /></div>{n(3).map((i) => <div key={i} className="space-y-2"><Skeleton className="h-3.5" /><Skeleton className="h-3.5 w-5/6" /></div>)}</div>;
    case "block":
      return <Skeleton className="h-24" />;
    case "stat":
    case "bars":
    case "line":
      return <WidgetShape type={shape === "bars" ? "bars" : shape} />;
    case "dashboard": {
      const cards: { span: string; type: "stat" | "bars" | "line" | "table" }[] = [
        { span: "", type: "stat" }, { span: "", type: "stat" }, { span: "", type: "stat" },
        { span: "md:col-span-2", type: "line" }, { span: "", type: "bars" }, { span: "md:col-span-3", type: "table" },
      ];
      return (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          {cards.map((c, i) => <div key={i} className={cn("rounded-xl border border-line bg-white p-4", c.span)}><Skeleton className="mb-4 h-3 w-32" /><WidgetShape type={c.type} /></div>)}
        </div>
      );
    }
    default:
      return <div className="max-w-xl space-y-3"><Skeleton className="h-3.5 w-2/3" /><Skeleton className="h-3.5" /><Skeleton className="h-3.5 w-5/6" /></div>;
  }
}

/**
 * A placeholder shaped like what is coming. It waits 150 ms before drawing, so a fast load does not flicker.
 * Screen readers get the label straight away.
 */
export function Loading({ label = "Loading…", shape = "lines", className }: { label?: string; shape?: Shape; className?: string }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setSlow(true), 150);
    return () => clearTimeout(t);
  }, []);
  return (
    <div role="status" className={className}>
      <span className="sr-only">{label}</span>
      {slow && <div className="fade-in"><Drawing shape={shape} /></div>}
    </div>
  );
}
