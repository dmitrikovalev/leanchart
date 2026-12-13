import { defineConfig } from "vite";

// The demo and the harness. No plugins: the library and the pages are plain
// TypeScript. The Go server (server/cmd/server) listens here in development;
// it is started without the Twelve Data key (only production connects to the
// feed).
const server = "http://127.0.0.1:8080";

// index.html is the live demo; harness.html the edge-case harness (no server).
const pages = ["index.html", "harness.html"];

export default defineConfig({
  server: {
    proxy: {
      // The Host header is left as it is, so the server's Origin check passes.
      "/ws": { target: server, ws: true },
      "/api": server,
      "/mcp": server,
      "/health": server,
    },
  },
  build: {
    // deploy/build.sh copies dist/ into server/internal/web/dist for go:embed.
    outDir: "dist",
    rollupOptions: { input: pages },
  },
});
