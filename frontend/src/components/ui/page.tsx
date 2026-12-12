import * as React from "react";
import { cn } from "@/lib/utils";

/** Inside another page (a Settings tab), a screen's header becomes a section heading: h2, and smaller. */
const EmbeddedContext = React.createContext(false);
export function Embedded({ children }: { children: React.ReactNode }) {
  return <EmbeddedContext.Provider value={true}>{children}</EmbeddedContext.Provider>;
}

/** The top of a console page: title, what the page is for, and its actions. */
export function PageHeader({ title, description, children }: { title: React.ReactNode; description?: React.ReactNode; children?: React.ReactNode }) {
  const inner = React.useContext(EmbeddedContext);
  const H = inner ? "h2" : "h1";
  return (
    <header className="mb-5">
      <div className="flex flex-wrap items-center gap-2">
        <H className={cn("display mr-auto font-bold", inner ? "text-[15px]" : "text-lg")}>{title}</H>
        {children}
      </div>
      {description && <p className="mt-1 max-w-2xl text-mute">{description}</p>}
    </header>
  );
}

/** The frame every console page sits in: consistent padding and width. */
export function Page({ wide, className, children }: { wide?: boolean; className?: string; children: React.ReactNode }) {
  return <div className={cn("mx-auto w-full px-6 py-5", wide ? "max-w-none" : "max-w-6xl", className)}>{children}</div>;
}

/** A titled group of content on a page: a white surface with a header row. */
export function Section({ title, actions, className, children }: { title?: React.ReactNode; actions?: React.ReactNode; className?: string; children: React.ReactNode }) {
  return (
    <section className={cn("rounded-lg border border-line bg-white", className)}>
      {(title || actions) && <header className="flex min-h-10 items-center gap-2 border-b border-line px-4"><h2 className="mr-auto text-[13px] font-semibold">{title}</h2>{actions}</header>}
      {children}
    </section>
  );
}

/** The Provost ring on a light blue disc: the mark that stands in for "nothing here yet". Still. */
function EmptyMark({ small }: { small?: boolean }) {
  return (
    <span aria-hidden className={cn("grid shrink-0 place-items-center rounded-full bg-tint text-blue", small ? "h-9 w-9" : "h-12 w-12")}>
      <svg viewBox="8 8 48 48" className={small ? "h-4 w-4" : "h-6 w-6"}>
        <path d="M45.5 18.5A19 19 0 1 0 51 32" fill="none" stroke="currentColor" strokeWidth="6" strokeLinecap="round" />
        <circle cx="32" cy="32" r="5.5" fill="currentColor" />
      </svg>
    </span>
  );
}

/**
 * What a page shows when there is nothing yet: the mark, a first line in ink, what to do next, and the action. Nothing moves.
 * Given one plain sentence-or-more string, the first sentence becomes the title. `bare` drops the frame (inside a card).
 */
export function EmptyState({ title, action, className, bare, children }: { title?: React.ReactNode; action?: React.ReactNode; className?: string; bare?: boolean; children?: React.ReactNode }) {
  let head = title, body = children;
  if (!head && typeof children === "string") {
    const m = children.match(/^(.+?[.!?])\s+(.*)$/s);
    head = m ? m[1] : children; body = m ? m[2] : null;
  }
  return (
    <div className={cn("flex items-start gap-4", bare ? "py-4" : "rounded-xl border border-line bg-white px-6 py-6", className)}>
      <EmptyMark small={bare} />
      <div className="min-w-0 pt-0.5">
        {head && <p className="font-semibold text-ink">{head}</p>}
        {body && <div className="mt-0.5 max-w-lg text-mute">{body}</div>}
        {action && <div className="mt-3 flex flex-wrap gap-2">{action}</div>}
      </div>
    </div>
  );
}

export { Loading } from "@/components/ui/skeleton";
