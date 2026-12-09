import { useState } from "react";
import { useIsMobile } from "@/hooks/useIsMobile";

/** Where a desktop's choice to show the panel is kept: one for every list. */
const STORAGE_KEY = "nexara.listFilters.open";

function readOpen(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

function writeOpen(open: boolean) {
  try {
    if (open) localStorage.setItem(STORAGE_KEY, "1");
    else localStorage.removeItem(STORAGE_KEY);
  } catch {
    // Not kept: the panel starts closed next time.
  }
}

/**
 * Whether a list's filters panel is shown. A desktop keeps the choice; on a
 * phone the panel is a sheet, and starts closed.
 */
export function useFiltersPanel() {
  const isMobile = useIsMobile();
  const [desktopOpen, setDesktopOpen] = useState(readOpen);
  const [sheetOpen, setSheetOpen] = useState(false);
  return isMobile
    ? { open: sheetOpen, setOpen: setSheetOpen }
    : {
        open: desktopOpen,
        setOpen: (open: boolean) => {
          setDesktopOpen(open);
          writeOpen(open);
        },
      };
}
