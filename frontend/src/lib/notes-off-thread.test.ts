import type { Root } from "hast";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { NotesReply } from "./markdown-notes.worker";
import {
  OFF_THREAD_BUDGET_MS,
  WORKER_LOAD_ALLOWANCE_MS,
  parseNotesOffThread,
} from "./notes-off-thread";

/** The slice of the browser's Worker the helper drives. */
class FakeWorker {
  static last: FakeWorker | null = null;
  onmessage: ((e: { data: NotesReply }) => void) | null = null;
  onerror: (() => void) | null = null;
  terminated = false;
  posted: unknown[] = [];
  constructor() {
    FakeWorker.last = this;
  }
  postMessage(job: unknown) {
    this.posted.push(job);
  }
  terminate() {
    this.terminated = true;
  }
}

const TREE: Root = { type: "root", children: [] };

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("parseNotesOffThread", () => {
  // The budget keeps a crafted note from holding a worker for tens of seconds;
  // it starts once the worker has loaded, so a cold fetch does not spend it.
  it.each([
    ["answers with the worker's tree", true, 0, TREE],
    ["gives up at the budget", true, OFF_THREAD_BUDGET_MS, null],
    [
      "gives up on a worker that never loads",
      false,
      WORKER_LOAD_ALLOWANCE_MS,
      null,
    ],
  ])("%s, and ends the worker", async (_, loads, wait, want) => {
    vi.useFakeTimers();
    vi.stubGlobal("Worker", FakeWorker);
    const job = parseNotesOffThread("# notes", "p-");
    const worker = FakeWorker.last;
    expect(worker?.posted).toEqual([]);

    if (loads) {
      vi.advanceTimersByTime(OFF_THREAD_BUDGET_MS + 1);
      worker?.onmessage?.({ data: { kind: "ready" } });
      expect(worker?.posted).toEqual([{ text: "# notes", idPrefix: "p-" }]);
    }
    if (want !== null)
      worker?.onmessage?.({ data: { kind: "tree", tree: TREE } });
    else vi.advanceTimersByTime(wait);

    expect(await job.result).toBe(want);
    expect(worker?.terminated).toBe(true);
  });
});
