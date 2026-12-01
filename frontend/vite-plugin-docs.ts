import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { Plugin } from "vite";
import type { DocId } from "./src/features/docs/lib/chapters.ts";
import { buildDocsData } from "./src/features/docs/lib/model.ts";

const MODULE_ID = "virtual:nexara-docs";
const RESOLVED_ID = `\0${MODULE_ID}`;

/**
 * Serves the Documentation page (src/features/docs) docs/admin-guide.md and
 * docs/installation.md, parsed at build time into ready-made HTML trees with
 * GitHub's anchors (lib/model.ts), as `virtual:nexara-docs`. Parsing here
 * keeps the markdown parser out of the browser: it took a second on the first
 * open, and its GFM autolinker's lookbehind regexes throw on Safari < 16.4.
 */
export function nexaraDocs(dir: string): Plugin {
  return {
    name: "nexara-docs",
    resolveId(id) {
      return id === MODULE_ID ? RESOLVED_ID : null;
    },
    load(id) {
      if (id !== RESOLVED_ID) return null;
      const read = (doc: DocId) => {
        const file = join(dir, `${doc}.md`);
        this.addWatchFile(file);
        return readFileSync(file, "utf8");
      };
      const data = buildDocsData({
        "admin-guide": read("admin-guide"),
        installation: read("installation"),
      });
      // docs-guard.test.ts fails on these; the build only warns.
      for (const problem of data.problems) this.warn(problem);
      // JSON.parse of a string reads faster than the same object literal.
      return `export default JSON.parse(${JSON.stringify(JSON.stringify(data))});`;
    },
  };
}
