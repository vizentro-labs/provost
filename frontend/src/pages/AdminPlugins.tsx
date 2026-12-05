import { PageHeader } from "@/components/ui/page";
/** Admin: plugins. Nothing to install yet; this page says so plainly instead of pretending. */
export default function AdminPlugins() {
  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <PageHeader title="Plugins" description="Plugins will let you add integrations and extra screens to Provost without changing its core. They are not available yet, and nothing you do on this server needs them." />
      <p className="max-w-2xl text-sm">Until then, you can connect chat tools under Notifications, send signed webhooks to your own systems, and use the REST API and the MCP server for anything else.</p>
    </div>
  );
}
