import { Link } from "react-router-dom";
import { BookOpen, ExternalLink, Lightbulb, Star } from "lucide-react";
import { useFeatured, useSuggested, type Article } from "@/lib/kb";

const Section = ({ icon: I, title, children }: { icon: typeof Star; title: string; children: React.ReactNode }) => (
  <section className="mb-6">
    <h2 className="mb-2 flex items-center gap-1.5 text-sm font-semibold text-mute"><I size={14} aria-hidden />{title}</h2>
    {children}
  </section>
);

const Row = ({ to, label, hint, external }: { to: string; label: string; hint?: string; external?: boolean }) => (
  <li>
    <Link to={to} {...(external ? { target: "_blank", rel: "noopener noreferrer" } : {})} className="group flex items-start gap-2 rounded-lg px-2 py-1.5 hover:bg-white">
      <span className="min-w-0 flex-1"><span className="block font-medium text-navy group-hover:underline">{label}</span>{hint && <span className="line-clamp-2 text-sm text-mute">{hint}</span>}</span>
      {external && <ExternalLink size={13} className="mt-1 shrink-0 text-mute" aria-hidden />}
    </Link>
  </li>
);

/**
 * Beside every ticket form: answers that match what is being typed, the featured articles, and links to other areas.
 * Articles open in a new tab so nothing typed is lost (the form is saved as a draft anyway).
 */
export function HelpRail({ typing, staff }: { typing: string; staff?: boolean }) {
  const base = staff ? "/knowledge" : "/portal/help";
  const featured = useFeatured();
  const found = useSuggested(typing);
  const hits: Article[] = found.data?.data ?? [];
  const pinned = (featured.data?.data ?? []).filter((a) => !hits.some((h) => h.id === a.id));
  return (
    <div>
      {hits.length > 0 && (
        <Section icon={Lightbulb} title="These might help">
          <ul className="-mx-2">{hits.map((a) => <Row key={a.id} to={`${base}/${a.slug}`} label={a.title} hint={a.summary} external />)}</ul>
        </Section>
      )}
      {pinned.length > 0 && (
        <Section icon={Star} title="Popular answers">
          <ul className="-mx-2">{pinned.map((a) => <Row key={a.id} to={`${base}/${a.slug}`} label={a.title} external />)}</ul>
        </Section>
      )}
      <Section icon={BookOpen} title="Useful links">
        <ul className="-mx-2">
          <Row to={base === "/knowledge" ? "/knowledge" : "/portal/help"} label={staff ? "Knowledge base" : "All help articles"} />
          {!staff && <Row to="/portal/catalog" label="Choose an item" hint="Pick from the list of things you can ask for." />}
          {!staff && <Row to="/portal/requests" label="My requests" hint="See where your tickets stand." />}
          {staff && <Row to="/queue" label="My queue" />}
        </ul>
      </Section>
    </div>
  );
}

