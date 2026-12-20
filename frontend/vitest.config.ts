import { configDefaults, defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { fileURLToPath, URL } from "node:url";
import { nexaraDocs } from "./vite-plugin-docs.ts";

// The repository's docs/, which the Documentation page bundles (vite.config.ts).
const docsDir = fileURLToPath(new URL("../docs", import.meta.url));

// Tests of pure logic run in node: no jsdom to build for each file, which is
// most of what they cost (135 files: 61 s under jsdom, 39 s in node).
const LIB_TESTS = "src/**/lib/**/*.test.ts";
// The lib tests that need a DOM (localStorage, window, a hook's render). A new
// one that fails in node with "window is not defined" or the like goes here.
const DOM_LIB_TESTS = [
  "src/features/access/lib/tokens.test.ts",
  "src/features/backup/lib/datastore-options.test.ts",
  "src/features/backup/lib/pbs-version.test.ts",
  "src/features/ceph/lib/pool-options.test.ts",
  "src/features/clusters/lib/ceph-absent.test.ts",
  "src/features/console/lib/console-launch.test.ts",
  "src/features/console/lib/open-console.test.ts",
  "src/features/storage/lib/resolve-disk.test.ts",
  "src/features/tasks/lib/task-log-download.test.ts",
  "src/features/vms/lib/useStopOverrule.test.ts",
  "src/features/vms/lib/vm-action-defs.test.ts",
  "src/lib/accent.test.ts",
  "src/lib/api-client*.test.ts",
  "src/lib/column-layout.test.ts",
  "src/lib/confirm-gate.test.ts",
  "src/lib/download.test.ts",
  "src/lib/format*.test.ts",
  "src/lib/query-client.test.ts",
  "src/lib/refresh-interval.test.ts",
];

export default defineConfig({
  plugins: [react(), nexaraDocs(docsDir)],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  test: {
    setupFiles: ["./src/test/setup.ts"],
    globals: true,
    // Vitest's 5s default assumes a dev box. These dialog tests drive real
    // Radix Selects through jsdom, and a full-suite run puts the slowest of
    // them (AlertRuleForm, BackupJobDialog, AddVeeamServerDialog,
    // EditClusterDialog) at 1.7-2.3s even on an unloaded 12-core box — barely
    // 2x, which loaded CI hardware spends easily. That is what timed out on
    // Gitea run 524. The cost is inherent: userEvent's delay and
    // pointerEventsCheck tunables buy ~5%, the rest is jsdom layout and React
    // re-render. 15s (vitest's own browser-mode default) restores the margin
    // without hiding hangs — waitFor keeps its separate 1s budget, so a stuck
    // assertion still fails in about a second.
    testTimeout: 15_000,
    projects: [
      {
        extends: true,
        test: {
          name: "node",
          environment: "node",
          include: [LIB_TESTS],
          exclude: [...configDefaults.exclude, ...DOM_LIB_TESTS],
        },
      },
      {
        extends: true,
        test: {
          name: "jsdom",
          environment: "jsdom",
          exclude: [...configDefaults.exclude, LIB_TESTS],
        },
      },
      {
        extends: true,
        test: {
          name: "jsdom-lib",
          environment: "jsdom",
          include: DOM_LIB_TESTS,
        },
      },
    ],
  },
});
