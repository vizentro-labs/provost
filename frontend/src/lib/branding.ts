import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";

export type Branding = { name: string; accent: string; logo: string };

/** The organisation's own name, colour and logo; the Provost ones until they set any. */
export function useBranding(): Branding {
  const { me } = useAuth();
  // Keyed by person: on a server with several workspaces, only someone signed in has a brand.
  const q = useQuery({ queryKey: ["branding", me?.user?.id ?? ""], staleTime: 5 * 60_000, retry: false, queryFn: () => api<Branding>("/api/v1/branding", { noAuthRedirect: true }) });
  return { name: q.data?.name || "Provost", accent: q.data?.accent ?? "", logo: q.data?.logo ?? "" };
}

/** Applies the colour to the whole app and the name to the browser tab. Render once. */
export function BrandingEffect() {
  const { name, accent } = useBranding();
  useEffect(() => {
    document.title = name;
    if (accent) document.documentElement.style.setProperty("--brand", accent);
    else document.documentElement.style.removeProperty("--brand");
  }, [name, accent]);
  return null;
}
