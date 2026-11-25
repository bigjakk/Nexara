import { afterEach, describe, expect, it } from "vitest";
import { render } from "@testing-library/react";

import { formatExactDateTime } from "@/lib/format";
import { usePreferencesStore } from "@/stores/preferences-store";
import { BackupTime } from "./BackupTime";

afterEach(() => {
  usePreferencesStore.getState().setPreferences({ dateDisplay: "auto" });
});

// A screen reader hears the exact time once: with the relative part shown,
// DateTime reads it out after that part; without it, the visible one is all.
describe("BackupTime", () => {
  it.each(["auto", "iso"] as const)(
    "under %s reads out the exact time once",
    (dateDisplay) => {
      usePreferencesStore.getState().setPreferences({ dateDisplay });
      const { container } = render(<BackupTime unixSeconds={1700000000} />);
      const spoken = container.cloneNode(true) as HTMLElement;
      spoken.querySelectorAll('[aria-hidden="true"]').forEach((el) => {
        el.remove();
      });
      const exact = formatExactDateTime(1700000000 * 1000);
      expect(spoken.textContent.split(exact)).toHaveLength(2);
    },
  );
});
