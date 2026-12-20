import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
/** An error from the server as a sentence: a capital first, one full stop last. */
export const sentence = (s: string) => s && s[0]!.toUpperCase() + s.slice(1).replace(/[.\s]+$/, "") + ".";

export const cn = (...i: ClassValue[]) => twMerge(clsx(i));
export const when = (s?: string | null) => (s ? new Date(s).toLocaleString([], { day: "numeric", month: "short", year: new Date(s).getFullYear() === new Date().getFullYear() ? undefined : "numeric", hour: "2-digit", minute: "2-digit", hour12: false }) : "");
export function ago(s?: string | null) {
  if (!s) return "";
  const m = Math.round((Date.now() - new Date(s).getTime()) / 60000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  if (m < 1440) return `${Math.round(m / 60)}h ago`;
  return `${Math.round(m / 1440)}d ago`;
}
