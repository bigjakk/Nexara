import type { RootOptions } from "react-dom/client";
import {
  apiClient,
  ApiClientError,
  RefreshFailedError,
  StaleSessionError,
} from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

// What the server takes (registry_support.go): a longer text is refused whole.
const MAX_ERROR = 1000;
const MAX_STACK = 8000;
const MAX_PAGE = 300;

// A page that fails each time it is drawn says so once, and one that fails in
// ever new ways stops here: the server allows an account 20 an hour.
const MAX_PER_LOAD = 5;
const reported = new Set<string>();

// Settles once the page knows whose session it has (watchForCrashes).
let resumed: Promise<unknown> = Promise.resolve();

/**
 * A deploy replaces the content-hashed chunk files, so a still-open tab's lazy
 * route imports start rejecting. ErrorBoundary reloads for it; it is no crash.
 */
export function isStaleChunkError(error: Error): boolean {
  return /failed to fetch dynamically imported module|error loading dynamically imported module|importing a module script failed|loading chunk \S+ failed/i.test(
    error.message,
  );
}

/**
 * Notes a crash of this page in the server log, which the support bundle holds;
 * the browser's console, where it goes besides, is lost with the tab. It is sent
 * to the Nexara this page came from and nowhere else, and signed out the server
 * refuses it.
 */
function reportCrash(raised: unknown, componentStack = ""): void {
  if (raised instanceof StaleSessionError) return;
  if (raised instanceof Error && isStaleChunkError(raised)) return;
  const [error, stack] =
    raised instanceof Error
      ? [`${raised.name}: ${raised.message}`, raised.stack ?? ""]
      : [String(raised), ""];
  const crash = `${error}\n${stack}`;
  if (reported.has(crash) || reported.size >= MAX_PER_LOAD) return;
  reported.add(crash);
  const report = {
    error: error.slice(0, MAX_ERROR),
    page: window.location.pathname.slice(0, MAX_PAGE),
    stack: stack.slice(0, MAX_STACK),
    component_stack: componentStack.slice(0, MAX_STACK),
  };
  resumed
    .then(() => apiClient.post(apiPath`/api/v1/support/ui-crashes`, report))
    // Nothing is told of a report that failed: the page has crashed already.
    .catch(() => undefined);
}

/**
 * The root's option that hears of every error a boundary catches, the router's
 * own included. Each boundary prints what it caught itself.
 */
export const crashReporting = {
  onCaughtError: (error, { componentStack }) => {
    reportCrash(error, componentStack);
  },
} satisfies RootOptions;

/**
 * Reports what no boundary catches: an error in an event handler, or in a promise
 * nobody waits for. Not a request the server refused, which is an answer, nor what
 * Nexara's own code did not raise: a browser extension's errors reach the window too.
 *
 * `resuming` is the page's resume of its session. A report waits for it: one sent
 * sooner has no token, and asking for one would race the resume for its cookie.
 */
export function watchForCrashes(resuming: Promise<unknown>): void {
  resumed = resuming.catch(() => undefined);
  const ours = (raised: unknown) => {
    if (raised instanceof ApiClientError) return;
    if (raised instanceof RefreshFailedError) return;
    if (
      raised instanceof Error &&
      raised.stack?.includes(window.location.origin)
    )
      reportCrash(raised);
  };
  window.addEventListener("error", (event) => {
    ours(event.error);
  });
  window.addEventListener("unhandledrejection", (event) => {
    ours(event.reason);
  });
}
