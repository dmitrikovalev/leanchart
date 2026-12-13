// Copies the library bundles into public/lib, so the demo site serves them
// at /lib/ and the examples in public/examples can load them with a
// relative path (also from file:// after a build).
import { copyFileSync, mkdirSync } from "node:fs";

mkdirSync("public/lib", { recursive: true });
for (const f of ["leanchart.js", "leanchart.iife.js"])
  copyFileSync(`dist-lib/${f}`, `public/lib/${f}`);
