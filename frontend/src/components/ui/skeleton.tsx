import { useEffect, useState } from "react";
import { cn } from "@/lib/utils";

/** One grey block standing in for content. Decorative: the group around it carries the label. */
export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={cn("animate-pulse rounded-md bg-line/70", className)} />;
}

export type Shape = "lines" | "list" | "table" | "cards" | "ticket" | "block";

const n = (count: number) => Array.from({ length: count }, (_, i) => i);

function Drawing({ shape }: { shape: Shape }) {
  switch (shape) {
    case "list":
      return <div className="divide-y divide-line rounded-xl border border-line">{n(5).map((i) => <div key={i} className="space-y-2 px-4 py-3"><Skeleton className="h-4 w-1/2" /><Skeleton className="h-3 w-1/3" /></div>)}</div>;
    case "table":
      return <div className="divide-y divide-line rounded-xl border border-line">{n(6).map((i) => <div key={i} className="grid grid-cols-[2fr_1fr_1fr] gap-4 px-3 py-3"><Skeleton className="h-4" /><Skeleton className="h-4" /><Skeleton className="h-4" /></div>)}</div>;
    case "cards":
      return <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">{n(8).map((i) => <div key={i} className="space-y-3 rounded-xl border border-line p-4"><Skeleton className="h-3 w-1/2" /><Skeleton className="h-8 w-1/3" /></div>)}</div>;
    case "ticket":
      return <div className="space-y-5"><Skeleton className="h-3 w-24" /><Skeleton className="h-7 w-3/4" /><div className="flex gap-2"><Skeleton className="h-6 w-20" /><Skeleton className="h-6 w-20" /></div>{n(3).map((i) => <div key={i} className="space-y-2"><Skeleton className="h-4" /><Skeleton className="h-4 w-5/6" /></div>)}</div>;
    case "block":
      return <Skeleton className="h-24" />;
    default:
      return <div className="max-w-xl space-y-3"><Skeleton className="h-4 w-2/3" /><Skeleton className="h-4" /><Skeleton className="h-4 w-5/6" /></div>;
  }
}

/**
 * A placeholder shaped like what is coming. It waits 200 ms before drawing, so a fast load does not flicker.
 * Screen readers get the label straight away.
 */
export function Loading({ label = "Loading…", shape = "lines", className }: { label?: string; shape?: Shape; className?: string }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setSlow(true), 200);
    return () => clearTimeout(t);
  }, []);
  return (
    <div role="status" className={className}>
      <span className="sr-only">{label}</span>
      {slow && <Drawing shape={shape} />}
    </div>
  );
}
