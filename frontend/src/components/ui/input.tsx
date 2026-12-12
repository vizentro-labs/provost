import * as React from "react";
import { cn } from "@/lib/utils";
const base = "w-full rounded-md border border-line bg-white px-2.5 text-[13px] text-ink placeholder:text-mute/80 transition-colors hover:border-faint/60 focus-visible:border-blue disabled:bg-paper disabled:text-mute aria-[invalid=true]:border-red";
export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(({ className, ...p }, ref) => (
  <input ref={ref} className={cn(base, "h-8", className)} {...p} />
));
Input.displayName = "Input";
export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(({ className, ...p }, ref) => (
  <textarea ref={ref} className={cn(base, "min-h-24 resize-y py-1.5 leading-relaxed", className)} {...p} />
));
Textarea.displayName = "Textarea";
