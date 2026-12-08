import { lazy, type ComponentType, type LazyExoticComponent } from "react";
import type { PBS_FEATURES } from "@/features/backup/lib/pbs-version";
import type { PBSServerCan } from "./hooks/usePBSServerCan";

/** The groups of the server page's list, in the order they render. */
export const PBS_TAB_GROUPS = [
  "server",
  "configuration",
  "access",
  "administration",
  "history",
] as const;

export type PBSTabGroup = (typeof PBS_TAB_GROUPS)[number];

export interface PBSServerTab {
  /** The ?tab= value: kebab-case, unique, never renamed (links use it). */
  id: string;
  group: PBSTabGroup;
  /** Position in its group: 10, 20, 30… so an insert needs no renumbering. */
  order: number;
  /** An i18n key with its namespace, "pbs-access:tabs.users". */
  labelKey: string;
  /** Shown only when true. */
  can: (c: PBSServerCan) => boolean;
  /** Hidden on a server older than this floor; shown while the version is unknown (pbsOffers). */
  minVersion?: keyof typeof PBS_FEATURES;
  /** The tab: its own file, taking only the server's id. A tab with sub-tabs draws them itself. */
  component: LazyExoticComponent<ComponentType<{ pbsId: string }>>;
}

/**
 * The server page's tabs: block-shared, one entry per tab inside its area's
 * block. A group adds entries in its own block and a component file; nothing
 * else changes. Reserved ids and positions (PBS's own tree, NavigationTree.js):
 * the plan's tab table in p5/PLAN-B.md "Tab order".
 */
