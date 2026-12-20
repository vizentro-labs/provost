import React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "./index.css";
import { Loading } from "@/components/ui/skeleton";
import { AuthProvider, useAuth } from "@/lib/auth";
import { BrandingEffect } from "@/lib/branding";
import Shell from "@/components/Shell";
import Login from "@/pages/Login";
import Home from "@/pages/Home";
import Explore from "@/pages/Explore";
import TeamPage from "@/pages/Team";
import NewTicketPage from "@/pages/NewTicket";
import TicketImport from "@/pages/TicketImport";
import Queue from "@/pages/Queue";
import TicketFull from "@/pages/TicketFull";
import Approvals from "@/pages/Approvals";
import { KnowledgeArticle, KnowledgeList } from "@/pages/Knowledge";
import KnowledgeEdit from "@/pages/KnowledgeEdit";
import { HelpArticle, HelpList } from "@/pages/PortalHelp";
import { CmdbDetail, CmdbList } from "@/pages/Cmdb";
import Admin from "@/pages/Admin";
import AdminAutomation from "@/pages/AdminAutomation";
import AdminSla from "@/pages/AdminSla";
import AdminNotifications from "@/pages/AdminNotifications";
import AdminAi from "@/pages/AdminAi";
import AdminSso from "@/pages/AdminSso";
import MyAlerts from "@/pages/MyAlerts";
import Account from "@/pages/Account";
import AdminAudit from "@/pages/AdminAudit";
import AdminConfig from "@/pages/AdminConfig";
import AdminMonitoring from "@/pages/AdminMonitoring";
import AdminLicence from "@/pages/AdminLicence";
import AdminPlugins from "@/pages/AdminPlugins";
import AdminQuestions from "@/pages/AdminQuestions";
import Consent from "@/pages/Consent";
import PortalShell from "@/components/PortalShell";
import Portal from "@/pages/Portal";
import PortalCatalog from "@/pages/PortalCatalog";
import PortalForm from "@/pages/PortalForm";
import { MyRequest, MyRequests } from "@/pages/PortalTickets";
import { FormEditor, FormsList } from "@/pages/AdminForms";
import { TeamsPage } from "@/pages/AdminAccess";
import AdminSettings from "@/pages/AdminSettings";
import { rememberDestination } from "@/lib/redirect";
import { ToastProvider } from "@/components/Toast";

const qc = new QueryClient({ defaultOptions: { queries: { staleTime: 15_000, refetchOnWindowFocus: true, retry: 1 } } });

// Everyone must be signed in. Where they were headed is remembered, so a shared form link survives the sign-in round trip.
function SignedIn({ children }: { children: React.ReactNode }) {
  const { me, loading } = useAuth();
  const loc = useLocation();
  if (loading) return <Loading className="p-6" />;
  if (!me) { rememberDestination(loc.pathname + loc.search); return <Navigate to="/login" replace />; }
  return <>{children}</>;
}

// The agent console is for staff. Requesters are sent to the portal.
function Console() {
  const { isRequester } = useAuth();
  if (isRequester) return <Navigate to="/portal" replace />;
  return <Shell />;
}

// Everyone lands somewhere that fits their job: admins on platform health, support on a dashboard, requesters on the portal.
function Landing() {
  const { can, isAdmin } = useAuth();
  return <Navigate to={isAdmin ? "/admin" : can("reports:read") ? "/home" : "/queue"} replace />;
}

function App() {
  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route path="/oauth/consent" element={<Consent />} />
      <Route element={<SignedIn><PortalShell /></SignedIn>}>
        <Route path="/portal" element={<Portal />} />
        <Route path="/portal/alerts" element={<MyAlerts />} />
        <Route path="/portal/catalog" element={<PortalCatalog />} />
        <Route path="/portal/new/:kind" element={<PortalForm builtIn />} />
        <Route path="/portal/f/:slug" element={<PortalForm />} />
        <Route path="/portal/help" element={<HelpList />} />
        <Route path="/portal/help/:slug" element={<HelpArticle />} />
        <Route path="/portal/requests" element={<MyRequests />} />
        <Route path="/portal/t/:number" element={<MyRequest />} />
      </Route>
      <Route element={<SignedIn><Console /></SignedIn>}>
        <Route index element={<Landing />} />
        <Route path="/home" element={<Home />} />
        <Route path="/settings/alerts" element={<MyAlerts />} />
        <Route path="/settings/account" element={<Account />} />
        <Route path="/explore" element={<Explore />} />
        <Route path="/team" element={<TeamPage />} />
        <Route path="/new-ticket" element={<NewTicketPage />} />
        <Route path="/tickets/import" element={<TicketImport />} />
        <Route path="/queue" element={<Queue mode="queue" />} />
        <Route path="/queue/:number" element={<Queue mode="queue" />} />
        <Route path="/tickets" element={<Queue mode="all" />} />
        <Route path="/tickets/:number" element={<Queue mode="all" />} />
        <Route path="/ticket/:number" element={<TicketFull />} />
        <Route path="/approvals" element={<Approvals />} />
        <Route path="/knowledge" element={<KnowledgeList />} />
        <Route path="/knowledge/new" element={<KnowledgeEdit />} />
        <Route path="/knowledge/:slug" element={<KnowledgeArticle />} />
        <Route path="/knowledge/:slug/edit" element={<KnowledgeEdit />} />
        <Route path="/cmdb" element={<CmdbList />} />
        <Route path="/cmdb/:id" element={<CmdbDetail />} />
        <Route path="/admin" element={<Admin />} />
        <Route path="/admin/forms" element={<FormsList />} />
        <Route path="/admin/automation" element={<AdminAutomation />} />
        <Route path="/admin/sla" element={<AdminSla />} />
        <Route path="/admin/notifications" element={<Navigate to="/admin/settings/observability/notifications" replace />} />
        <Route path="/admin/ai" element={<Navigate to="/admin/settings/ai/assistant" replace />} />
        <Route path="/admin/sso" element={<Navigate to="/admin/settings/security/sign-in" replace />} />
        <Route path="/admin/audit" element={<Navigate to="/admin/settings/security/audit" replace />} />
        <Route path="/admin/config" element={<Navigate to="/admin/settings/general" replace />} />
        <Route path="/admin/monitoring" element={<Navigate to="/admin/settings/observability/performance" replace />} />
        <Route path="/admin/licence" element={<Navigate to="/admin/settings/licence" replace />} />
        <Route path="/admin/plugins" element={<Navigate to="/admin/settings/plugins" replace />} />
        <Route path="/admin/settings" element={<AdminSettings />} />
        <Route path="/admin/settings/:tab" element={<AdminSettings />} />
        <Route path="/admin/settings/:tab/:page" element={<AdminSettings />} />
        <Route path="/admin/questions" element={<AdminQuestions />} />
        <Route path="/admin/teams" element={<TeamsPage />} />
        <Route path="/admin/people" element={<Navigate to="/admin/settings/security/people" replace />} />
        <Route path="/admin/roles" element={<Navigate to="/admin/settings/security/roles" replace />} />
        <Route path="/admin/forms/:id" element={<FormEditor />} />
        <Route path="*" element={<p className="p-6 text-mute">Not found.</p>} />
      </Route>
    </Routes>
  );
}

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <QueryClientProvider client={qc}>
      <BrowserRouter>
        <AuthProvider><BrandingEffect /><ToastProvider><App /></ToastProvider></AuthProvider>
      </BrowserRouter>
    </QueryClientProvider>
  </React.StrictMode>,
);
