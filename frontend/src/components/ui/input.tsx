import * as React from "react";
import { cn } from "@/lib/utils";
const base = "w-full rounded-lg border border-line bg-white px-3 text-sm text-ink placeholder:text-mute/80 focus-visible:border-blue";
export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(({ className, ...p }, ref) => (
  <input ref={ref} className={cn(base, "h-9", className)} {...p} />
));
Input.displayName = "Input";
export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(({ className, ...p }, ref) => (
  <textarea ref={ref} className={cn(base, "min-h-24 resize-y py-2", className)} {...p} />
));
Textarea.displayName = "Textarea";
