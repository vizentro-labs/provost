import { useEffect, useMemo, useRef, useState } from "react";
import type { Point } from "@/lib/reports";
import { cn } from "@/lib/utils";

// One series, one hue: the brand blue. Identity comes from labels, never colour alone; every chart has a table view.
const INK = "var(--color-blue)";

export const fmt = (v: number, metric?: string) =>
  metric === "avg_resolution_hours" ? (v >= 48 ? `${(v / 24).toFixed(1)} d` : `${v.toFixed(1)} h`) : Math.round(v).toLocaleString();

const still = () => typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

// Counts from the last value shown (zero on first draw) to the new one, easing out. Off under reduced motion.
function useCountUp(value: number, ms = 700) {
  const [shown, setShown] = useState(still() ? value : 0);
  const from = useRef(shown);
  useEffect(() => {
    if (still()) { setShown(value); return; }
    const start = performance.now(), a = from.current;
    let raf = 0;
    const tick = (t: number) => {
      const k = Math.min(1, (t - start) / ms), e = 1 - Math.pow(1 - k, 3);
      const v = a + (value - a) * e;
      from.current = v; setShown(v);
      if (k < 1) raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [value, ms]);
  return shown;
}

export function Stat({ value, metric, label }: { value: number; metric?: string; label: string }) {
  const shown = useCountUp(value);
  return (
    <div>
      <p className="display text-xl font-bold leading-none text-ink" aria-label={`${label}: ${fmt(value, metric)}`}><span aria-hidden>{fmt(shown, metric)}</span></p>
    </div>
  );
}

// Horizontal bars: names stay horizontal and readable, the value sits at the bar's end.
export function Bars({ points, metric, onPick }: { points: Point[]; metric?: string; onPick?: (p: Point) => void }) {
  const max = Math.max(1, ...points.map((p) => p.value));
  const [hot, setHot] = useState<string | null>(null);
  return (
    <ul className="space-y-1.5">
      {points.map((p, i) => {
        const Row = onPick ? "button" : "div";
        return (
          <li key={p.key}>
            <Row {...(onPick ? { onClick: () => onPick(p), type: "button" as const } : {})} onMouseEnter={() => setHot(p.key)} onMouseLeave={() => setHot(null)}
              className={cn("grid w-full grid-cols-[7rem_1fr_2.75rem] items-center gap-3 rounded-md px-1 py-0.5 text-left text-sm", onPick && "cursor-pointer hover:bg-paper")}>
              <span className="truncate text-ink" title={p.label}>{p.label}</span>
              <span className="h-3 rounded-r-[4px] bg-paper" aria-hidden>
                <span className="grow-x block h-3 rounded-r-[4px] transition-opacity" style={{ width: `${Math.max(2, (p.value / max) * 100)}%`, background: INK, opacity: hot && hot !== p.key ? 0.45 : 1, animationDelay: `${Math.min(i, 12) * 45}ms` }} />
              </span>
              <span className="fade-in text-right font-semibold tabular-nums" style={{ animationDelay: `${250 + Math.min(i, 12) * 45}ms` }}>{fmt(p.value, metric)}</span>
            </Row>
          </li>
        );
      })}
    </ul>
  );
}

// Fills days that had no tickets with zero so the line shows quiet days, not a false straight run.
export function fillDays(points: Point[], days: number): Point[] {
  if (!days || !points.length) return points;
  const have = new Map(points.map((p) => [p.key, p.value]));
  const out: Point[] = [];
  const end = new Date(); end.setUTCHours(0, 0, 0, 0);
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(end.getTime() - i * 86400000).toISOString().slice(0, 10);
    out.push({ key: d, label: d, value: have.get(d) ?? 0 });
  }
  return out;
}

export function Line({ points, metric }: { points: Point[]; metric?: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(480);
  const [hover, setHover] = useState<number | null>(null);
  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(200, Math.floor(e!.contentRect.width))));
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);
  const H = 168, L = 34, R = 8, T = 10, B = 22;
  const max = useMemo(() => { const m = Math.max(1, ...points.map((p) => p.value)); const step = Math.pow(10, Math.floor(Math.log10(m))); return Math.ceil(m / step) * step; }, [points]);
  const x = (i: number) => L + (points.length <= 1 ? (w - L - R) / 2 : (i / (points.length - 1)) * (w - L - R));
  const y = (v: number) => T + (1 - v / max) * (H - T - B);
  const d = points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(p.value).toFixed(1)}`).join(" ");
  const area = points.length > 1 ? `${d} L${x(points.length - 1).toFixed(1)} ${y(0)} L${x(0).toFixed(1)} ${y(0)} Z` : "";
  const pick = (e: React.PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = Math.round(((e.clientX - r.left - L) / (w - L - R)) * (points.length - 1));
    setHover(Math.min(points.length - 1, Math.max(0, i)));
  };
  const h = hover != null ? points[hover] : null;
  const ticks = [0, max / 2, max];
  const xl = [0, Math.floor((points.length - 1) / 2), points.length - 1].filter((v, i, a) => a.indexOf(v) === i && points[v]);
  return (
    <div ref={box} className="relative">
      <svg width={w} height={H} role="img" aria-label={`Trend, ${points.length} points`} onPointerMove={pick} onPointerLeave={() => setHover(null)}>
        {ticks.map((t) => (
          <g key={t}>
            <line x1={L} x2={w - R} y1={y(t)} y2={y(t)} stroke="var(--color-line)" strokeWidth={1} />
            <text x={L - 6} y={y(t) + 4} textAnchor="end" fontSize={11} fill="var(--color-mute)">{fmt(t, metric)}</text>
          </g>
        ))}
        {xl.map((i) => <text key={i} x={x(i)} y={H - 6} textAnchor={i === 0 ? "start" : i === points.length - 1 ? "end" : "middle"} fontSize={11} fill="var(--color-mute)">{points[i]!.label.slice(5) || points[i]!.label}</text>)}
        {area && <path d={area} fill="var(--color-tint)" className="fade-in" style={{ animationDelay: "500ms" }} />}
        <path d={d} pathLength={1} className="draw" fill="none" stroke={INK} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
        {h && hover != null && (
          <g>
            <line x1={x(hover)} x2={x(hover)} y1={T} y2={H - B} stroke="var(--color-mute)" strokeWidth={1} strokeDasharray="3 3" />
            <circle cx={x(hover)} cy={y(h.value)} r={5} fill={INK} stroke="#fff" strokeWidth={2} />
          </g>
        )}
        <rect x={L} y={0} width={w - L - R} height={H} fill="transparent" />
      </svg>
      {h && hover != null && (
        <div className="pointer-events-none absolute top-0 z-10 rounded-lg bg-ink px-2.5 py-1.5 text-xs text-white shadow-lg" style={{ left: Math.min(Math.max(0, x(hover) - 40), w - 110) }}>
          <span className="block text-white/70">{h.label}</span><span className="font-semibold">{fmt(h.value, metric)}</span>
        </div>
      )}
    </div>
  );
}

export function PointsTable({ points, metric, first }: { points: Point[]; metric?: string; first: string }) {
  return (
    <table className="w-full text-left text-sm">
      <thead><tr className="text-mute"><th className="py-1 pr-3 font-semibold">{first}</th><th className="py-1 text-right font-semibold">Value</th></tr></thead>
      <tbody>{points.map((p) => <tr key={p.key} className="border-t border-line"><td className="py-1 pr-3">{p.label}</td><td className="py-1 text-right tabular-nums">{fmt(p.value, metric)}</td></tr>)}</tbody>
    </table>
  );
}
