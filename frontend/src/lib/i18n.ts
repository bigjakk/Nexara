import i18n from "i18next";
import { initReactI18next } from "react-i18next";

// Import English translations
import commonEN from "@/locales/en/common.json";
import navigationEN from "@/locales/en/navigation.json";
import docsEN from "@/locales/en/docs.json";
import authEN from "@/locales/en/auth.json";
import dashboardEN from "@/locales/en/dashboard.json";
import settingsEN from "@/locales/en/settings.json";
import adminEN from "@/locales/en/admin.json";
import accessEN from "@/locales/en/access.json";
import clustersEN from "@/locales/en/clusters.json";
import inventoryEN from "@/locales/en/inventory.json";
import vmsEN from "@/locales/en/vms.json";
import storageEN from "@/locales/en/storage.json";
import backupEN from "@/locales/en/backup.json";
import alertsEN from "@/locales/en/alerts.json";
import securityEN from "@/locales/en/security.json";
import topologyEN from "@/locales/en/topology.json";
import consoleEN from "@/locales/en/console.json";
import reportsEN from "@/locales/en/reports.json";
import auditEN from "@/locales/en/audit.json";
import cephEN from "@/locales/en/ceph.json";
import networksEN from "@/locales/en/networks.json";
import snapshotsEN from "@/locales/en/snapshots.json";
import powerEN from "@/locales/en/power.json";
import eventsEN from "@/locales/en/events.json";
import mappingsEN from "@/locales/en/mappings.json";
import haEN from "@/locales/en/ha.json";
import guestToolsEN from "@/locales/en/guest-tools.json";
// The timeline every History shares keeps its strings in history; each kind
// its own in history-<kind> (features/history/types/history.ts says how).
import historyEN from "@/locales/en/history.json";
import historyGuestEN from "@/locales/en/history-guest.json";
import historyFolderEN from "@/locales/en/history-folder.json";
import historyClusterEN from "@/locales/en/history-cluster.json";
import historyNodeEN from "@/locales/en/history-node.json";
import { historyClusterObjectsEN } from "@/locales/history-cluster-objects";
import historyStorageEN from "@/locales/en/history-storage.json";
import historyPbsEN from "@/locales/en/history-pbs.json";
import historyVeeamServerEN from "@/locales/en/history-veeam-server.json";
import historyVeeamJobEN from "@/locales/en/history-veeam-job.json";
import historyVeeamSessionEN from "@/locales/en/history-veeam-session.json";
import historyBackupJobEN from "@/locales/en/history-backup-job.json";
import historyUpsDeviceEN from "@/locales/en/history-ups-device.json";
import accessLogEN from "@/locales/en/access-log.json";
import aptHistoryEN from "@/locales/en/apt-history.json";
import proxmoxNotificationsEN from "@/locales/en/proxmox-notifications.json";
import pbsServerEN from "@/locales/en/pbs-server.json";
import pbsAccessEN from "@/locales/en/pbs-access.json";
import pbsSystemEN from "@/locales/en/pbs-system.json";
import pbsCertificatesEN from "@/locales/en/pbs-certificates.json";
import pbsDisksEN from "@/locales/en/pbs-disks.json";
import pbsMetricsEN from "@/locales/en/pbs-metrics.json";
import pbsS3EN from "@/locales/en/pbs-s3.json";
import pbsRemotesEN from "@/locales/en/pbs-remotes.json";
import pbsEncryptionKeysEN from "@/locales/en/pbs-encryption-keys.json";
import portalAdminEN from "@/locales/en/portal-admin.json";
import portalSetupEN from "@/locales/en/portal-setup.json";
import portalEN from "@/locales/en/portal.json";

export const defaultNS = "common";

export const resources = {
  en: {
    common: commonEN,
    navigation: navigationEN,
    docs: docsEN,
    auth: authEN,
    dashboard: dashboardEN,
    settings: settingsEN,
    admin: adminEN,
    access: accessEN,
    clusters: clustersEN,
    inventory: inventoryEN,
    vms: vmsEN,
    storage: storageEN,
    backup: backupEN,
    alerts: alertsEN,
    security: securityEN,
    topology: topologyEN,
    console: consoleEN,
    reports: reportsEN,
    audit: auditEN,
    ceph: cephEN,
    networks: networksEN,
    snapshots: snapshotsEN,
    power: powerEN,
    events: eventsEN,
    mappings: mappingsEN,
    ha: haEN,
    "guest-tools": guestToolsEN,
    history: historyEN,
    "history-guest": historyGuestEN,
    "history-folder": historyFolderEN,
    "history-cluster": historyClusterEN,
    "history-node": historyNodeEN,
    ...historyClusterObjectsEN,
    "history-storage": historyStorageEN,
    "history-pbs": historyPbsEN,
    "history-veeam-server": historyVeeamServerEN,
    "history-veeam-job": historyVeeamJobEN,
    "history-veeam-session": historyVeeamSessionEN,
    "history-backup-job": historyBackupJobEN,
    "history-ups-device": historyUpsDeviceEN,
    "access-log": accessLogEN,
    "apt-history": aptHistoryEN,
    "proxmox-notifications": proxmoxNotificationsEN,
    "pbs-server": pbsServerEN,
    "pbs-access": pbsAccessEN,
    "pbs-system": pbsSystemEN,
    "pbs-certificates": pbsCertificatesEN,
    "pbs-disks": pbsDisksEN,
    "pbs-metrics": pbsMetricsEN,
    "pbs-s3": pbsS3EN,
    "pbs-remotes": pbsRemotesEN,
    "pbs-encryption-keys": pbsEncryptionKeysEN,
    "portal-admin": portalAdminEN,
    "portal-setup": portalSetupEN,
    portal: portalEN,
  },
} as const;

export const supportedLanguages = [
  { code: "en", name: "English", nativeName: "English" },
] as const;

/**
 * The language this browser chose, if any. Outside a browser (the node test
 * project imports this too) there may be no localStorage, or, from Node 25, one
 * that throws until it is given a file.
 */
function savedLanguage(): string | null {
  try {
    return localStorage.getItem("nexara-language");
  } catch {
    return null;
  }
}

void i18n.use(initReactI18next).init({
  resources,
  lng: savedLanguage() ?? "en",
  fallbackLng: "en",
  defaultNS,
  ns: Object.keys(resources.en),
  // A blank string is meant: Ceph's monitor card says nothing for a state it
  // does not know. i18next 27 would show the key instead.
  returnEmptyString: true,
  interpolation: {
    escapeValue: false, // React already escapes
  },
});

export default i18n;
