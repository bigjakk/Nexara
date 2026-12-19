import type { PortalMachineDetail } from "@/types/api";

export type MachineTab =
  "overview" | "snapshots" | "backups" | "people" | "activity" | "settings";

/** The tabs the caller may open: each needs its read permission. */
export function availableTabs(m: PortalMachineDetail): MachineTab[] {
  const has = (p: string) => m.permissions.includes(p);
  const tabs: MachineTab[] = ["overview"];
  if (has("snapshot.read")) tabs.push("snapshots");
  if (has("backup.read")) tabs.push("backups");
  if (has("user.read")) tabs.push("people");
  if (has("activity.read")) tabs.push("activity");
  if (has("settings.password") && m.kind === "vm") tabs.push("settings");
  return tabs;
}
