import { createContext, useContext } from "react";
import {
  create,
  createStore,
  useStore,
  type StateCreator,
  type StoreApi,
} from "zustand";
import { persist } from "zustand/middleware";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type {
  ConsoleTab,
  ConsoleTarget,
  ConsoleStatus,
  ConsoleType,
} from "@/features/console/types/console";

export type WindowMode = "hidden" | "minimized" | "floating" | "maximized";

interface ConsoleState {
  tabs: ConsoleTab[];
  activeTabId: string | null;
  windowMode: WindowMode;
  windowPosition: { x: number; y: number };
  windowSize: { width: number; height: number };
}

interface ConsoleActions {
  addTab: (tab: ConsoleTarget) => string;
  removeTab: (id: string) => void;
  setActiveTab: (id: string) => void;
  updateTabStatus: (id: string, status: ConsoleStatus) => void;
  reconnectTab: (id: string) => void;
  /** Update node for all tabs matching a VM and trigger reconnect. */
  updateTabNode: (clusterID: string, vmid: number, newNode: string) => void;
  /** Resolve the VM's current node via API and reconnect. */
  resolveAndReconnect: (id: string) => Promise<void>;
  setWindowMode: (mode: WindowMode) => void;
  setWindowPosition: (pos: { x: number; y: number }) => void;
  setWindowSize: (size: { width: number; height: number }) => void;
  /** Show the floating console — if hidden opens as floating, if minimized restores. */
  showConsole: () => void;
  /**
   * The window's ×: its sessions end with it. Hiding it alone left each one on
   * the Console page as "open, none connected"; Minimize is the button that
   * keeps them.
   */
  closeWindow: () => void;
  /**
   * The signed-in session ended: drop every tab and hide the window. The tabs
   * name the guests and nodes the previous user opened (and, persisted, would
   * come back on the next sign-in, the active one dialling at once), so they
   * are theirs and not the browser's. Where the window sits and how big it is
   * is the browser's, and stays.
   */
  resetSession: () => void;
}

type ConsoleStore = ConsoleState & ConsoleActions;

const PERSIST_KEY = "nexara-console-tabs";

let nextId = Date.now();

function generateTabId(type: ConsoleType, node: string, vmid?: number): string {
  nextId++;
  const suffix = vmid !== undefined ? `-${String(vmid)}` : "";
  return `${type}-${node}${suffix}-${String(nextId)}`;
}

function defaultPosition(): { x: number; y: number } {
  if (typeof window === "undefined") return { x: 100, y: 100 };
  return {
    x: Math.max(0, window.innerWidth - 820),
    y: Math.max(0, window.innerHeight - 520),
  };
}

/**
 * Whether the copy of the store in storage holds nothing of a session: no tab,
 * no active tab, the window not shown. Another tab persists on every change it
 * makes, so this tab's memory can be at its defaults while storage is not, and
 * it is storage a reload reads back. What cannot be read — a corrupt value, a
 * storage that answers late — is not "nothing": it is replaced, which is what
 * forgetting a session is for.
 */
function persistedCopyIsAtDefaults(): boolean {
  try {
    const stored = useConsoleStore.persist
      .getOptions()
      .storage?.getItem(PERSIST_KEY);
    if (stored === undefined || stored === null) return true;
    if ("then" in stored) return false;
    const { tabs, activeTabId, windowMode } = stored.state;
    return tabs.length === 0 && activeTabId === null && windowMode === "hidden";
  } catch {
    return false;
  }
}

/**
 * The state and actions every console store has: the floating console's
 * (useConsoleStore, saved) and each console tab's (createConsoleSessionStore,
 * saved nowhere). `savedCopyIsAtDefaults` is resetSession's question about
 * the saved copy, which only the floating console's has.
 */
