import * as React from "react";
import { cn } from "@/lib/utils";

// A native checkbox, tinted to the brand. Call sites read e.target.checked as before.
export const Checkbox = React.forwardRef<HTMLInputElement, Omit<React.InputHTMLAttributes<HTMLInputElement>, "type">>(({ className, ...p }, ref) => (
  <input ref={ref} type="checkbox" className={cn("h-3.5 w-3.5 shrink-0 cursor-pointer accent-blue disabled:cursor-default", className)} {...p} />
));
Checkbox.displayName = "Checkbox";

/** A checkbox with its label, and optionally a line explaining it. The whole row is clickable. */
export function CheckboxField({ label, hint, ...p }: Omit<React.InputHTMLAttributes<HTMLInputElement>, "type"> & { label: React.ReactNode; hint?: React.ReactNode }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-[13px]">
      <Checkbox className="mt-[3px]" {...p} />
      <span><span className="font-semibold">{label}</span>{hint && <span className="block text-mute">{hint}</span>}</span>
    </label>
  );
}
