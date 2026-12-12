import * as React from "react";
import { Dialog as AriaDialog, Heading, Modal, ModalOverlay } from "react-aria-components";
import { X } from "lucide-react";
import { cn } from "@/lib/utils";

// React Aria's modal: focus is trapped and restored, Escape and a click outside close it, the page behind is inert.
// Same shape as before: <Dialog open onOpenChange><DialogContent title>…</DialogContent></Dialog>.
export function Dialog({ open, onOpenChange, children }: { open?: boolean; onOpenChange?: (open: boolean) => void; children: React.ReactNode }) {
  // Pages often write {item && <DialogContent>}, so the content vanishes the moment they close it. React Aria then
  // waits on a Modal that is gone and the dimmed overlay stays. Keep the last content until the overlay has closed.
  const last = React.useRef(children);
  if (open) last.current = children;
  return (
    <ModalOverlay isOpen={!!open} onOpenChange={onOpenChange} isDismissable
      className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-ink/40 px-4 pb-8 pt-[12vh] entering:animate-[fade_150ms_ease-out]">
      {open ? children : last.current}
    </ModalOverlay>
  );
}

export function DialogContent({ title, className, children }: { title: string; className?: string; children: React.ReactNode }) {
  return (
    <Modal className={cn("w-[min(92vw,32rem)] rounded-xl bg-white p-5 shadow-[0_12px_32px_rgb(13_23_38/0.18),0_2px_6px_rgb(13_23_38/0.08)] outline-none entering:animate-[rise_180ms_cubic-bezier(0.16,1,0.3,1)]", className)}>
      <AriaDialog className="outline-none">
        {({ close }) => (
          <>
            <div className="mb-4 flex items-start justify-between gap-4">
              <Heading slot="title" className="display text-[15px] font-semibold leading-snug">{title}</Heading>
              <button type="button" onClick={close} aria-label="Close" className="-mr-1.5 -mt-1 grid h-7 w-7 shrink-0 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper hover:text-ink"><X size={15} aria-hidden /></button>
            </div>
            {children}
          </>
        )}
      </AriaDialog>
    </Modal>
  );
}
