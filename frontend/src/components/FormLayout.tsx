import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { ArrowLeft } from "lucide-react";

/** One layout for every "send a ticket" page: heading on top, helpful links to the right, the form on a white card to the right. */
export function FormLayout({ back, backTo, title, description, rail, children }: { back: string; backTo: string; title: string; description?: string; rail: ReactNode; children: ReactNode }) {
  return (
    <div>
      <Link to={backTo} className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />{back}</Link>
      <h1 className="text-3xl font-semibold">{title}</h1>
      {description && <p className="mt-2 max-w-2xl text-lg text-mute">{description}</p>}
      <div className="mt-6 grid items-start gap-8 lg:grid-cols-[minmax(0,46rem)_18rem]">
        <div>{children}</div>
        <aside aria-label="Help">{rail}</aside>
      </div>
    </div>
  );
}
