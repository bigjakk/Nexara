export interface PBSDatastoreConfig {
  name: string;
  path?: string;
  comment?: string;
  "gc-schedule"?: string;
  "prune-schedule"?: string;
  "keep-last"?: number;
  "keep-hourly"?: number;
  "keep-daily"?: number;
  "keep-weekly"?: number;
  "keep-monthly"?: number;
  "keep-yearly"?: number;
  "notify-user"?: string;
  notify?: string;
  "verify-new"?: boolean;
  "maintenance-mode"?: string;
  /** PBS 3.x replacement for the notify/notify-user pair above. */
  "notification-mode"?: string;
}
