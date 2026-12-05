import * as React from "react";
import { cn } from "@/lib/utils";

/** The top of a console page: title, what the page is for, and its actions. */
export function PageHeader({ title, description, children }: { title: React.ReactNode; description?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <header className="mb-6">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="display mr-auto text-2xl font-semibold">{title}</h1>
        {children}
      </div>
      {description && <p className="mt-2 max-w-2xl text-mute">{description}</p>}
    </header>
  );
}

/** A list with nothing in it. Say why, and pass the next step as `action` when there is one. */
export function EmptyState({ action, className, children }: { action?: React.ReactNode; className?: string; children: React.ReactNode }) {
  return (
    <div className={cn("flex flex-col items-center gap-3 rounded-xl border border-dashed border-line px-6 py-10 text-center", className)}>
      <p className="max-w-md text-mute">{children}</p>
      {action}
    </div>
  );
}

export function Loading({ label = "Loading…", className }: { label?: string; className?: string }) {
  return <p role="status" className={cn("text-mute", className)}>{label}</p>;
}
