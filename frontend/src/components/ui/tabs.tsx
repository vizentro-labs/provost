import { Tab as AriaTab, TabList as AriaTabList, TabPanel as AriaTabPanel, Tabs as AriaTabs, type TabListProps, type TabPanelProps, type TabProps, type TabsProps } from "react-aria-components";
import { cn } from "@/lib/utils";

// React Aria tabs: arrow keys move between tabs, the panel is labelled by its tab.
export function Tabs({ className, ...p }: TabsProps & { className?: string }) {
  return <AriaTabs className={cn("flex flex-col", className)} {...p} />;
}
export function TabList<T extends object>({ className, ...p }: TabListProps<T> & { className?: string }) {
  return <AriaTabList className={cn("flex gap-5 border-b border-line", className)} {...p} />;
}
export function Tab({ className, ...p }: TabProps & { className?: string }) {
  return <AriaTab className={cn("-mb-px flex h-9 cursor-pointer items-center gap-1.5 border-b-2 border-transparent text-[13px] font-medium text-mute outline-none transition-colors hover:text-ink selected:border-ink selected:font-semibold selected:text-ink focus-visible:rounded-sm focus-visible:outline-2 focus-visible:outline-blue", className)} {...p} />;
}
export function TabPanel({ className, ...p }: TabPanelProps & { className?: string }) {
  return <AriaTabPanel className={cn("outline-none", className)} {...p} />;
}
/** The small count beside a tab's name. */
export function TabCount({ n }: { n?: number }) {
  return n ? <span className="text-[11.5px] font-normal text-faint">{n}</span> : null;
}