export const PBS_SERVER_TABS: readonly PBSServerTab[] = [
  // B: frame
  {
    id: "dashboard",
    group: "server",
    order: 10,
    labelKey: "pbs-server:tabs.dashboard",
    can: (c) => c.server("view", "backup") || c.server("view", "pbs"),
    component: lazy(() =>
      import("./DashboardTab").then((m) => ({ default: m.DashboardTab })),
    ),
  },
  {
    id: "tasks",
    group: "administration",
    order: 80,
    labelKey: "pbs-server:tabs.tasks",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("./TasksTab").then((m) => ({ default: m.TasksTab })),
    ),
  },
  {
    id: "history",
    group: "history",
    order: 10,
    labelKey: "pbs-server:tabs.history",
    // useCanViewHistory's rule for a server's History (backupHistories.pbsServer).
    can: (c) =>
      c.global("view", "audit") &&
      c.any("view", "task") &&
      c.global("view", "pbs") &&
      c.global("view", "backup"),
    component: lazy(() =>
      import("./HistoryTab").then((m) => ({ default: m.HistoryTab })),
    ),
  },
  // B: status (BS1 Server status, BS4 Subscription)
  {
    id: "status",
    group: "administration",
    order: 10,
    labelKey: "pbs-server:tabs.status",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./status/ServerStatusTab").then((m) => ({
        default: m.ServerStatusTab,
      })),
    ),
  },
  {
    id: "subscription",
    group: "configuration",
    order: 80,
    labelKey: "pbs-server:tabs.subscription",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./status/SubscriptionTab").then((m) => ({
        default: m.SubscriptionTab,
      })),
    ),
  },
  // B: admin (BA1 Services, BA3 Updates, BA5 Repositories, BA2 Syslog)
  {
    id: "services",
    group: "administration",
    order: 20,
    labelKey: "pbs-server:tabs.services",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./admin/ServicesTab").then((m) => ({ default: m.ServicesTab })),
    ),
  },
  {
    id: "updates",
    group: "administration",
    order: 30,
    labelKey: "pbs-server:tabs.updates",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./admin/UpdatesTab").then((m) => ({ default: m.UpdatesTab })),
    ),
  },
  {
    id: "repositories",
    group: "administration",
    order: 40,
    labelKey: "pbs-server:tabs.repositories",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./admin/RepositoriesTab").then((m) => ({
        default: m.RepositoriesTab,
      })),
    ),
  },
  {
    id: "syslog",
    group: "administration",
    order: 60,
    labelKey: "pbs-server:tabs.syslog",
    // manage, as the server's journal routes ask: PBS's journal can hold a secret.
    can: (c) => c.server("manage", "pbs"),
    component: lazy(() =>
      import("./admin/SyslogTab").then((m) => ({ default: m.SyslogTab })),
    ),
  },
  // A: Notifications (configuration 70), Update History (administration 50), Access Log (administration 70)
  {
    id: "notifications",
    group: "configuration",
    order: 70,
    labelKey: "proxmox-notifications:tab",
    can: (c) => c.server("view", "pbs"),
    minVersion: "NOTIFICATIONS",
    component: lazy(() =>
      import("./notifications/NotificationsTab").then((m) => ({
        default: m.NotificationsTab,
      })),
    ),
  },
  {
    id: "update-history",
    group: "administration",
    order: 50,
    labelKey: "apt-history:tab",
    can: (c) => c.server("view", "pbs"),
    minVersion: "APT_HISTORY",
    component: lazy(() =>
      import("./update-history/UpdateHistoryTab").then((m) => ({
        default: m.UpdateHistoryTab,
      })),
    ),
  },
  {
    id: "access-log",
    group: "administration",
    order: 70,
    labelKey: "access-log:tab",
    can: (c) => c.server("view", "pbs"),
    minVersion: "ACCESS_LOG",
    component: lazy(() =>
      import("./access-log/AccessLogTab").then((m) => ({
        default: m.AccessLogTab,
      })),
    ),
  },
  // C
  {
    id: "disks",
    group: "administration",
    order: 100,
    labelKey: "pbs-disks:tabs.storage",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./disks/PBSStorageDisksTab").then((m) => ({
        default: m.PBSStorageDisksTab,
      })),
    ),
  },
  // C: Notes (configuration/server 20, manage:pbs), Network/Time, Metric Server, Other, S3 Endpoints,
  //    Traffic Control, Certificates, Storage / Disks; the access group's entries (users, tfa,
  //    api-tokens, permissions, realms). There is no Shell tab: it is a header action (header-items.ts).
  {
    id: "certificates",
    group: "configuration",
    order: 60,
    labelKey: "pbs-certificates:tab.title",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./certificates/PBSCertificatesTab").then((m) => ({
        default: m.PBSCertificatesTab,
      })),
    ),
  },
  {
    id: "users",
    group: "access",
    order: 10,
    labelKey: "pbs-access:tabs.users",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./access/PBSUsersTab").then((m) => ({ default: m.PBSUsersTab })),
    ),
  },
  {
    id: "tfa",
    group: "access",
    order: 20,
    labelKey: "pbs-access:tabs.tfa",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./access/PBSTFATab").then((m) => ({ default: m.PBSTFATab })),
    ),
  },
  {
    id: "api-tokens",
    group: "access",
    order: 30,
    labelKey: "pbs-access:tabs.tokens",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./access/PBSTokensTab").then((m) => ({
        default: m.PBSTokensTab,
      })),
    ),
  },
  {
    id: "permissions",
    group: "access",
    order: 40,
    labelKey: "pbs-access:tabs.permissions",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./access/PBSPermissionsTab").then((m) => ({
        default: m.PBSPermissionsTab,
      })),
    ),
  },
  {
    id: "realms",
    group: "access",
    order: 50,
    labelKey: "pbs-access:tabs.realms",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./access/realms/PBSRealmsPanel").then((m) => ({
        default: m.PBSRealmsPanel,
      })),
    ),
  },
  {
    id: "notes",
    group: "server",
    order: 20,
    labelKey: "pbs-system:tabs.notes",
    // Notes may hold credentials, so reading them takes what changes them.
    can: (c) => c.server("manage", "pbs"),
    component: lazy(() =>
      import("./system/PBSNotesTab").then((m) => ({ default: m.PBSNotesTab })),
    ),
  },
  {
    id: "s3-endpoints",
    group: "configuration",
    order: 40,
    labelKey: "pbs-s3:title",
    can: (c) => c.server("view", "pbs"),
    minVersion: "S3_BACKEND",
    component: lazy(() =>
      import("./s3/PBSS3EndpointsTab").then((m) => ({
        default: m.PBSS3EndpointsTab,
      })),
    ),
  },
  {
    id: "network",
    group: "configuration",
    order: 10,
    labelKey: "pbs-system:tabs.networkTime",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./system/PBSNetworkTimeTab").then((m) => ({
        default: m.PBSNetworkTimeTab,
      })),
    ),
  },
  // CM: Metric Server (configuration 20), Traffic Control (configuration 55)
  {
    id: "metric-server",
    group: "configuration",
    order: 20,
    labelKey: "pbs-metrics:tabs.metricServer",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./metrics/PBSMetricServersTab").then((m) => ({
        default: m.PBSMetricServersTab,
      })),
    ),
  },
  {
    id: "traffic-control",
    group: "configuration",
    order: 55,
    labelKey: "pbs-metrics:tabs.trafficControl",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./metrics/PBSTrafficControlTab").then((m) => ({
        default: m.PBSTrafficControlTab,
      })),
    ),
  },
  {
    id: "options",
    group: "configuration",
    order: 30,
    labelKey: "pbs-system:tabs.other",
    can: (c) => c.server("view", "pbs"),
    component: lazy(() =>
      import("./system/PBSOtherTab").then((m) => ({ default: m.PBSOtherTab })),
    ),
  },
  // D
  {
    id: "remotes",
    group: "configuration",
    order: 35,
    labelKey: "pbs-remotes:tabs.remotes",
    can: (c) => c.server("view", "backup"),
    component: lazy(() =>
      import("./remotes/PBSRemotesTab").then((m) => ({
        default: m.PBSRemotesTab,
      })),
    ),
  },
  {
    id: "encryption-keys",
    group: "configuration",
    order: 65,
    labelKey: "pbs-encryption-keys:tabs.encryptionKeys",
    can: (c) => c.server("view", "pbs"),
    minVersion: "ENCRYPTION_KEYS",
    component: lazy(() =>
      import("./encryption-keys/PBSEncryptionKeysTab").then((m) => ({
        default: m.PBSEncryptionKeysTab,
      })),
    ),
  },
];
