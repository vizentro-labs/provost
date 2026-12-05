import * as React from "react";
import { cn } from "@/lib/utils";

/** A bordered data table that scrolls sideways on narrow screens. Compose with plain thead, tbody and tr. */
export function Table({ className, ...p }: React.TableHTMLAttributes<HTMLTableElement>) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line">
      <table className={cn("w-full text-left text-sm [&_tbody_tr]:border-t [&_tbody_tr]:border-line [&_thead]:bg-paper [&_thead]:text-mute", className)} {...p} />
    </div>
  );
}
export function Th({ className, ...p }: React.ThHTMLAttributes<HTMLTableCellElement>) {
  return <th scope="col" className={cn("px-3 py-2 font-semibold", className)} {...p} />;
}
export function Td({ className, ...p }: React.TdHTMLAttributes<HTMLTableCellElement>) {
  return <td className={cn("px-3 py-2", className)} {...p} />;
}
