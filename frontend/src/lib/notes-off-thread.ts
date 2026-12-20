import type { Root } from "hast";

import type { NotesJob, NotesReply } from "./markdown-notes.worker";

/**
 * How long a note past the main thread's limit may take to format, counted
 * from when the worker has loaded. The parser is quadratic on crafted input, so
 * the worker is ended at the budget and the note shows as plain text: the page
 * never waits on it.
 */
export const OFF_THREAD_BUDGET_MS = 2000;

/** How long the worker's script may take to arrive, on a cold cache. */
export const WORKER_LOAD_ALLOWANCE_MS = 10_000;

/**
 * Formats a long note in a worker: the sanitised tree, or null when it took
 * longer than `budgetMs`, the worker failed or never loaded, or the browser
 * runs no workers. `cancel` ends the worker early (the note was replaced or
 * left the page).
 */
export function parseNotesOffThread(
  text: string,
  idPrefix: string,
  budgetMs = OFF_THREAD_BUDGET_MS,
): { result: Promise<Root | null>; cancel: () => void } {
  const none = { result: Promise.resolve(null), cancel: () => undefined };
  if (typeof Worker === "undefined") return none;
  let worker: Worker;
  try {
    worker = new Worker(
      new URL("./markdown-notes.worker.ts", import.meta.url),
      { type: "module" },
    );
  } catch {
    return none;
  }
  let settle: (tree: Root | null) => void = () => undefined;
  const result = new Promise<Root | null>((resolve) => {
    settle = resolve;
  });
  const giveUpIn = (ms: number) =>
    setTimeout(() => {
      done(null);
    }, ms);
  let timer = giveUpIn(WORKER_LOAD_ALLOWANCE_MS);
  function done(tree: Root | null) {
    clearTimeout(timer);
    worker.terminate();
    settle(tree);
  }
  worker.onmessage = (e: MessageEvent<NotesReply>) => {
    if (e.data.kind === "tree") {
      done(e.data.tree);
      return;
    }
    // Loaded: the budget is for the parse, not for fetching the script.
    clearTimeout(timer);
    timer = giveUpIn(budgetMs);
    const job: NotesJob = { text, idPrefix };
    worker.postMessage(job);
  };
  worker.onerror = () => {
    done(null);
  };
  return {
    result,
    cancel: () => {
      done(null);
    },
  };
}
