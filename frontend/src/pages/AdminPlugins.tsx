/** Admin: plugins. Nothing to install yet; this page says so plainly instead of pretending. */
export default function AdminPlugins() {
  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <h1 className="display mb-2 text-2xl font-semibold">Plugins</h1>
      <p className="mb-4 max-w-2xl text-mute">Plugins will let you add integrations and extra screens to Provost without changing its core. They are not available yet, and nothing you do on this server needs them.</p>
      <p className="max-w-2xl text-sm">Until then, you can connect chat tools under Notifications, send signed webhooks to your own systems, and use the REST API and the MCP server for anything else.</p>
    </div>
  );
}
