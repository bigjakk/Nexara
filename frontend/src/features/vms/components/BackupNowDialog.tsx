import { usePermissions } from "@/hooks/usePermissions";
import { useState, useMemo, useEffect } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  useBackupDefaults,
  useTriggerBackup,
} from "@/features/backup/api/backup-queries";
import {
  backupJobOptionSupport,
  escapeNotesTemplate,
  notesTemplateVariables,
  notifyModeOf,
  unescapeNotesTemplate,
  type ChangeDetection,
  type NotifyMode,
} from "@/features/backup/lib/backup-job-options";
import { RETENTION_KEYS } from "@/features/backup/lib/prune-summary";
import type {
  BackupDefaults,
  TriggerBackupRequest,
} from "@/features/backup/types/backup";
import {
  useClusterNodes,
  useClusterStorage,
} from "@/features/clusters/api/cluster-queries";
import { parsePropString } from "@/features/clusters/lib/prop-string";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { nodePVEVersion } from "@/lib/pve-version";
import { filterStorageByContent } from "../lib/storage-filter";
import { TaskProgressBanner } from "./TaskProgressBanner";
import { Loader2 } from "lucide-react";

/** vzdump's API cap on the notes, counted once line breaks are escaped. */
const NOTES_MAX_ESCAPED = 1024;

const SELECT =
  "w-full rounded-md border bg-background px-3 py-2 text-sm disabled:opacity-60";

/**
 * A vzdump backup of one guest to any storage that holds backups, PBS or not,
 * with Proxmox's own Back up now options (window/Backup.js). Opened from the
 * guest's Backups tab, above the providers' panels, because it writes to
 * whichever the operator picks.
 */
interface BackupNowDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  nodeName: string;
  vmid: number;
  kind: "vm" | "ct";
}

