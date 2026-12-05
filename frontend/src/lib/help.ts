import { BookOpen, FileText, LayoutGrid, MessageCircle, TriangleAlert } from "lucide-react";
import type { Item } from "@/components/AppHeader";

// The ways to ask for help. Everyone can use these, staff included, because staff raise tickets too.
export const helpItems: Item[] = [
  { to: "/portal", label: "Ask the assistant", icon: MessageCircle, end: true },
  { to: "/portal/new/request", label: "Request a general ticket", icon: FileText },
  { to: "/portal/new/incident", label: "Submit an incident", icon: TriangleAlert },
  { to: "/portal/catalog", label: "Choose an item", icon: LayoutGrid },
  { to: "/portal/help", label: "Help articles", icon: BookOpen },
];
