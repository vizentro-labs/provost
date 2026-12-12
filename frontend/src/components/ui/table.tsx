import * as React from "react";
import { cn } from "@/lib/utils";

/** A data table that scrolls sideways on narrow screens. Compose with plain thead, tbody and tr. */
export function Table({ className, ...p }: React.TableHTMLAttributes<HTMLTableElement>) {
  return (
    <div className="overflow-x-auto rounded-lg border border-line bg-white">
      <table className={cn("w-full text-left text-[13px] [&_tbody_tr]:border-t [&_tbody_tr]:border-line-soft [&_tbody_tr:hover]:bg-[#fafbfd] [&_thead]:text-mute", className)} {...p} />
    </div>
  );
}
export function Th({ className, ...p }: React.ThHTMLAttributes<HTMLTableCellElement>) {
  return <th scope="col" className={cn("h-8 whitespace-nowrap px-3 text-xs font-medium", className)} {...p} />;
}
export function Td({ className, ...p }: React.TdHTMLAttributes<HTMLTableCellElement>) {
  return <td className={cn("h-10 px-3 py-1.5", className)} {...p} />;
}
