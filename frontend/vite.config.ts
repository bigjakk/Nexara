import { defineConfig, type Plugin, type Rolldown } from "vite";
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
  if (id.includes("node_modules/@novnc/")) return "vendor-vnc";
  if (/node_modules\/(i18next|react-i18next)\//.test(id)) return "vendor-i18n";
  return undefined;
}

// What is loaded in one go: the start, which draws the sign-in pages, and what
// follows it on the way into the portal or the staff app, which App.tsx loads
// when it is needed. The modules a row's pages share with others make up the
// chunk it is named for, and a module goes to the first row that loads it, so
// none that the portal needs sits in the staff app's chunk. The limits hold for
// the row with the start, in scripts and in kB before compression.
const loads = [
  { chunk: "app", scripts: 10, kB: 1400, pages: [] },
  {
    chunk: "portal",
    scripts: 15,
    kB: 1600,
    pages: [
      "features/portal/components/PortalLayout.tsx",
      "features/portal/pages/PortalHomePage.tsx",
      "features/settings/pages/ProfilePage.tsx",
      "features/settings/pages/SecurityPage.tsx",
    ],
  },
  {
    chunk: "portal-machine",
    scripts: 20,
    kB: 1900,
    pages: [
      "features/portal/pages/PortalMachinePage.tsx",
      "features/portal/pages/PortalConsolePage.tsx",
    ],
  },
  {
    chunk: "staff",
    scripts: 25,
    kB: 4000,
    pages: [
      "components/layout/AppShell.tsx",
      "features/dashboard/pages/DashboardPage.tsx",
    ],
  },
].map((load) => ({
  ...load,
  pages: load.pages.map((page) =>
    fileURLToPath(new URL(`./src/${page}`, import.meta.url)),
  ),
}));

/** Names the chunk of the modules that `pages` load with them, as `named` does. */
function loadedBy(
  pages: string[],
  named: (id: string) => string | undefined,
): Rolldown.CodeSplittingNameFunction {
  const theirs = new Set<string>();
  return (id, graph) => {
    const add = (module: string) => {
      if (theirs.has(module)) return;
      theirs.add(module);
      graph.getModuleInfo(module)?.importedIds.forEach(add);
    };
    pages.forEach(add);
    return theirs.has(id) ? named(id) : undefined;
  };
}

/** Fails a build where one of the `loads` is over its limits. */
function loadsWithinLimits(): Plugin {
  return {
    name: "nexara:loads-within-limits",
    generateBundle(_options, bundle) {
      const chunks = Object.values(bundle).filter((f) => f.type === "chunk");
      for (const { chunk: name, scripts, kB, pages } of loads) {
        const loaded = new Set<Rolldown.OutputChunk>();
        const load = (chunk: Rolldown.OutputChunk | undefined) => {
          if (!chunk || loaded.has(chunk)) return;
          loaded.add(chunk);
          for (const file of chunk.imports) {
            load(chunks.find((c) => c.fileName === file));
          }
        };
        load(chunks.find((c) => c.isEntry));
        for (const page of pages) {
          const holder = chunks.find((c) => c.moduleIds.includes(page));
          if (!holder) this.error(`${page}, named in vite.config.ts, is gone`);
          load(holder);
        }
        const size = [...loaded].reduce((sum, c) => sum + c.code.length, 0);
        if (loaded.size > scripts || size > kB * 1000) {
          this.error(
            `"${name}" would load ${String(loaded.size)} scripts of ${String(Math.round(size / 1000))} kB: see loads in vite.config.ts`,
          );
        }
      }
    },
  };
}

export default defineConfig({
  plugins: [react(), nexaraDocs(docsDir), loadsWithinLimits()],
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
            // Without this group it goes to those below, and the sign-in page
            // loads the staff app's with it.
            { name: "app", tags: ["$initial"], minShareCount: 2 },
            // The same for each way in after it. Without these the staff app
            // opens with 200 scripts more, one for each set of pages that shares
            // a module: Rolldown merges none of them in a build with a top-level
            // await, and noVNC has one.
            ...loads.flatMap(({ chunk, pages }) => [
              { name: loadedBy(pages, vendorChunk) },
              { name: loadedBy(pages, () => chunk), minShareCount: 2 },
            ]),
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