function consoleStore(
  savedCopyIsAtDefaults: () => boolean,
): StateCreator<ConsoleStore> {
  return (set, get) => ({
    tabs: [],
    activeTabId: null,
    windowMode: "hidden",
    windowPosition: defaultPosition(),
    windowSize: { width: 800, height: 500 },

    addTab: (tab) => {
      const state = get();

      // If a tab already exists for the same console target, focus it instead of duplicating
      const existing = state.tabs.find(
        (t) =>
          t.clusterID === tab.clusterID &&
          t.node === tab.node &&
          t.type === tab.type &&
          t.pbsServerId === tab.pbsServerId &&
          t.vmid === tab.vmid,
      );
      if (existing) {
        const newWindowMode =
          state.windowMode === "hidden"
            ? ("floating" as WindowMode)
            : state.windowMode;
        set({ activeTabId: existing.id, windowMode: newWindowMode });
        return existing.id;
      }

      const id = generateTabId(tab.type, tab.node, tab.vmid);
      const newTab: ConsoleTab = {
        ...tab,
        id,
        status: "connecting",
        reconnectKey: 0,
      };
      const newWindowMode =
        state.windowMode === "hidden"
          ? ("floating" as WindowMode)
          : state.windowMode;
      set({
        tabs: [...state.tabs, newTab],
        activeTabId: id,
        windowMode: newWindowMode,
      });
      return id;
    },

    removeTab: (id) => {
      set((state) => {
        const filtered = state.tabs.filter((t) => t.id !== id);
        let newActiveId = state.activeTabId;
        if (state.activeTabId === id) {
          const lastTab = filtered[filtered.length - 1];
          newActiveId = lastTab !== undefined ? lastTab.id : null;
        }
        const newWindowMode =
          filtered.length === 0 ? ("hidden" as WindowMode) : state.windowMode;
        return {
          tabs: filtered,
          activeTabId: newActiveId,
          windowMode: newWindowMode,
        };
      });
    },

    setActiveTab: (id) => {
      set({ activeTabId: id });
    },

    updateTabStatus: (id, status) => {
      set((state) => ({
        tabs: state.tabs.map((t) => (t.id === id ? { ...t, status } : t)),
      }));
    },

    reconnectTab: (id) => {
      set((state) => ({
        tabs: state.tabs.map((t) =>
          t.id === id
            ? { ...t, status: "connecting", reconnectKey: t.reconnectKey + 1 }
            : t,
        ),
      }));
    },

    updateTabNode: (clusterID, vmid, newNode) => {
      set((state) => ({
        tabs: state.tabs.map((t) => {
          if (
            t.clusterID !== clusterID ||
            t.vmid !== vmid ||
            t.node === newNode
          ) {
            return t;
          }
          // A never-opened tab is retargeted silently. Bumping reconnectKey
          // would activate it, dialling a console the user hasn't opened.
          if (t.status === "idle") {
            return { ...t, node: newNode };
          }
          return {
            ...t,
            node: newNode,
            status: "connecting" as const,
            reconnectKey: t.reconnectKey + 1,
          };
        }),
      }));
    },

    resolveAndReconnect: async (id) => {
      const state = get();
      const tab = state.tabs.find((t) => t.id === id);
      if (!tab) return;

      // For VM/CT tabs with a resourceId, resolve the current node before reconnecting.
      // This handles DRS migrations where the VM has moved to a different node.
      if (tab.vmid !== undefined && tab.resourceId && tab.kind) {
        try {
          const vmEndpoint =
            tab.kind === "ct"
              ? apiPath`/api/v1/clusters/${tab.clusterID}/containers/${tab.resourceId}`
              : apiPath`/api/v1/clusters/${tab.clusterID}/vms/${tab.resourceId}`;
          const vm = await apiClient.get<{
            node_id: string;
            status?: string;
          }>(vmEndpoint);

          // Guest is powered off — park instead of reconnect-looping against
          // a dead guest. useGuestPowerSync resumes the tab when it starts.
          if ((vm.status ?? "").toLowerCase() === "stopped") {
            get().updateTabStatus(id, "guest-stopped");
            return;
          }

          const nodesEndpoint = apiPath`/api/v1/clusters/${tab.clusterID}/nodes`;
          const nodes = await apiClient.list<{ id: string; name: string }>(
            nodesEndpoint,
          );
          const resolved = nodes.find((n) => n.id === vm.node_id);

          if (resolved && resolved.name !== tab.node) {
            // Node changed (migration) — update node and reconnect
            set((s) => ({
              tabs: s.tabs.map((t) =>
                t.id === id
                  ? {
                      ...t,
                      node: resolved.name,
                      status: "connecting",
                      reconnectKey: t.reconnectKey + 1,
                    }
                  : t,
              ),
            }));
            return;
          }
        } catch {
          // Failed to resolve — reconnect with current node
        }
      }

      // Same node or node_shell — just reconnect
      set((s) => ({
        tabs: s.tabs.map((t) =>
          t.id === id
            ? { ...t, status: "connecting", reconnectKey: t.reconnectKey + 1 }
            : t,
        ),
      }));
    },

    setWindowMode: (mode) => {
      set({ windowMode: mode });
    },

    setWindowPosition: (pos) => {
      set({ windowPosition: pos });
    },

    setWindowSize: (size) => {
      set({
        windowSize: {
          width: Math.max(400, size.width),
          height: Math.max(300, size.height),
        },
      });
    },

    showConsole: () => {
      const state = get();
      if (state.windowMode === "hidden" || state.windowMode === "minimized") {
        set({ windowMode: "floating" });
      }
    },

    closeWindow: () => {
      set({ tabs: [], activeTabId: null, windowMode: "hidden" });
    },

    resetSession: () => {
      // Nothing to forget, here or in storage: persist writes the store to
      // localStorage on every set, changed or not, and a signed-out boot would
      // otherwise write a window position derived from the viewport — and fail,
      // if the quota is full — to forget nothing.
      const state = get();
      if (
        state.tabs.length === 0 &&
        state.activeTabId === null &&
        state.windowMode === "hidden" &&
        savedCopyIsAtDefaults()
      ) {
        return;
      }
      set({ tabs: [], activeTabId: null, windowMode: "hidden" });
    },
  });
}

