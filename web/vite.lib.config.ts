import { defineConfig } from "vite";

// The library on its own: an ES module and a script-tag build that defines
// the global `LeanChart`. No dependencies are bundled because there are none.
export default defineConfig({
  publicDir: false,
  build: {
    outDir: "dist-lib",
    emptyOutDir: true,
    lib: {
      entry: "src/lib/index.ts",
      name: "LeanChart",
      formats: ["es", "iife"],
      fileName: (format) => (format === "es" ? "leanchart.js" : "leanchart.iife.js"),
    },
  },
});
