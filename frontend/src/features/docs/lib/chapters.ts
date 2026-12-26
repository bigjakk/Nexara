/** The markdown files the Documentation page reads, by their name in docs/. */
export type DocId = "admin-guide" | "installation";

export interface ChapterDef {
  /** The chapter's segment in /docs/:chapter. Stable: help links name it. */
  id: string;
  title: string;
  doc: DocId;
  /**
   * The `##` sections it holds, by their GitHub anchor, in reading order; "all"
   * takes every section of its file in file order. Every `##` section of the
   * admin guide belongs to exactly one chapter (docs-guard.test.ts), so a new
   * section in docs/admin-guide.md needs a line here.
   */
  sections: readonly string[] | "all";
}

/**
 * How the Documentation page groups docs/admin-guide.md and
 * docs/installation.md. The files stay as they are, so GitHub renders them and
 * every link into them keeps working; this list only orders their sections.
 */
export const CHAPTERS: readonly ChapterDef[] = [
  {
    id: "getting-started",
    title: "Getting started",
    doc: "admin-guide",
    sections: ["dashboard", "your-account", "ui-tips", "mobile--pwa"],
  },
  {
    id: "clusters-and-nodes",
    title: "Clusters and nodes",
    doc: "admin-guide",
    sections: [
      "cluster-management",
      "infrastructure-health",
      "topology-map",
      "node-management",
      "node-options",
      "memory-modules",
      "metric-history-and-pressure",
      "pools-replication-and-cluster-options",
      "certificates-acme",
    ],
  },
  {
    id: "guests",
    title: "Guests",
    doc: "admin-guide",
    sections: [
      "guests",
      "consoles",
      "migration",
      "folders-and-favorites",
      "snapshots",
      "block-jobs",
      "device-passthrough",
      "vm-imports",
      "windows-guest-tools",
    ],
  },
  {
    id: "storage-and-network",
    title: "Storage and networking",
    doc: "admin-guide",
    sections: ["storage-management", "ceph", "networking"],
  },
  {
    id: "backup",
    title: "Backup",
    doc: "admin-guide",
    sections: [
      "backup-management",
      "proxmox-backup-server-administration",
      "veeam-backup--replication",
    ],
  },
  {
    id: "ha-and-automation",
    title: "High availability and automation",
    doc: "admin-guide",
    sections: [
      "high-availability",
      "drs-configuration",
      "rolling-updates",
      "scheduled-tasks",
    ],
  },
  {
    id: "monitoring",
    title: "Monitoring and reports",
    doc: "admin-guide",
    sections: [
      "alert-configuration",
      "power-ups-monitoring",
      "cve-scanning",
      "tasks--audit-log",
      "reports",
    ],
  },
  {
    id: "access",
    title: "Users and access",
    doc: "admin-guide",
    sections: [
      "user-management",
      "rbac-setup",
      "proxmox-access-control",
      "authentication-providers",
      "self-service-portal",
    ],
  },
  {
    id: "administration",
    title: "Administration",
    doc: "admin-guide",
    sections: [
      "branding--theming",
      "trusted-ca-certificates",
      "logs--support-bundle",
      "security--deployment-settings",
    ],
  },
  {
    id: "installation",
    title: "Installation and configuration",
    doc: "installation",
    sections: "all",
  },
];

/** The admin guide's own contents list: the page's navigation replaces it. */
export const SKIPPED_SECTIONS: ReadonlySet<string> = new Set([
  "table-of-contents",
]);
