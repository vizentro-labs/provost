import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { CheckCircle2, CircleSlash, Lock, TriangleAlert } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { ago } from "@/lib/utils";
import { Tag } from "@/components/ui/badge";

/** Whether a paid feature is on. Undefined while loading. */
export function useLicensed(feature: string): boolean | undefined {
  const { isAdmin } = useAuth();
  const q = useQuery({ queryKey: ["licence"], enabled: isAdmin, staleTime: 60_000, queryFn: () => api<{ enforced: boolean; features: string[] }>("/api/v1/licence") });
  return q.data && (!q.data.enforced || q.data.features.includes(feature));
}

/** Says a feature needs a licence, where its button would be. */
export function NeedsLicence({ children }: { children: ReactNode }) {
  return (
    <p className="flex max-w-2xl items-start gap-2 rounded-lg border border-line bg-white px-4 py-3 text-[13px]">
      <Lock size={15} className="mt-0.5 shrink-0 text-mute" aria-hidden />
      <span>{children} <Link to="/admin/settings/licence" className="font-semibold text-blue hover:underline">See your licence</Link></span>
    </p>
  );
}

/** How a background connection is doing, as an icon and words. */
export function Health({ active = true, error, okAt, waiting = "Not run yet" }: { active?: boolean; error: string; okAt: string | null; waiting?: string }) {
  if (!active) return <Tag><CircleSlash aria-hidden />Off</Tag>;
  if (error) return <Tag tone="bad"><TriangleAlert aria-hidden />Failing</Tag>;
  if (okAt) return <Tag tone="ok"><CheckCircle2 aria-hidden />Working, {ago(okAt)}</Tag>;
  return <Tag>{waiting}</Tag>;
}
