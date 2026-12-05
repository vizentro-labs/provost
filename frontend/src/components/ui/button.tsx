import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";
import { LoaderCircle } from "lucide-react";
import { cn } from "@/lib/utils";

const variants = cva(
  "inline-flex items-center justify-center gap-1.5 rounded-lg text-sm font-semibold whitespace-nowrap transition-colors disabled:opacity-40 disabled:pointer-events-none cursor-pointer",
  {
    variants: {
      variant: {
        primary: "bg-navy text-white hover:bg-navy-hi",
        outline: "border border-line bg-white text-ink hover:bg-paper",
        ghost: "text-mute hover:bg-paper hover:text-ink",
        danger: "border border-red/30 bg-white text-red hover:bg-red-tint",
        onNavy: "bg-white/10 text-white hover:bg-white/20",
        solidOnNavy: "bg-white text-navy hover:bg-tint",
      },
      size: { md: "h-9 px-3.5", sm: "h-8 px-3 text-[13px]", icon: "h-9 w-9" },
    },
    defaultVariants: { variant: "outline", size: "md" },
  },
);
export interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement>, VariantProps<typeof variants> { asChild?: boolean; /** Working: shows a spinner and cannot be pressed again. */ busy?: boolean }
export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(({ className, variant, size, asChild, busy, disabled, children, ...p }, ref) => {
  const classes = cn(variants({ variant, size }), className);
  if (asChild) return <Slot ref={ref} className={classes} {...p}>{children}</Slot>;
  return (
    <button ref={ref} className={classes} disabled={disabled || busy} aria-busy={busy || undefined} {...p}>
      {busy && <LoaderCircle size={15} className="animate-spin" aria-hidden />}
      {children}
    </button>
  );
});
Button.displayName = "Button";
