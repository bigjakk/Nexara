/**
 * Where each page's "?" opens the Documentation page: a chapter and the GitHub
 * anchor of a heading in it. A page names a topic, never a URL, as Proxmox VE's
 * onlineHelp ids and GitLab's help_page_path do, so a heading can be renamed
 * in one place. docs-guard.test.ts fails when an anchor is gone or moved to
 * another chapter. Kept apart from the guide itself, so a page header loads no
 * markdown.
 */
export const HELP_TOPICS = {
  dashboard: { chapter: "getting-started", anchor: "dashboard" },
  account: { chapter: "getting-started", anchor: "your-account" },
  apiKeys: { chapter: "getting-started", anchor: "api-keys" },
  appearance: { chapter: "administration", anchor: "appearance" },
  branding: { chapter: "administration", anchor: "custom-branding" },
  trustedCAs: {
    chapter: "administration",
    anchor: "trusted-ca-certificates",
  },
  logs: { chapter: "administration", anchor: "logs--support-bundle" },
  clusters: { chapter: "clusters-and-nodes", anchor: "cluster-management" },
  topology: { chapter: "clusters-and-nodes", anchor: "topology-map" },
  inventory: { chapter: "guests", anchor: "guests" },
  console: { chapter: "guests", anchor: "consoles" },
  migrations: { chapter: "guests", anchor: "migration" },
  snapshots: { chapter: "guests", anchor: "snapshots" },
  imports: { chapter: "guests", anchor: "vm-imports" },
  storage: { chapter: "storage-and-network", anchor: "storage-management" },
  backup: { chapter: "backup", anchor: "backup-management" },
  pbsServer: {
    chapter: "backup",
    anchor: "proxmox-backup-server-administration",
  },
  pbsTokenPrivileges: {
    chapter: "backup",
    anchor: "what-nexaras-token-needs",
  },
  alerts: { chapter: "monitoring", anchor: "alert-configuration" },
  power: { chapter: "monitoring", anchor: "power-ups-monitoring" },
  security: { chapter: "monitoring", anchor: "cve-scanning" },
  events: { chapter: "monitoring", anchor: "tasks--audit-log" },
  reports: { chapter: "monitoring", anchor: "reports" },
  users: { chapter: "access", anchor: "user-management" },
  roles: { chapter: "access", anchor: "rbac-setup" },
  authProviders: { chapter: "access", anchor: "authentication-providers" },
  portalAdmin: { chapter: "access", anchor: "turning-it-on" },
  portalBackups: { chapter: "access", anchor: "backups-and-restores" },
} as const satisfies Record<string, { chapter: string; anchor: string }>;

export type HelpTopic = keyof typeof HELP_TOPICS;

/** The in-app path a topic's "?" opens. */
export function helpTopicPath(topic: HelpTopic): string {
  const { chapter, anchor } = HELP_TOPICS[topic];
  return `/docs/${chapter}#${anchor}`;
}
