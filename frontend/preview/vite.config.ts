// Builds the window against the demo backend, for looking at it in a browser.
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

export default defineConfig({
  root: here(".."),
  plugins: [react()],
  resolve: {
    alias: [
      { find: /^.*\/bindings\/github\.com\/AMohamed0\/relay\/internal\/desktop$/, replacement: here("./desktop.ts") },
      { find: /^.*\/bindings\/events$/, replacement: here("./events.ts") },
      { find: "@wailsio/runtime", replacement: here("./runtime.ts") },
    ],
  },
  build: { outDir: here("../dist-preview"), emptyOutDir: true, chunkSizeWarningLimit: 1500 },
});
