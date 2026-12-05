import { Outlet, useLocation } from "react-router-dom";
import { Inbox, MessageCircle, MonitorCog } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { helpItems } from "@/lib/help";
import { AppHeader, type Group } from "@/components/AppHeader";

// What end users see. The same header as the console, with only the places an end user needs.
export default function PortalShell() {
  const { isRequester } = useAuth();
  const onForm = /^\/portal\/(new|f)\//.test(useLocation().pathname); // forms sit on a grey sheet
  const groups: Group[] = [
    { id: "mine", label: "My requests", icon: Inbox, to: "/portal/requests", prefixes: ["/portal/requests", "/portal/t"], items: [] },
    { id: "help", label: "Get help", icon: MessageCircle, to: "/portal", prefixes: ["/portal"], items: helpItems },
    ...(!isRequester ? [{ id: "console", label: "Back to console", icon: MonitorCog, to: "/", prefixes: [], items: [] }] : []),
  ];
  return (
    <div className="flex h-full flex-col bg-white">
      <AppHeader groups={groups} />
      <main id="main" tabIndex={-1} className={`relative min-h-0 flex-1 overflow-y-auto outline-none ${onForm ? "bg-sheet" : ""}`}><div className="mx-auto w-full max-w-6xl px-5 py-10"><Outlet /></div></main>
    </div>
  );
}
