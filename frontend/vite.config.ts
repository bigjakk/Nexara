import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { createRequire } from "node:module";
import { fileURLToPath, URL } from "node:url";
import { nexaraDocs } from "./vite-plugin-docs.ts";

// The repository's docs/, which the Documentation page bundles (features/docs).
// The image's frontend stage copies the two guides to /docs, beside /build.
const docsDir = fileURLToPath(new URL("../docs", import.meta.url));

// micromark's named-reference decoder ships a DOM build, which calls
// document.createElement as it loads, and Vite resolves a worker's imports for
// the browser too. The notes worker has no document: it gets the package's
// plain build, the one its "worker" export names. Builds only: the dev server
// serves the worker the page's pre-bundled DOM build, so under `npm run dev` a
// note past 8192 characters shows as plain text.
const decodeNamedReference = createRequire(import.meta.url).resolve(
  "decode-named-character-reference",
);

/** The vendor chunk a module is split into; the bundler places the rest. */
function vendorChunk(id: string): string | undefined {
  if (!id.includes("node_modules")) return undefined;
  if (
    /node_modules\/(react|react-dom|react-router|react-router-dom)\//.test(id)
  )
    return "vendor-react";
  if (id.includes("node_modules/@tanstack/")) return "vendor-tanstack";
  if (id.includes("node_modules/@radix-ui/")) return "vendor-ui";
  if (id.includes("node_modules/recharts/")) return "vendor-charts";
  if (id.includes("node_modules/@xyflow/")) return "vendor-flow";
  if (id.includes("node_modules/@xterm/")) return "vendor-terminal";
  if (/node_modules\/(i18next|react-i18next)\//.test(id)) return "vendor-i18n";
  return undefined;
}

/** Fails a build whose first load would fetch more than `most` scripts. */
function firstLoadWithin(most: number): Plugin {
  return {
    name: "nexara:first-load-within",
    generateBundle(_options, bundle) {
      const scripts = new Set<string>();
      const load = (file: string) => {
        const script = bundle[file];
        if (script.type !== "chunk" || scripts.has(file)) return;
        scripts.add(file);
        script.imports.forEach(load);
      };
      for (const file of Object.values(bundle)) {
        if (file.type === "chunk" && file.isEntry) load(file.fileName);
      }
      if (scripts.size > most) {
        this.error(
          `a first load would fetch ${String(scripts.size)} scripts, more than ${String(most)}: see codeSplitting in vite.config.ts`,
        );
      }
    },
  };
}

export default defineConfig({
  plugins: [react(), nexaraDocs(docsDir), firstLoadWithin(15)],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  build: {
    // Browser floor, NOT a bare "es2022"+: esbuild only transpiles syntax
    // down to the target, so anything newer (class static blocks, logical
    // assignment) makes older mobile browsers throw SyntaxError before the
    // app boots — a silent white screen. Self-hosted users check dashboards
    // from old phone browsers, so keep this as low as possible. The hard
    // floor is top-level await (used by noVNC's WebCodecs probe), which
    // cannot be transpiled away: Chrome/Edge/Firefox 89, Safari 15.
    target: ["chrome89", "edge89", "firefox89", "safari15"],
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            // What every page load starts with is grouped first. A group takes
            // its modules' imports along, so React Flow's chunk would otherwise
            // hold React's JSX runtime, and every page load would fetch it.
            { name: vendorChunk, tags: ["$initial"] },
            // The rest of the start that other pages import too, in one file.
            // Without this group a first load is 235 scripts, one for each set
            // of pages that shares a module: Rolldown merges none of them in a
            // build with a top-level await, and noVNC has one.
            { name: "app", tags: ["$initial"], minShareCount: 2 },
            // The packages only some pages load.
            { name: vendorChunk },
          ],
        },
      },
    },
  },
  worker: {
    plugins: () => [
      {
        name: "nexara:worker-without-dom",
        enforce: "pre",
        resolveId: (id: string) =>
          id === "decode-named-character-reference" ? decodeNamedReference : null,
      },
    ],
  },
  server: {
    port: 3000,
    proxy: {
      "/api": {
        target: "http://localhost:8080",
        changeOrigin: true,
      },
      "/ws": {
        target: "http://localhost:8080",
        ws: true,
      },
    },
  },
});
