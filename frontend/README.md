# Provost console (frontend)

React 19 + TypeScript + Vite, Tailwind v4, Radix primitives, TanStack Query, react-router.
Design direction: white workspace, deep navy structure (sidebar and each ticket header), colour only for urgency and state and always with an icon. Bricolage Grotesque for headings, Figtree for text, lucide icons. Tokens live in `src/index.css`.

```
npm install
npm run dev      # http://localhost:5173/, proxies /api to localhost:8080
npm run build    # writes ../backend/internal/ui/static, which the Go binary embeds
```

Commit the build output: the Go build and Docker image do not run node. The console talks to the public
REST API with the signed-in user's token and has no privileges of its own. The OAuth consent screen for
MCP clients lives at `/oauth/consent`.
