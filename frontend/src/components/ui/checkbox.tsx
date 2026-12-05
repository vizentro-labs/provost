import * as React from "react";
import { cn } from "@/lib/utils";

export const Checkbox = React.forwardRef<HTMLInputElement, Omit<React.InputHTMLAttributes<HTMLInputElement>, "type">>(({ className, ...p }, ref) => (
  <input ref={ref} type="checkbox" className={cn("h-4 w-4 shrink-0 cursor-pointer accent-navy disabled:cursor-default", className)} {...p} />
));
Checkbox.displayName = "Checkbox";

/** A checkbox with its label, and optionally a line explaining it. The whole row is clickable. */
export function CheckboxField({ label, hint, ...p }: Omit<React.InputHTMLAttributes<HTMLInputElement>, "type"> & { label: React.ReactNode; hint?: React.ReactNode }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-sm">
      <Checkbox className="mt-0.5" {...p} />
      <span><span className="font-semibold">{label}</span>{hint && <span className="block text-mute">{hint}</span>}</span>
    </label>
  );
}