export function BackupNowDialog({
  open,
  onOpenChange,
  clusterId,
  nodeName,
  vmid,
  kind,
}: BackupNowDialogProps) {
  const { t } = useTranslation("backup");
  const [storage, setStorage] = useState("");
  const [compress, setCompress] = useState("zstd");
  const { hasPermission } = usePermissions();
  const [prune, setPrune] = useState(false);
  const [isProtected, setIsProtected] = useState(false);
  const [changeDetection, setChangeDetection] = useState<ChangeDetection>("");
  // Until the user sets one, these follow the node's vzdump defaults.
  const [modeChoice, setModeChoice] = useState<string | null>(null);
  const [notifyChoice, setNotifyChoice] = useState<NotifyMode | null>(null);
  const [mailtoChoice, setMailtoChoice] = useState<string | null>(null);
  const [notesChoice, setNotesChoice] = useState<string | null>(null);
  const [seed, setSeed] = useState<BackupDefaults | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [backupUpid, setBackupUpid] = useState<string | null>(null);

  const readCluster = open ? clusterId : "";
  const storageQuery = useClusterStorage(readCluster);
  const nodesQuery = useClusterNodes(readCluster);
  const node = nodesQuery.data?.find((n) => n.name === nodeName);

  // The node's own backup storages; PBS first (recommended), then the others.
  const backupStorage = useMemo(
    () =>
      filterStorageByContent(
        storageQuery.data,
        "backup",
        nodesQuery.data,
        nodeName,
      ).sort((a, b) => Number(b.type === "pbs") - Number(a.type === "pbs")),
    [storageQuery.data, nodesQuery.data, nodeName],
  );
  const selected =
    backupStorage.find((s) => s.storage === storage) ?? backupStorage[0];
  const effectiveStorage = selected?.storage ?? "";
  const isPBS = selected?.type === "pbs";

  // Read for each storage picked, as Proxmox's window does. Its retention is
  // the storage's; the rest is the node's vzdump.conf, taken from the first answer.
  const defaultsQuery = useBackupDefaults(
    readCluster,
    nodeName,
    effectiveStorage,
  );
  useEffect(() => {
    if (seed === null && defaultsQuery.data) setSeed(defaultsQuery.data);
  }, [seed, defaultsQuery.data]);
  const seedNotify = seed ? notifyModeOf(seed) : "notification-system";
  const mode = modeChoice ?? seed?.mode ?? "snapshot";
  const notify = notifyChoice ?? seedNotify;
  const mailto = mailtoChoice ?? seed?.mailto ?? "";
  const seedNotes = seed?.["notes-template"];
  const notes =
    notesChoice ??
    (seedNotes ? unescapeNotesTemplate(seedNotes) : "{{guestname}}");

  const support = backupJobOptionSupport(
    nodePVEVersion(node?.pve_version ?? ""),
    undefined,
    node ? [node.pve_version] : [],
  );
  const offerNone = support.notifyNone || seedNotify === "none";
  // Before Proxmox VE 8.1 recipients were the only setting.
  const showMail = notify === "legacy-sendmail" || !support.notificationMode;
  const showChangeDetection = kind === "ct" && isPBS && support.changeDetection;

  // Prune is offered only for a storage that keeps some backups and not all.
  const storedRetention = defaultsQuery.data?.["prune-backups"];
  const retention = parsePropString(storedRetention);
  // Pruning older backups needs delete:backup, which Back up now's Prune does.
  const canPrune = hasPermission("delete", "backup");
  const pruneOffered =
    canPrune && storedRetention !== undefined && retention["keep-all"] !== "1";
  const keepCounts = RETENTION_KEYS.flatMap(([key, word]) =>
    retention[key] ? [`${word} ${retention[key]}`] : [],
  ).join(", ");

  const escapedNotes = escapeNotesTemplate(notes);
  const notesTooLong = escapedNotes.length > NOTES_MAX_ESCAPED;

  const triggerBackup = useTriggerBackup();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it was closed is toasted instead.
  const settle = useSaveOutcome(open);

  const handleBackup = () => {
    if (!effectiveStorage || !nodeName || notesTooLong) return;
    setError(null);
    const body: TriggerBackupRequest = {
      vmid: String(vmid),
      node: nodeName,
      storage: effectiveStorage,
      mode,
      // Always sent: omitted, vzdump prunes by the storage's retention policy.
      remove: prune && pruneOffered,
      // A PBS storage compresses with zstd itself.
      ...(isPBS ? {} : { compress }),
      ...(isProtected ? { protected: true } : {}),
      ...(support.notificationMode ? { "notification-mode": notify } : {}),
      ...(showMail && mailto.trim() !== "" ? { mailto: mailto.trim() } : {}),
      ...(notes !== "" ? { "notes-template": escapedNotes } : {}),
      ...(showChangeDetection && changeDetection !== ""
        ? { "pbs-change-detection-mode": changeDetection }
        : {}),
    };
    settle(triggerBackup.mutateAsync({ clusterId, body }), {
      action: t("guestBackupNowAction", {
        vmid: String(vmid),
        storage: effectiveStorage,
      }),
      onSuccess: (data) => {
        setError(null);
        setBackupUpid(data.upid);
      },
      onError: (err) => {
        setError(describeError(err) || "Backup failed");
      },
    });
  };

  const handleClose = (v: boolean) => {
    onOpenChange(v);
    if (!v) {
      setError(null);
      setBackupUpid(null);
      setStorage("");
      setPrune(false);
      setIsProtected(false);
      setChangeDetection("");
      setModeChoice(null);
      setNotifyChoice(null);
      setMailtoChoice(null);
      setNotesChoice(null);
      setSeed(null);
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Back up now</DialogTitle>
          <DialogDescription>
            Start a vzdump backup of {kind.toUpperCase()} {String(vmid)} on{" "}
            {nodeName}.
          </DialogDescription>
        </DialogHeader>

        {backupUpid ? (
          <>
            <div className="py-2">
              <TaskProgressBanner
                clusterId={clusterId}
                upid={backupUpid}
                description={`Backing up ${kind}/${String(vmid)}`}
              />
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  handleClose(false);
                }}
              >
                Close
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <div className="max-h-[65vh] space-y-4 overflow-y-auto py-2">
              <div className="space-y-2">
                <Label htmlFor="backup-now-storage">Storage</Label>
                <select
                  id="backup-now-storage"
                  className={SELECT}
                  value={effectiveStorage}
                  onChange={(e) => {
                    setStorage(e.target.value);
                    setPrune(false);
                  }}
                >
                  {backupStorage.length === 0 && (
                    <option value="">No backup storage available</option>
                  )}
                  {backupStorage.map((s) => (
                    <option key={s.storage} value={s.storage}>
                      {s.storage} ({s.type})
                      {s.type === "pbs" ? " - Recommended" : ""}
                    </option>
                  ))}
                </select>
                {backupStorage.some((s) => s.type === "pbs") &&
                  effectiveStorage && (
                    <p className="text-xs text-muted-foreground">
                      {isPBS
                        ? "PBS storage provides deduplication and incremental backups."
                        : "A PBS storage is available. Consider using it for deduplication and incremental backups."}
                    </p>
                  )}
                {defaultsQuery.isError && (
                  <p className="text-xs text-muted-foreground">
                    {t("guestBackupNowDefaultsUnread", {
                      error: describeError(defaultsQuery.error),
                    })}
                  </p>
                )}
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-2">
                  <Label htmlFor="backup-now-mode">Mode</Label>
                  <select
                    id="backup-now-mode"
                    className={SELECT}
                    value={mode}
                    onChange={(e) => {
                      setModeChoice(e.target.value);
                    }}
                  >
                    <option value="snapshot">Snapshot</option>
                    <option value="suspend">Suspend</option>
                    <option value="stop">Stop</option>
                  </select>
                </div>

                <div className="space-y-2">
                  <Label htmlFor="backup-now-compress">Compression</Label>
                  <select
                    id="backup-now-compress"
                    className={SELECT}
                    value={isPBS ? "zstd" : compress}
                    disabled={isPBS}
                    onChange={(e) => {
                      setCompress(e.target.value);
                    }}
                  >
                    <option value="zstd">ZSTD (recommended)</option>
                    <option value="lzo">LZO</option>
                    <option value="gzip">GZIP</option>
                    <option value="0">None</option>
                  </select>
                </div>
              </div>

              <div className="space-y-1">
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={isProtected}
                    onChange={(e) => {
                      setIsProtected(e.target.checked);
                    }}
                    className="rounded"
                  />
                  {t("guestBackupNowProtected")}
                </label>
                <p className="text-xs text-muted-foreground">
                  {t("guestBackupNowProtectedHint")}
                </p>
              </div>

              {support.notificationMode && (
                <div className="space-y-2">
                  <Label htmlFor="backup-now-notify">
                    {t("guestBackupNowNotification")}
                  </Label>
                  <select
                    id="backup-now-notify"
                    className={SELECT}
                    value={notify}
                    onChange={(e) => {
                      setNotifyChoice(e.target.value as NotifyMode);
                    }}
                  >
                    <option value="notification-system">
                      {t("guestBackupNowNotifySystem")}
                    </option>
                    <option value="legacy-sendmail">
                      {t("guestBackupNowNotifySendmail")}
                    </option>
                    {offerNone && (
                      <option value="none">{t("common:none")}</option>
                    )}
                  </select>
                </div>
              )}
              {showMail && (
                <div className="space-y-2">
                  <Label htmlFor="backup-now-mailto">
                    {t("guestBackupNowRecipients")}
                  </Label>
                  <Input
                    id="backup-now-mailto"
                    value={mailto}
                    maxLength={512}
                    onChange={(e) => {
                      setMailtoChoice(e.target.value);
                    }}
                    placeholder="admin@example.com"
                  />
                </div>
              )}

              {showChangeDetection && (
                <div className="space-y-2">
                  <Label htmlFor="backup-now-detection">
                    {t("guestBackupNowChangeDetection")}
                  </Label>
                  <select
                    id="backup-now-detection"
                    className={SELECT}
                    value={changeDetection}
                    onChange={(e) => {
                      setChangeDetection(e.target.value as ChangeDetection);
                    }}
                  >
                    <option value="">{t("guestBackupNowDetectDefault")}</option>
                    <option value="data">Data</option>
                    <option value="metadata">Metadata</option>
                  </select>
                </div>
              )}

              <div className="space-y-1">
                <Label htmlFor="backup-now-notes">
                  {t("guestBackupNowNotes")}
                </Label>
                <textarea
                  id="backup-now-notes"
                  rows={2}
                  className="w-full rounded-md border bg-background px-3 py-2 text-sm"
                  value={notes}
                  onChange={(e) => {
                    setNotesChoice(e.target.value);
                  }}
                />
                <p
                  className={
                    notesTooLong
                      ? "text-xs text-destructive"
                      : "text-xs text-muted-foreground"
                  }
                >
                  {notesTooLong
                    ? t("guestBackupNowNotesTooLong", {
                        max: NOTES_MAX_ESCAPED,
                      })
                    : t("guestBackupNowNotesHint", {
                        variables: notesTemplateVariables(support)
                          .map((v) => `{{${v}}}`)
                          .join(", "),
                      })}
                </p>
              </div>

              {pruneOffered && (
                <div className="space-y-1">
                  <label className="flex items-center gap-2 text-sm">
                    <input
                      type="checkbox"
                      checked={prune}
                      onChange={(e) => {
                        setPrune(e.target.checked);
                      }}
                      className="rounded"
                    />
                    {t("guestBackupNowPrune")}
                  </label>
                  <p className="text-xs text-muted-foreground">
                    {keepCounts && (
                      <>
                        {t("guestBackupNowRetention", {
                          counts: keepCounts,
                        })}{" "}
                      </>
                    )}
                    {t("guestBackupNowPruneHint")}
                  </p>
                </div>
              )}

              {error && <p className="text-sm text-destructive">{error}</p>}
            </div>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  handleClose(false);
                }}
              >
                Cancel
              </Button>
              <Button
                onClick={handleBackup}
                disabled={
                  triggerBackup.isPending ||
                  !effectiveStorage ||
                  !nodeName ||
                  notesTooLong ||
                  defaultsQuery.isLoading
                }
              >
                {triggerBackup.isPending ? (
                  <>
                    <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                    Starting...
                  </>
                ) : (
                  "Start backup"
                )}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
