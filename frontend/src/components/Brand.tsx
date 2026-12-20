import { Logo } from "@/components/Logo";
import { useBranding } from "@/lib/branding";
import { cn } from "@/lib/utils";

/** The mark and the name in the corner of every page: the organisation's own, or Provost's. */
export function Brand({ markClass, className }: { markClass?: string; className?: string }) {
  const { name, logo } = useBranding();
  return (
    <span className={cn("flex min-w-0 items-center gap-2 text-[15px] font-bold tracking-[-0.01em]", className)}>
      {/* A logo made for a white page would vanish on navy, so it sits on white. */}
      {logo ? <img src={logo} alt="" className="h-6 w-auto max-w-24 shrink-0 rounded bg-white object-contain p-0.5" /> : <Logo className={cn("h-6 w-6", markClass)} />}
      <span className="truncate">{name}</span>
    </span>
  );
}
