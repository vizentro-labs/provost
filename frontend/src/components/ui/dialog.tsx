import * as D from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn } from "@/lib/utils";
export const Dialog = D.Root;
export function DialogContent({ title, className, children }: { title: string; className?: string; children: React.ReactNode }) {
  return (
    <D.Portal>
      <D.Overlay className="fixed inset-0 z-40 bg-ink/50" />
      <D.Content aria-describedby={undefined} className={cn("fixed left-1/2 top-[16%] z-50 w-[min(92vw,32rem)] -translate-x-1/2 rounded-2xl bg-white p-6 shadow-2xl", className)}>
        <div className="mb-4 flex items-center justify-between">
          <D.Title className="display text-lg font-semibold">{title}</D.Title>
          <D.Close aria-label="Close" className="grid h-8 w-8 cursor-pointer place-items-center rounded-lg text-mute hover:bg-paper"><X size={16} /></D.Close>
        </div>
        {children}
      </D.Content>
    </D.Portal>
  );
}
