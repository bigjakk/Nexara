import { describe, expect, it } from "vitest";
import {
  HISTORY_LIMIT,
  pushHistory,
  trimTranscript,
  type MonitorEntry,
} from "./monitor-transcript";

const entry = (n: number, lines: number): MonitorEntry => ({
  command: `c${String(n)}`,
  lines: Array.from({ length: lines }, () => "x"),
});

// Proxmox's Monitor window trims only when BOTH limits are passed: more than
// 10 commands and more than the line limit in all.
describe("trimTranscript", () => {
  it.each([
    ["few commands, many lines", 3, 2600, 3],
    ["many commands, few lines", 12, 5, 12],
    ["both limits passed", 12, 500, 10],
  ])("%s", (_name, commands, lines, kept) => {
    const entries = Array.from({ length: commands }, (_, i) => entry(i, lines));
    expect(trimTranscript(entries)).toHaveLength(kept);
  });
});

describe("pushHistory", () => {
  it("keeps the last 20 newest first and never an empty line", () => {
    let history: string[] = [];
    for (let i = 0; i < HISTORY_LIMIT + 5; i++) {
      history = pushHistory(history, `c${String(i)}`);
    }
    expect(history).toHaveLength(HISTORY_LIMIT);
    expect(history[0]).toBe("c24");
    expect(pushHistory(history, "  ")).toEqual(history);
  });
});
