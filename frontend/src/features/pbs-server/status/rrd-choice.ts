import {
  IO_TIMEFRAMES,
  type IOTimeframe,
} from "@/features/backup/components/datastore-timeframes";
import { RRD_CFS, type RRDCf } from "./server-charts";

export interface RRDChoice {
  timeframe: IOTimeframe;
  cf: RRDCf;
}

const KEY = "nexara.pbs-server.rrd";
const DEFAULT: RRDChoice = { timeframe: "hour", cf: "AVERAGE" };

/** The window and function kept in this browser; PBS's default (Hour, Average) when none or unreadable. */
export function loadRRDChoice(): RRDChoice {
  try {
    const raw: unknown = JSON.parse(window.localStorage.getItem(KEY) ?? "null");
    if (typeof raw === "object" && raw !== null) {
      const { timeframe, cf } = raw as Record<string, unknown>;
      const frame = IO_TIMEFRAMES.find((tf) => tf.value === timeframe);
      const fn = RRD_CFS.find((c) => c === cf);
      if (frame !== undefined && fn !== undefined) {
        return { timeframe: frame.value, cf: fn };
      }
    }
  } catch {
    // Storage can be blocked or hold something else: the default serves.
  }
  return DEFAULT;
}

export function saveRRDChoice(choice: RRDChoice): void {
  try {
    window.localStorage.setItem(KEY, JSON.stringify(choice));
  } catch {
    // A preference, not state worth failing for.
  }
}
