/**
 * The Monitor tab's transcript, kept as Proxmox's Monitor window keeps it
 * (pve-manager www/manager6/qemu/Monitor.js): oldest commands are dropped
 * with their output once there are both more than COMMAND_LIMIT commands and
 * more than LINE_LIMIT lines in all; and the command history ↑/↓ walks holds
 * the last HISTORY_LIMIT commands, newest first.
 */
export const COMMAND_LIMIT = 10;
export const LINE_LIMIT = 5000;
export const HISTORY_LIMIT = 20;

export interface MonitorEntry {
  /** What was typed, or null for the greeting. */
  command: string | null;
  /** What came back; empty while the command runs. */
  lines: string[];
  failed?: boolean;
}

function lineCount(entries: readonly MonitorEntry[]): number {
  return entries.reduce((n, e) => n + 1 + e.lines.length, 0);
}

/** The entries with the oldest dropped until one limit holds again. */
export function trimTranscript(
  entries: readonly MonitorEntry[],
): MonitorEntry[] {
  let kept = [...entries];
  while (kept.length > COMMAND_LIMIT && lineCount(kept) > LINE_LIMIT) {
    kept = kept.slice(1);
  }
  return kept;
}

/** A command at the front of the history; an empty line is never kept. */
export function pushHistory(
  history: readonly string[],
  command: string,
): string[] {
  if (command.trim() === "") return [...history];
  return [command, ...history].slice(0, HISTORY_LIMIT);
}

/** The text a monitor answer is shown as: its lines, the last empty one dropped. */
export function outputLines(output: string): string[] {
  const lines = output.replace(/\r\n/g, "\n").split("\n");
  if (lines.length > 0 && lines[lines.length - 1] === "") lines.pop();
  return lines;
}
