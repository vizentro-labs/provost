import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ArrowRight } from "lucide-react";
import { api, type Template } from "@/lib/api";
import { cn } from "@/lib/utils";
import type { ReactNode } from "react";

// Two forms always exist so anyone can ask for help; they go to the default service desk. Admin-built forms add to them.
export const BUILT_IN = [
  { to: "/portal/new/request", name: "Request a general ticket", description: "Access, equipment, software or any other request.", kind: "request" },
  { to: "/portal/new/incident", name: "Submit an incident", description: "Something is broken or not working as it should.", kind: "incident" },
];

export type Item = { key: string; to: string; name: string; description: string; kind: string; generic?: boolean };

/** Every item a requester can raise: the two built-in forms, then the published ones, filtered by a search term. */
export function usePortalItems(q = "") {
  const forms = useQuery({ queryKey: ["portal-forms"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });
  const match = (s: string) => s.toLowerCase().includes(q.trim().toLowerCase());
  const items: Item[] = [
    ...BUILT_IN.map((b) => ({ key: b.to, ...b, generic: true })),
    ...(forms.data?.data ?? []).filter((t) => t.slug && t.active && t.requester_visible).map((t) => ({ key: t.id, to: `/portal/f/${t.slug}`, name: t.name, description: t.description, kind: t.kind })),
  ].filter((i) => match(i.name + " " + i.description));
  return { items, isPending: forms.isPending };
}



/**
 * The portal's backdrop: the Provost mark taken apart. An open ring with its point, a second ring turning the other way,
 * and a field of dots. Flat colour, behind the content, and still under reduced motion.
 */
export function HeroShapes() {
  return (
    <svg aria-hidden className="pointer-events-none absolute inset-0 h-full w-full" viewBox="0 0 1200 420" preserveAspectRatio="xMidYMid slice">
      <defs>
        <pattern id="portal-dots" width="22" height="22" patternUnits="userSpaceOnUse"><circle cx="2" cy="2" r="1.5" fill="rgb(255 255 255 / 0.09)" /></pattern>
      </defs>
      <rect x="0" y="0" width="420" height="260" fill="url(#portal-dots)" />
      <rect x="860" y="270" width="340" height="150" fill="url(#portal-dots)" />
      <g className="spin-slow" style={{ transformOrigin: "1110px 120px" }}>
        <circle cx="1110" cy="120" r="150" fill="none" stroke="var(--color-blue)" strokeWidth="40" pathLength={100} strokeDasharray="80 20" strokeLinecap="round" className="draw-ring" />
      </g>
      <circle cx="1110" cy="120" r="30" fill="#fff" className="fade-in" style={{ animationDelay: "500ms" }} />
      <g className="spin-slower" style={{ transformOrigin: "120px 380px" }}>
        <circle cx="120" cy="380" r="130" fill="none" stroke="var(--color-navy-hi)" strokeWidth="26" pathLength={100} strokeDasharray="70 30" strokeLinecap="round" />
      </g>
      <circle cx="300" cy="90" r="9" fill="var(--color-blue)" />
      <circle cx="880" cy="350" r="6" fill="rgb(255 255 255 / 0.5)" />
    </svg>
  );
}


/** The Provost mark as a list bullet: the open ring, and its point arriving when the row is hovered. */
export function RingMark({ className, still }: { className?: string; still?: boolean }) {
  return (
    <svg viewBox="8 8 48 48" aria-hidden className={cn("h-4 w-4 shrink-0", className)}>
      <path d="M45.5 18.5A19 19 0 1 0 51 32" fill="none" stroke="currentColor" strokeWidth="7" strokeLinecap="round" />
      {!still && <circle cx="32" cy="32" r="6.5" fill="currentColor" className="origin-center scale-0 transition-transform duration-200 [transform-box:fill-box] group-hover:scale-100 group-focus-visible:scale-100" />}
    </svg>
  );
}

/** A list's colour: blue by default, red for something broken, green for something needed. Full class names, so Tailwind finds them. */
type Tone = "blue" | "red" | "green";
const TONE: Record<Tone, { text: string; rule: string; pill: string; row: string; title: string; arrow: string }> = {
  blue: { text: "text-blue", rule: "border-blue", pill: "bg-tint text-blue", row: "hover:bg-tint focus-visible:bg-tint", title: "group-hover:text-blue", arrow: "bg-tint text-blue group-hover:bg-blue group-hover:text-white" },
  red: { text: "text-red", rule: "border-red", pill: "bg-red-tint text-red", row: "hover:bg-red-tint focus-visible:bg-red-tint", title: "group-hover:text-red", arrow: "bg-red-tint text-red group-hover:bg-red group-hover:text-white" },
  green: { text: "text-green", rule: "border-green", pill: "bg-green-tint text-green", row: "hover:bg-green-tint focus-visible:bg-green-tint", title: "group-hover:text-green", arrow: "bg-green-tint text-green group-hover:bg-green group-hover:text-white" },
};

/** A heading for a portal list: coloured title, how many, an optional link, and the rule under it. */
export function ListHead({ title, count, tone = "blue", action }: { title: ReactNode; count?: number; tone?: Tone; action?: ReactNode }) {
  const t = TONE[tone];
  return (
    <div className={cn("mb-1.5 flex items-center gap-2 border-b-2 pb-2", t.rule)}>
      <h2 className={cn("text-[15px] font-bold", t.text)}>{title}</h2>
      {count !== undefined && <span className={cn("rounded-full px-2 text-[12px] font-semibold leading-5", t.pill)}>{count}</span>}
      {action && <span className="ml-auto">{action}</span>}
    </div>
  );
}

/** One row of a portal list: ring bullet, title and a line under it, anything extra, and the round arrow. Hover takes the list's colour. */
export function ListRow({ to, title, sub, aside, tone = "blue", index = 0 }: { to: string; title: ReactNode; sub?: ReactNode; aside?: ReactNode; tone?: Tone; index?: number }) {
  const t = TONE[tone];
  return (
    <li className="fade-in" style={{ animationDelay: `${Math.min(index, 10) * 30}ms` }}>
      <Link to={to} className={cn("group -mx-3 flex items-center gap-3.5 rounded-lg px-3 py-3 transition-colors", t.row)}>
        <RingMark className={cn("mt-0.5 self-start", t.text)} />
        <span className="min-w-0 flex-1">
          <span className={cn("block font-semibold transition-colors", t.title)}>{title}</span>
          {sub && <span className="mt-0.5 block text-mute">{sub}</span>}
        </span>
        {aside}
        <span className={cn("grid h-7 w-7 shrink-0 place-items-center rounded-full transition-colors", t.arrow)}><ArrowRight size={14} aria-hidden /></span>
      </Link>
    </li>
  );
}

/** Every service in two lists: something broken, and something needed. The general forms come last. */
export function ServiceIndex({ items, limit }: { items: Item[]; limit?: number }) {
  const order = (x: Item, y: Item) => Number(!!x.generic) - Number(!!y.generic);
  const broken = items.filter((i) => i.kind === "incident").sort(order);
  const need = items.filter((i) => i.kind !== "incident").sort(order);
  const cut = (a: Item[]) => (limit ? a.slice(0, limit) : a);
  const list = (a: Item[], tone: Tone) => <ul>{cut(a).map((it, i) => <ListRow key={it.key} to={it.to} title={it.name} sub={it.description} tone={tone} index={i} />)}</ul>;
  return (
    <div className="grid gap-x-12 gap-y-10 lg:grid-cols-2">
      {broken.length > 0 && <section aria-label="Something is broken"><ListHead title="Something is broken" count={broken.length} tone="red" />{list(broken, "red")}</section>}
      {need.length > 0 && <section aria-label="I need something"><ListHead title="I need something" count={need.length} tone="green" />{list(need, "green")}</section>}
    </div>
  );
}

/** A portal page heading: title and a line of context on the left, an optional search on the right. */
export function PortalPage({ title, description, band, children }: { title: string; description?: ReactNode; band?: ReactNode; children: ReactNode }) {
  return (
    <>
      <header className="mb-8 flex flex-wrap items-end justify-between gap-x-8 gap-y-4 border-b border-line pb-6">
        <div className="min-w-0">
          <h1 className="text-2xl font-bold tracking-[-0.02em]">{title}</h1>
          {description && <p className="mt-1.5 max-w-2xl text-[15px] text-mute [&_a]:font-medium [&_a]:text-blue [&_a:hover]:underline">{description}</p>}
        </div>
        {band && <div className="w-full sm:w-80">{band}</div>}
      </header>
      {children}
    </>
  );
}

export const STEP_NAMES = ["Sent", "In progress", "Resolved", "Closed"];
export const stepOf = (status: string) => (status === "closed" || status === "cancelled" ? 3 : status === "resolved" ? 2 : status === "new" ? 0 : 1);

/** Where a request stands, as four short segments: sent, in progress, resolved, closed. */
export function RequestTrack({ status }: { status: string }) {
  const at = stepOf(status);
  const done = at >= 2;
  return (
    <span className="flex items-center gap-2.5" aria-label={`Progress: ${STEP_NAMES[at]}`}>
      <span className="flex gap-0.5" aria-hidden>
        {STEP_NAMES.map((n, i) => <span key={n} className={cn("grow-x h-1 w-5 rounded-full", i <= at ? (done ? "bg-green" : "bg-blue") : "bg-line")} style={{ animationDelay: `${i * 80}ms` }} />)}
      </span>
      <span className={cn("w-20 text-[12.5px] font-medium", done ? "text-green" : at === 0 ? "text-mute" : "text-blue")}>{STEP_NAMES[at]}</span>
    </span>
  );
}

/** What each status means to the person who asked, in their words. */
export const SAYS: Record<string, string> = {
  new: "Waiting for someone to pick it up", open: "Someone is working on it", pending: "Waiting for your reply", resolved: "Marked as resolved. Reply if it is not fixed.",
  closed: "Closed", cancelled: "Cancelled", scheduled: "Scheduled", implementing: "Being carried out", review: "Being reviewed", known_error: "Known problem, being worked on",
};
