import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";

// Built output goes straight into the Go binary's embedded static dir.
export default defineConfig({
  base: "/",
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": path.resolve(__dirname, "src") } },
  build: { assetsInlineLimit: 0, outDir: "../backend/internal/ui/static", emptyOutDir: true },
  server: { proxy: { "/api": "http://localhost:8080", "^/oauth/(?!consent)": "http://localhost:8080" } },
});
