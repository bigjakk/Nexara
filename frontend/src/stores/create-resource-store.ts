import { create } from "zustand";
import type { VMFolder } from "@/types/api";

export type CreateKind = "vm" | "ct" | "import";

/** The folder a create was started from, which the new guest is filed into. */
export type CreateFolder = Pick<VMFolder, "id" | "name">;

interface CreateResourceState {
  // The create dialog currently open (null = none).
  dialog: CreateKind | null;
  // Cluster the open dialog targets.
  clusterId: string;
  // A create request awaiting a cluster choice (multi-cluster installs).
  pendingType: CreateKind | null;
  // The folder whose menu started the open dialog, if any.
  folder: CreateFolder | null;
}

interface CreateResourceActions {
  // Begin a create flow. Pass clusterId when the caller already knows it
  // (e.g. a context menu on a specific cluster); omit it to let the globally
  // mounted CreateResourceDialogs resolve the cluster (auto for single-cluster,
  // picker for multi-cluster). A folder's menu passes the folder as well.
  request: (
    type: CreateKind,
    clusterId?: string,
    folder?: CreateFolder,
  ) => void;
  pickCluster: (clusterId: string) => void;
  cancelPending: () => void;
  close: () => void;
  // The signed-in session ended: drop the open dialog and the cluster and
  // folder it targeted. AppShell mounts CreateResourceDialogs from this store,
  // so one left open would reappear for whoever signs in next.
  resetSession: () => void;
}

export const useCreateResourceStore = create<
  CreateResourceState & CreateResourceActions
>()((set, get) => ({
  dialog: null,
  clusterId: "",
  pendingType: null,
  folder: null,

  request: (type, clusterId, folder) => {
    if (clusterId) {
      set({
        dialog: type,
        clusterId,
        pendingType: null,
        folder: folder ?? null,
      });
    } else {
      set({ pendingType: type });
    }
  },
  pickCluster: (clusterId) => {
    const pending = get().pendingType;
    if (pending) {
      set({ dialog: pending, clusterId, pendingType: null, folder: null });
    }
  },
  cancelPending: () => {
    set({ pendingType: null });
  },
  close: () => {
    set({ dialog: null, folder: null });
  },
  resetSession: () => {
    set({ dialog: null, clusterId: "", pendingType: null, folder: null });
  },
}));
