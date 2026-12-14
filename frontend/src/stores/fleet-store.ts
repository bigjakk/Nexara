import { create } from "zustand";

// Which clusters the dashboard's Fleet widget shows open, as the user left
// them in this browser. A cluster with no choice here takes the widget's
// default. Only cluster ids, so a sign-out keeps it, as it keeps the tree's
// expanded keys (stores/session-reset.ts).

interface FleetState {
  /** Open (true) or closed (false) by the user's own click, by cluster id. */
  open: Readonly<Record<string, boolean>>;
  setOpen: (clusterId: string, open: boolean) => void;
}

const STORAGE_KEY = "nexara-fleet-open";

function loadStored(): Record<string, boolean> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === null) return {};
    const parsed: unknown = JSON.parse(raw);
    if (
      parsed === null ||
      typeof parsed !== "object" ||
      Array.isArray(parsed)
    ) {
      return {};
    }
    return Object.fromEntries(
      Object.entries(parsed).filter(
        (entry): entry is [string, boolean] => typeof entry[1] === "boolean",
      ),
    );
  } catch {
    return {};
  }
}

export const useFleetStore = create<FleetState>()((set, get) => ({
  open: loadStored(),
  setOpen: (clusterId, open) => {
    const next = { ...get().open, [clusterId]: open };
    set({ open: next });
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    } catch {
      // Storage full or refused: the choice still holds until a reload.
    }
  },
}));
