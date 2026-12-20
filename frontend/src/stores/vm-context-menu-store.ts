import { create } from "zustand";
import type { ResourceKind } from "@/features/vms/types/vm";

export interface VMContextTarget {
  clusterId: string;
  resourceId: string;
  vmid: number;
  name: string;
  kind: ResourceKind;
  status: string;
  /** A running VM's halted QEMU state (VMResponse.run_state), if any. */
  runState?: string | undefined;
  lockState?: string | undefined;
  currentNode: string;
  template?: boolean;
}

type OpenDialog =
  | "snapshot"
  | "clone"
  | "clone-to-template"
  | "deploy"
  | "migrate"
  | "destroy"
  | "convert-to-template"
  | "confirm-action"
  | "move-to-folder"
  | null;

interface VMContextMenuState {
  target: VMContextTarget | null;
  openDialog: OpenDialog;
  confirmAction: string | null;
  confirmActionLabel: string | null;
}

interface VMContextMenuActions {
  openSnapshot: (target: VMContextTarget) => void;
  openClone: (target: VMContextTarget) => void;
  openCloneToTemplate: (target: VMContextTarget) => void;
  openDeploy: (target: VMContextTarget) => void;
  openMigrate: (target: VMContextTarget) => void;
  openDestroy: (target: VMContextTarget) => void;
  openConvertToTemplate: (target: VMContextTarget) => void;
  openConfirmAction: (
    target: VMContextTarget,
    action: string,
    label: string,
  ) => void;
  openMoveToFolder: (target: VMContextTarget) => void;
  closeDialog: () => void;
  /**
   * The signed-in session ended: drop the target as well as the dialog.
   * closeDialog keeps the target, which names a guest and its node, and
   * AppShell mounts VMContextDialogs from this store — so a session that ended
   * with the destroy dialog open would show it to whoever signs in next.
   */
  resetSession: () => void;
}

export const useVMContextMenuStore = create<
  VMContextMenuState & VMContextMenuActions
>()((set) => ({
  target: null,
  openDialog: null,
  confirmAction: null,
  confirmActionLabel: null,

  openSnapshot: (target) => {
    set({ target, openDialog: "snapshot" });
  },
  openClone: (target) => {
    set({ target, openDialog: "clone" });
  },
  openCloneToTemplate: (target) => {
    set({ target, openDialog: "clone-to-template" });
  },
  openDeploy: (target) => {
    set({ target, openDialog: "deploy" });
  },
  openMigrate: (target) => {
    set({ target, openDialog: "migrate" });
  },
  openDestroy: (target) => {
    set({ target, openDialog: "destroy" });
  },
  openConvertToTemplate: (target) => {
    set({ target, openDialog: "convert-to-template" });
  },
  openConfirmAction: (target, action, label) => {
    set({
      target,
      openDialog: "confirm-action",
      confirmAction: action,
      confirmActionLabel: label,
    });
  },
  openMoveToFolder: (target) => {
    set({ target, openDialog: "move-to-folder" });
  },
  closeDialog: () => {
    set({ openDialog: null, confirmAction: null, confirmActionLabel: null });
  },
  resetSession: () => {
    set({
      target: null,
      openDialog: null,
      confirmAction: null,
      confirmActionLabel: null,
    });
  },
}));
