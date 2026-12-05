import { useId, useState, type InputHTMLAttributes, type ReactNode } from "react";
import { Eye, EyeOff } from "lucide-react";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & {
  label: string; value: string; onValue: (v: string) => void; hint?: string; error?: string;
};

/** A labelled input with its hint and error tied to it. */
export function TextField({ label, value, onValue, hint, error, className, after, ...p }: Props & { after?: ReactNode }) {
  const id = useId();
  const note = error ? `${error[0]!.toUpperCase()}${error.slice(1)}.` : hint;
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-sm font-semibold">{label}</label>
      <div className="relative">
        <Input id={id} value={value} onChange={(e) => onValue(e.target.value)} aria-invalid={!!error} aria-describedby={note ? `${id}-note` : undefined} className={cn(error && "border-red", className)} {...p} />
        {after}
      </div>
      {note && <p id={`${id}-note`} className={cn("text-sm", error ? "text-red" : "text-mute")}>{note}</p>}
    </div>
  );
}

export function PasswordField(p: Props) {
  const [show, setShow] = useState(false);
  const Icon = show ? EyeOff : Eye;
  return (
    <TextField {...p} type={show ? "text" : "password"} spellCheck={false} className="pr-10"
      after={
        <button type="button" onClick={() => setShow((v) => !v)} aria-pressed={show} aria-label="Show password" className="absolute right-0 top-0 grid h-9 w-9 cursor-pointer place-items-center rounded-lg text-mute hover:text-ink">
          <Icon size={16} aria-hidden />
        </button>
      } />
  );
}
