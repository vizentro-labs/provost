import { useQuery } from "@tanstack/react-query";
import { api, qs, type Page } from "./api";

export type Article = {
  id: string; slug: string; title: string; summary: string; body?: string; status: "draft" | "published" | "archived";
  audience: "all" | "staff"; featured: boolean; category: string | null; tags: string[]; version: number; updated_at: string;
};

/** The short list shown beside forms. End users only ever receive published articles meant for them. */
export const useFeatured = () => useQuery({ queryKey: ["kb", "featured"], staleTime: 60_000, retry: false, queryFn: () => api<Page<Article>>(`/api/v1/kb/articles${qs({ featured: true, limit: 8 })}`) });

/** Articles that might answer what someone is typing: any word may match, best first. */
export function useSuggested(text: string) {
  const t = text.trim();
  return useQuery({
    queryKey: ["kb", "suggest", t], enabled: t.length >= 4, staleTime: 60_000, retry: false,
    queryFn: () => api<Page<Article>>(`/api/v1/kb/articles${qs({ q: t.slice(0, 120), match: "any", limit: 4 })}`),
  });
}
