import { DateTime } from "@/components/DateTime";
import { formatExactDateTime } from "@/lib/format";
import { usePreferencesStore } from "@/stores/preferences-store";

/**
 * A backup's time in a list: exact, and how long ago where the date
 * preference reads relative. Under the iso and locale formats the second part
 * would repeat the first, so it is left out. Below sm the second part takes
 * its own line and the exact time may wrap where its cell allows, or a
 * phone's row is pushed past the screen's edge with its actions.
 */
export function BackupTime({ unixSeconds }: { unixSeconds: number }) {
  const display = usePreferencesStore((s) => s.preferences.dateDisplay);
  const ms = unixSeconds * 1000;
  const relative = display === "auto" || display === "relative";
  return (
    <span className="sm:whitespace-nowrap">
      {/* DateTime reads the exact time out after the relative part: without
          this a screen reader hears it twice. */}
      <span className="tabular-nums" aria-hidden={relative || undefined}>
        {formatExactDateTime(ms)}
      </span>
      {relative && (
        <span className="block whitespace-nowrap text-xs text-muted-foreground sm:ml-2 sm:inline">
          <DateTime value={ms} auto="relative" />
        </span>
      )}
    </span>
  );
}
