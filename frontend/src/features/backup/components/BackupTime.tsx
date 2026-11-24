import { DateTime } from "@/components/DateTime";
import { formatExactDateTime } from "@/lib/format";
import { usePreferencesStore } from "@/stores/preferences-store";

/**
 * A backup's time in a list: exact, and how long ago where the date
 * preference reads relative. Under the iso and locale formats the second part
 * would repeat the first, so it is left out.
 */
export function BackupTime({ unixSeconds }: { unixSeconds: number }) {
  const display = usePreferencesStore((s) => s.preferences.dateDisplay);
  const ms = unixSeconds * 1000;
  return (
    <span className="whitespace-nowrap">
      <span className="tabular-nums">{formatExactDateTime(ms)}</span>
      {(display === "auto" || display === "relative") && (
        <span className="ml-2 text-xs text-muted-foreground">
          <DateTime value={ms} auto="relative" />
        </span>
      )}
    </span>
  );
}
