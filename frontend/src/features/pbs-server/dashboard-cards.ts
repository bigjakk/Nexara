import { lazy, type ComponentType, type LazyExoticComponent } from "react";
import type { PBS_FEATURES } from "@/features/backup/lib/pbs-version";
import type { PBSServerCan } from "./hooks/usePBSServerCan";

export interface PBSDashboardCard {
  id: string;
  /** Position on the Dashboard: 10, 20, 30… */
  order: number;
  /** Two to a row from lg up, or the whole row. */
  span: "half" | "full";
  can: (c: PBSServerCan) => boolean;
  minVersion?: keyof typeof PBS_FEATURES;
  component: LazyExoticComponent<ComponentType<{ pbsId: string }>>;
}

/**
 * The Dashboard's cards in PBS's own order (Dashboard.js:236-293):
 * block-shared, each group adds its own entries below its marker.
 */
export const PBS_DASHBOARD_CARDS: readonly PBSDashboardCard[] = [
  // B: frame
  {
    id: "server",
    order: 10,
    span: "full",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("@/features/backup/components/PBSServerSummary").then((m) => ({
        default: m.PBSServerSummary,
      })),
    ),
  },
  // B: status (BS2 longest-tasks 30, running-tasks 40, task-summary 50; BS4 subscription 60)
  {
    id: "longest-tasks",
    order: 30,
    span: "half",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("./status/LongestTasksCard").then((m) => ({
        default: m.LongestTasksCard,
      })),
    ),
  },
  {
    id: "running-tasks",
    order: 40,
    span: "half",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("./status/RunningTasksCard").then((m) => ({
        default: m.RunningTasksCard,
      })),
    ),
  },
  {
    id: "task-summary",
    order: 50,
    span: "full",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("./status/TaskSummaryCard").then((m) => ({
        default: m.TaskSummaryCard,
      })),
    ),
  },
  {
    id: "subscription",
    order: 60,
    span: "half",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./status/SubscriptionCard").then((m) => ({
        default: m.SubscriptionCard,
      })),
    ),
  },
  // B: admin (BA5 repository-status 20)
  {
    id: "repository-status",
    order: 20,
    span: "half",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./admin/RepositoryStatusCard").then((m) => ({
        default: m.RepositoryStatusCard,
      })),
    ),
  },
];
