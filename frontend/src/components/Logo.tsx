import { cn } from "@/lib/utils";

/** The Provost mark: an open ring around a single point, one colour. A watch kept over everything in scope,
 *  with the gap left open for whatever is still unresolved. Takes its colour from the text around it. */
export function Logo({ className }: { className?: string }) {
  return (
    <svg viewBox="8 8 48 48" aria-hidden className={cn("h-8 w-8 shrink-0", className)}>
      <path d="M45.5 18.5A19 19 0 1 0 51 32" fill="none" stroke="currentColor" strokeWidth="6" strokeLinecap="round" />
      <circle cx="32" cy="32" r="5.5" fill="currentColor" />
    </svg>
  );
}
