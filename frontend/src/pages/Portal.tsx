import { Fragment } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, CornerDownLeft } from "lucide-react";
import { Assistant } from "@/components/Assistant";
import { HeroShapes, RingMark, ServiceIndex, usePortalItems } from "@/components/portal";
import { OpenRequests } from "@/components/OpenRequests";
import { Loading, Skeleton } from "@/components/ui/skeleton";
import { useArticleSearch, useFeatured } from "@/lib/kb";
import { useAuth } from "@/lib/auth";

const greeting = () => { const h = new Date().getHours(); return h < 12 ? "Good morning" : h < 18 ? "Good afternoon" : "Good evening"; };

// The front door: a navy band with the question box, answers appearing under it as you type, then what you can ask for
// and where your requests stand. Once a conversation starts the band steps aside and the chat takes the page.
export default function Portal() {
  const { me } = useAuth();
  const first = (me?.user?.name ?? "").trim().split(/\s+/)[0];
  return (
    <Assistant
      answers={(text) => <LiveAnswers text={text} />}
      welcome={(composer) => (
        <div>
          <section className="on-navy relative overflow-hidden bg-navy text-white">
            <HeroShapes />
            <div className="relative mx-auto max-w-3xl px-5 pb-14 pt-14 sm:pt-20">
              <p className="rise-in text-center text-[15px] font-medium text-navy-ink">{greeting()}{first ? `, ${first}` : ""}</p>
              <h1 className="rise-in mt-1 text-center text-3xl font-bold tracking-[-0.02em] text-balance sm:text-4xl" style={{ animationDelay: "60ms" }}>How can we help?</h1>
              <p className="rise-in mt-3 text-center text-[15px] text-navy-ink" style={{ animationDelay: "120ms" }}>Search the help articles and services, or describe what is wrong and press Enter to raise it.</p>
              <div className="rise-in mt-8" style={{ animationDelay: "180ms" }}>{composer}</div>
            </div>
          </section>
          <div className="mx-auto max-w-6xl space-y-16 px-5 py-14">
            <Services />
            <OpenRequests />
          </div>
        </div>
      )}
    />
  );
}

// Marks the words someone typed inside a title, so they can see why it matched.
function Lit({ text, q }: { text: string; q: string }) {
  const words = q.toLowerCase().split(/[^a-z0-9]+/).filter((w) => w.length >= 3);
  if (!words.length) return <>{text}</>;
  const re = new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`, "ig");
  return <>{text.split(re).map((p, i) => (i % 2 ? <mark key={i} className="rounded-sm bg-tint px-0.5 text-blue">{p}</mark> : <Fragment key={i}>{p}</Fragment>))}</>;
}

/** Under the question box: popular answers while it is empty, matching articles once there are a few letters. */
function LiveAnswers({ text }: { text: string }) {
  const q = text.trim();
  const live = useArticleSearch(q);
  const featured = useFeatured();
  const { items } = usePortalItems();
  const words = q.toLowerCase().split(/[^a-z0-9]+/).filter((w) => w.length >= 3);
  const services = q.length >= 3 ? items.filter((i) => !i.generic && words.some((w) => (i.name + " " + i.description).toLowerCase().includes(w))).slice(0, 3) : [];
  const hits = q.length >= 3 ? live.data?.data ?? [] : [];

  if (q.length < 3) {
    const pop = featured.data?.data.slice(0, 4) ?? [];
    if (!pop.length) return null;
    return (
      <div className="mt-4 flex flex-wrap items-center justify-center gap-x-1 gap-y-1.5 text-sm">
        <span className="mr-1 text-navy-ink">Popular:</span>
        {pop.map((a, i) => (
          <Fragment key={a.id}>
            {i > 0 && <span className="text-navy-ink/40" aria-hidden>·</span>}
            <Link to={`/portal/help/${a.slug}`} className="rounded px-1 font-medium text-white underline decoration-white/30 underline-offset-4 hover:decoration-white">{a.title}</Link>
          </Fragment>
        ))}
      </div>
    );
  }

  const searching = live.isFetching && !hits.length;
  const total = services.length + hits.length;
  const Row = ({ to, title, sub, side, red }: { to: string; title: string; sub?: string; side?: string | null; red?: boolean }) => (
    <li>
      <Link to={to} className="group flex items-start gap-3 px-5 py-2.5 hover:bg-tint focus-visible:bg-tint">
        <RingMark className={red ? "mt-0.5 text-red" : "mt-0.5 text-blue"} />
        <span className="min-w-0 flex-1"><span className="block font-semibold group-hover:text-blue"><Lit text={title} q={q} /></span>{sub && <span className="line-clamp-1 block text-mute">{sub}</span>}</span>
        {side && <span className="mt-0.5 shrink-0 text-[12.5px] text-faint">{side}</span>}
      </Link>
    </li>
  );
  const Label = ({ children }: { children: string }) => <p className="px-5 pb-1 pt-3 text-[12.5px] font-semibold text-blue">{children}</p>;

  return (
    <div className="mt-2 overflow-hidden rounded-2xl bg-white text-left text-ink shadow-[0_12px_32px_rgb(0_0_0/0.25)]" aria-live="polite">
      <p className="sr-only">{searching ? "Searching" : `${total} result${total === 1 ? "" : "s"}`}</p>
      {services.length > 0 && <><Label>Services</Label><ul>{services.map((s) => <Row key={s.key} to={s.to} title={s.name} sub={s.description} red={s.kind === "incident"} />)}</ul></>}
      {hits.length > 0 && <><Label>Help articles</Label><ul>{hits.map((a) => <Row key={a.id} to={`/portal/help/${a.slug}`} title={a.title} sub={a.summary} side={a.category} />)}</ul></>}
      {searching && !services.length && <div className="space-y-3 px-5 py-4"><Skeleton className="h-3.5 w-2/3" /><Skeleton className="h-3 w-1/2" /></div>}
      {!searching && total === 0 && <p className="px-5 py-4 text-mute">Nothing in the help articles or services matches that yet.</p>}
      <p className="mt-1 flex items-center gap-1.5 border-t border-line-soft bg-paper px-5 py-2.5 text-[12.5px] text-mute">
        <CornerDownLeft size={13} aria-hidden />{total ? "Not what you need? " : ""}Press Enter and we will raise it with the service desk.
      </p>
    </div>
  );
}

function Services() {
  const { items, isPending } = usePortalItems();
  return (
    <section aria-label="What you can ask for">
      <div className="mb-5 flex items-baseline justify-between gap-3">
        <h2 className="text-lg font-bold tracking-[-0.01em]">Or pick it yourself</h2>
        <Link to="/portal/catalog" className="inline-flex items-center gap-1 text-sm font-medium text-blue hover:underline">All services<ArrowRight size={13} aria-hidden /></Link>
      </div>
      {isPending ? <Loading shape="list" label="Loading services…" /> : <ServiceIndex items={items} limit={4} />}
    </section>
  );
}
