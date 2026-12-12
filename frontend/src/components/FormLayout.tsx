import type { ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import { cn } from "@/lib/utils";

/** A form's colour, the same as the list it came from: red for something broken, green for something needed, blue for staff. */
export type FormTone = "blue" | "red" | "green";
export const TONE: Record<FormTone, { tag: string; dot: string; step: string; button: string }> = {
  blue: { tag: "bg-tint text-blue", dot: "bg-blue", step: "border-blue bg-blue", button: "bg-blue hover:bg-blue-hi" },
  red: { tag: "bg-red-tint text-red", dot: "bg-red", step: "border-red bg-red", button: "bg-red hover:bg-red/90" },
  green: { tag: "bg-green-tint text-green", dot: "bg-green", step: "border-green bg-green", button: "bg-green hover:bg-green/90" },
};

/** Back to wherever the person came from, as the browser's back button would. Opened directly, it goes to `fallback`. */
function BackLink({ fallback }: { fallback: string }) {
  const nav = useNavigate();
  const canGoBack = (window.history.state?.idx ?? 0) > 0; // React Router counts the entries it pushed
  return (
    <button type="button" onClick={() => (canGoBack ? nav(-1) : nav(fallback))}
      className="mb-6 flex w-fit cursor-pointer items-center gap-1.5 rounded-md text-sm font-medium text-mute transition-colors hover:text-ink">
      <ArrowLeft size={15} aria-hidden />Back
    </button>
  );
}

/** What happens after sending, numbered, with this step lit. */
function Steps({ steps, tone }: { steps: string[]; tone: FormTone }) {
  return (
    <ol aria-label="What happens next" className="mt-6 hidden items-center gap-3 sm:flex">
      {steps.map((s, i) => (
        <li key={s} className="flex items-center gap-3">
          {i > 0 && <span aria-hidden className="h-px w-8 bg-line" />}
          <span className={cn("grid h-6 w-6 shrink-0 place-items-center rounded-full border-2 text-[11.5px] font-bold", i === 0 ? cn(TONE[tone].step, "text-white") : "border-line text-mute")}>{i + 1}</span>
          <span className={cn("text-[13px]", i === 0 ? "font-semibold text-ink" : "text-mute")}>{s}</span>
        </li>
      ))}
    </ol>
  );
}

/**
 * One layout for every "send a ticket" page: where you came from, a tag for the kind of ticket, the heading,
 * what happens next, then the form beside the help that matches what is being typed.
 */
export function FormLayout({ backTo, title, description, tag, tone = "blue", steps, rail, children }: {
  backTo: string; title: string; description?: string; tag?: string; tone?: FormTone; steps?: string[]; rail: ReactNode; children: ReactNode;
}) {
  return (
    <div>
      <BackLink fallback={backTo} />
      {tag && <p className={cn("mb-3 inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[12px] font-semibold", TONE[tone].tag)}><span aria-hidden className={cn("h-1.5 w-1.5 rounded-full", TONE[tone].dot)} />{tag}</p>}
      <h1 className="text-2xl font-bold tracking-[-0.01em]">{title}</h1>
      {description && <p className="mt-2 max-w-2xl text-[15px] text-mute">{description}</p>}
      {steps && <Steps steps={steps} tone={tone} />}
      <div className="mt-8 grid items-start gap-10 lg:grid-cols-[minmax(0,46rem)_17rem]">
        <div className="min-w-0">{children}</div>
        <aside aria-label="Help" className="lg:sticky lg:top-6">{rail}</aside>
      </div>
    </div>
  );
}
