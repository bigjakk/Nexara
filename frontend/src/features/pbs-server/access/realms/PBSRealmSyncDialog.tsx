import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { CheckField, Field } from "@/components/page/Field";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { usePBSServerCan } from "../../hooks/usePBSServerCan";
import {
  useInvalidateRealms,
  usePBSDirectoryRealm,
  useSyncPBSRealm,
  type PBSDirectoryKind,
} from "./api/pbs-realm-queries";
import {
  REMOVE_VANISHED,
  joinRemoveVanished,
  syncDefaults,
} from "./lib/realm-forms";
import { selectClass } from "@/components/realms/RealmShell";

/**
 * PBS's Realm Sync (widget-toolkit window/SyncWindow.js): Enable new and Remove
 * Vanished Options, from the realm's own defaults; Preview runs a dry run, Sync
 * the sync, each as a task shown in PBS's task dialog. A sync that removes
 * anything asks first and needs delete:pbs.
 */
export function PBSRealmSyncDialog({
  pbsId,
  kind,
  realm,
  onClose,
}: {
  pbsId: string;
  kind: PBSDirectoryKind;
  realm: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const read = usePBSDirectoryRealm(pbsId, kind, realm, {
    fresh: true,
  });
  // The confirm and the gate read the defaults PBS holds now, never a cached copy.
  const readFresh =
    read.isSuccess && read.isFetchedAfterMount && !read.isFetching;
  const sync = useSyncPBSRealm(pbsId, kind, realm);
  const refresh = useInvalidateRealms(pbsId);
  const settle = useSaveOutcome();
  const [edited, setEdited] = useState<{
    enableNew: boolean;
    removeVanished: Set<string>;
  } | null>(null);
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [task, setTask] = useState<{ upid: string; preview: boolean } | null>(
    null,
  );

  // The realm's own defaults, until the operator changes a box.
  const defaults = syncDefaults(read.data?.["sync-defaults-options"]);
  const enableNew = edited?.enableNew ?? defaults.enableNew !== "false";
  const removeVanished = edited?.removeVanished ?? defaults.removeVanished;
  // PBS applies the realm's own defaults when none is named, and cannot be sent
  // "none": what removes is the ticked boxes, or else those defaults.
  const effective =
    removeVanished.size > 0 ? removeVanished : defaults.removeVanished;
  const removes = effective.size > 0;
  const fromDefaults = removeVanished.size === 0 && removes;
  const mayRemove = can.server("delete", "pbs");

  const run = (preview: boolean) => {
    if (!readFresh) return;
    setError("");
    const vanished = joinRemoveVanished(removeVanished);
    settle(
      sync.mutateAsync({
        "dry-run": preview,
        "enable-new": enableNew,
        ...(vanished !== "" ? { "remove-vanished": vanished } : {}),
      }),
      {
        action: t("realms.syncing", { realm }),
        onSuccess: (res) => {
          setTask({ upid: res.upid, preview });
        },
        onError: (err) => {
          setError(describeError(err) || t("realms.syncFailed"));
        },
      },
    );
  };

  return (
    <>
      <Dialog
        open={task === null}
        onOpenChange={(open) => {
          if (!open) onClose();
        }}
      >
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>{t("realms.syncTitle", { realm })}</DialogTitle>
            <DialogDescription>{t("realms.syncBody")}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <Field
              label={t("realms.enableNewShort")}
              htmlFor="pbs-sync-enable-new"
            >
              <select
                id="pbs-sync-enable-new"
                className={selectClass}
                value={enableNew ? "true" : "false"}
                onChange={(e) => {
                  setEdited({
                    enableNew: e.target.value === "true",
                    removeVanished,
                  });
                }}
              >
                <option value="true">{t("common:yes")}</option>
                <option value="false">{t("common:no")}</option>
              </select>
            </Field>
            <div className="space-y-2">
              <p className="text-sm font-medium">
                {t("realms.removeVanished")}
              </p>
              {REMOVE_VANISHED.map((option) => (
                <CheckField
                  key={option}
                  id={`pbs-sync-vanished-${option}`}
                  label={t(`realms.syncVanished.${option}`)}
                  checked={removeVanished.has(option)}
                  onCheckedChange={(checked) => {
                    const next = new Set(removeVanished);
                    if (checked) next.add(option);
                    else next.delete(option);
                    setEdited({ enableNew, removeVanished: next });
                  }}
                />
              ))}
            </div>
            {fromDefaults && (
              <p className="text-sm text-amber-600 dark:text-amber-500">
                {t("realms.syncAppliesDefaults")}
              </p>
            )}
            {removes && !mayRemove && (
              <p className="text-sm text-amber-600 dark:text-amber-500">
                {t("realms.syncNeedsDelete")}
              </p>
            )}
            {read.data?.["sync-defaults-options"] === undefined &&
              read.isSuccess && (
                <p className="text-sm text-muted-foreground">
                  {t("realms.syncDefaultsHint")}
                </p>
              )}
          </div>
          {error !== "" && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              {t("common:cancel")}
            </Button>
            <Button
              variant="outline"
              disabled={sync.isPending || !readFresh}
              onClick={() => {
                run(true);
              }}
            >
              {t("realms.preview")}
            </Button>
            <Button
              disabled={sync.isPending || !readFresh || (removes && !mayRemove)}
              onClick={() => {
                if (removes) setConfirming(true);
                else run(false);
              }}
            >
              {t("realms.sync")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <ConfirmDeleteDialog
        target={confirming ? realm : null}
        onClose={() => {
          setConfirming(false);
        }}
        title={() => t("realms.syncRemoveTitle", { realm })}
        description={() =>
          t("realms.syncRemoveBody", {
            what: joinRemoveVanished(effective),
          })
        }
        confirmLabel={t("realms.sync")}
        onConfirm={() => {
          run(false);
        }}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={
          task?.preview === true
            ? t("realms.previewTask", { realm })
            : t("realms.syncTask", { realm })
        }
        canStop={can.server("manage", "backup")}
        onClose={() => {
          const preview = task?.preview === true;
          setTask(null);
          if (!preview) {
            void refresh();
            onClose();
          }
        }}
      />
    </>
  );
}
