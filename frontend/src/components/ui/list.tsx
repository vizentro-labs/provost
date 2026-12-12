import * as React from "react";
import { cn } from "@/lib/utils";

/** A bordered list with a divider between rows. */
export const List = React.forwardRef<HTMLUListElement, React.HTMLAttributes<HTMLUListElement>>(({ className, ...p }, ref) => (
  <ul ref={ref} className={cn("divide-y divide-line-soft rounded-lg border border-line bg-white", className)} {...p} />
));
List.displayName = "List";
