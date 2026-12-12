import * as React from "react";
import { Button as AriaButton, Menu as AriaMenu, MenuItem as AriaMenuItem, MenuTrigger, Popover, Separator, type MenuItemProps } from "react-aria-components";
import { cn } from "@/lib/utils";

// A button that opens a menu of actions. Arrow keys, typeahead and Escape come from React Aria.
export function MenuButton({ label, className, children, placement = "bottom end", trigger }: { label: string; className?: string; children: React.ReactNode; placement?: "bottom start" | "bottom end" | "top start" | "top end"; trigger: React.ReactNode }) {
  return (
    <MenuTrigger>
      <AriaButton aria-label={label} className={cn("cursor-pointer outline-none focus-visible:outline-2 focus-visible:outline-blue", className)}>{trigger}</AriaButton>
      <Popover placement={placement} offset={6} className="min-w-52 rounded-lg border border-line bg-white p-1 text-[13px] text-ink shadow-[0_8px_24px_rgb(13_23_38/0.14)] outline-none entering:animate-[fade_120ms_ease-out]">
        <AriaMenu className="outline-none">{children}</AriaMenu>
      </Popover>
    </MenuTrigger>
  );
}
export function MenuItem({ className, ...p }: MenuItemProps & { className?: string }) {
  return <AriaMenuItem className={cn("flex h-8 cursor-pointer items-center gap-2.5 rounded-md px-2.5 outline-none focused:bg-paper [&_svg]:text-mute", className)} {...p} />;
}
export function MenuSeparator() {
  return <Separator className="my-1 border-t border-line" />;
}