export const useConsoleStore = create<ConsoleStore>()(
  persist(consoleStore(persistedCopyIsAtDefaults), {
    name: PERSIST_KEY,
    // v1 persists tabs as "idle" rather than "connecting". Tabs written by
    // v0 come back mid-flight ("connecting"/"connected") even though no
    // socket survived the reload, which would leave a restored background
    // tab spinning forever now that connecting is lazy — so reset them.
    version: 1,
    migrate: (persisted) => {
      const state = persisted as Partial<ConsoleState> | undefined;
      if (!state?.tabs) return state as ConsoleState & ConsoleActions;
      const tabs: ConsoleTab[] = state.tabs.map((t) => ({
        ...t,
        status: "idle",
        reconnectKey: 0,
      }));
      return { ...state, tabs } as ConsoleState & ConsoleActions;
    },
    partialize: (state) => ({
      tabs: state.tabs.map((t) => ({
        ...t,
        // Nothing is connected on rehydrate; the active tab dials on mount
        // and the rest stay idle until you switch to them.
        status: "idle",
        reconnectKey: 0,
      })),
      activeTabId: state.activeTabId,
      windowMode: state.tabs.length > 0 ? state.windowMode : "hidden",
      windowPosition: state.windowPosition,
      windowSize: state.windowSize,
    }),
  }),
);

/**
 * The store of a console in a browser tab of its own (ConsoleSessionPage): that
 * one session, saved nowhere. The tab's URL is all a reload needs, and the
 * floating console's saved copy is another tab's — this one never reads it
 * (it would dial its tabs, or come up minimized) nor writes over it.
 */
export function createConsoleSessionStore(
  target: ConsoleTarget,
): StoreApi<ConsoleStore> {
  const store = createStore<ConsoleStore>()(consoleStore(() => true));
  store.getState().addTab(target);
  return store;
}

/**
 * The console store the viewers below read and write: the floating console's,
 * unless a console page provides its session's (createConsoleSessionStore).
 */
export const ConsoleStoreContext =
  createContext<StoreApi<ConsoleStore>>(useConsoleStore);

/** The console store this component belongs to (see ConsoleStoreContext). */
export function useConsoleStoreApi(): StoreApi<ConsoleStore> {
  return useContext(ConsoleStoreContext);
}

/** A selector on the console store this component belongs to. */
export function useConsoleSession<T>(selector: (state: ConsoleStore) => T): T {
  return useStore(useConsoleStoreApi(), selector);
}
