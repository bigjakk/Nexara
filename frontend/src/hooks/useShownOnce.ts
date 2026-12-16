import { useEffect, useState } from "react";

/**
 * Whether the page has been shown yet. A console opened behind this tab
 * (Ctrl/⌘-click) or restored with the browser dials when it is first looked
 * at, as a floating console's tab does: every dial mints an audited token and
 * holds a Proxmox console.
 */
export function useShownOnce(): boolean {
  const [shown, setShown] = useState(
    () => document.visibilityState === "visible",
  );
  useEffect(() => {
    if (shown) return;
    function onChange() {
      if (document.visibilityState === "visible") setShown(true);
    }
    document.addEventListener("visibilitychange", onChange);
    return () => {
      document.removeEventListener("visibilitychange", onChange);
    };
  }, [shown]);
  return shown;
}
