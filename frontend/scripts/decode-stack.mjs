// Gives a web UI crash its place in the source. Paste the crash's line of a support bundle's
// nexara.log, or its stack alone:
//
//   npm run decode-stack < crash.txt
//
// Release builds are minified, and keep no source maps: the same source always builds the
// same scripts, so the maps are made again here. Run it in a checkout of the version the
// bundle's about.txt names, after `npm ci`. A script this checkout does not build is left as
// it is: the stack is another version's, or from a tab opened before an upgrade.
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { SourceMap } from "node:module";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { build } from "vite";

const crash = readFileSync(0, "utf8").replaceAll("\\n", "\n");
const dist = mkdtempSync(join(tmpdir(), "nexara-maps-"));
try {
  await build({
    logLevel: "error",
    build: { outDir: dist, emptyOutDir: true, sourcemap: "hidden" },
  });
  const maps = new Map();
  const mapOf = (script) => {
    if (!maps.has(script)) {
      const file = join(dist, "assets", `${script}.map`);
      maps.set(
        script,
        existsSync(file)
          ? new SourceMap(JSON.parse(readFileSync(file, "utf8")))
          : null,
      );
    }
    return maps.get(script);
  };
  const decoded = crash.replace(
    /https?:\/\/[^\s()]*\/assets\/([\w.-]+\.js):(\d+):(\d+)/g,
    (position, script, line, column) => {
      const from = mapOf(script)?.findOrigin(Number(line), Number(column));
      return from?.fileName
        ? `${relative("", resolve(dist, "assets", from.fileName))}:${from.lineNumber}:${from.columnNumber}`
        : position;
    },
  );
  process.stdout.write(decoded);
} finally {
  rmSync(dist, { recursive: true, force: true });
}
