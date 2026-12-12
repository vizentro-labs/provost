import { Link } from "react-router-dom";
import { ArrowUpRight, Lightbulb } from "lucide-react";
import { useFeatured, useSuggested, type Article } from "@/lib/kb";
import { RingMark } from "@/components/portal";
import type { FormTone } from "@/components/FormLayout";
import { cn } from "@/lib/utils";

// The rail takes the form's colour. Full class names, so Tailwind finds them.
const COLOUR: Record<FormTone, { text: string; row: string; title: string; badge: string; lit: string; edge: string }> = {
  blue: { text: "text-blue", row: "hover:bg-tint", title: "group-hover:text-blue", badge: "bg-tint text-blue", lit: "bg-blue text-white", edge: "border-blue/30" },
  red: { text: "text-red", row: "hover:bg-red-tint", title: "group-hover:text-red", badge: "bg-red-tint text-red", lit: "bg-red text-white", edge: "border-red/30" },
  green: { text: "text-green", row: "hover:bg-green-tint", title: "group-hover:text-green", badge: "bg-green-tint text-green", lit: "bg-green text-white", edge: "border-green/30" },
};

/** One box of the rail: a white card with a heading. */
const Box = ({ title, icon, edge, children }: { title: string; icon?: React.ReactNode; edge?: string; children: React.ReactNode }) => (
  <section className={cn("rounded-xl border bg-white p-4", edge ?? "border-line")}>
    <h2 className="mb-2 flex items-center gap-2 text-[13px] font-semibold text-ink">{icon}{title}</h2>
    {children}
  </section>
);

/**
 * Beside every ticket form, in three boxes: the articles that match the summary as it is typed, so a person can fix it
 * before sending; the popular answers; and the other places to go. Articles open in a new tab so nothing typed is lost.
 */
export function HelpRail({ typing, staff, tone = "blue" }: { typing: string; staff?: boolean; tone?: FormTone }) {
  const c = COLOUR[tone];
  const base = staff ? "/knowledge" : "/portal/help";
  const featured = useFeatured();
  const found = useSuggested(typing);
  const hits: Article[] = found.data?.data ?? [];
  const asked = typing.trim().length >= 4;
  const pinned = (featured.data?.data ?? []).filter((a) => !hits.some((h) => h.id === a.id)).slice(0, 4);

  const Row = ({ to, label, hint, external }: { to: string; label: string; hint?: string; external?: boolean }) => (
    <li>
      <Link to={to} {...(external ? { target: "_blank", rel: "noopener noreferrer" } : {})} className={cn("group -mx-2 flex items-start gap-2.5 rounded-md px-2 py-1.5", c.row)}>
        <RingMark still className={cn("mt-[3px] h-3.5 w-3.5", c.text)} />
        <span className="min-w-0 flex-1">
          <span className={cn("block font-medium text-ink", c.title)}>{label}</span>
          {hint && <span className="line-clamp-2 text-[12.5px] text-mute">{hint}</span>}
        </span>
        {external && <ArrowUpRight size={14} className={cn("mt-0.5 shrink-0 text-faint", c.title)} aria-label="Opens in a new tab" />}
      </Link>
    </li>
  );

  return (
    <div className="flex flex-col gap-4">
      <div aria-live="polite">
        <Box title={hits.length ? "This might fix it" : "Answers as you type"} edge={hits.length ? c.edge : undefined}
          icon={<span className={cn("grid h-6 w-6 place-items-center rounded-full", hits.length ? c.lit : c.badge)}><Lightbulb size={13} aria-hidden /></span>}>
          {hits.length > 0
            ? <ul>{hits.map((a) => <Row key={a.id} to={`${base}/${a.slug}`} label={a.title} hint={a.summary} external />)}</ul>
            : <p className="text-[12.5px] text-mute">{asked && !found.isFetching ? "No help article matches the summary. Send it and the service desk will take it from here." : "Write the summary and any help articles that match it show up here."}</p>}
        </Box>
      </div>
      {pinned.length > 0 && (
        <Box title="Popular answers"><ul>{pinned.map((a) => <Row key={a.id} to={`${base}/${a.slug}`} label={a.title} external />)}</ul></Box>
      )}
      <Box title="Useful links">
        <ul>
          <Row to={base} label={staff ? "Knowledge base" : "All help articles"} />
          {!staff && <Row to="/portal/catalog" label="Browse services" hint="Everything you can ask for." />}
          {!staff && <Row to="/portal/requests" label="My requests" hint="See where your tickets stand." />}
          {staff && <Row to="/queue" label="My queue" />}
        </ul>
      </Box>
    </div>
  );
}
