import { useState } from "react";
import { Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { CheckField } from "@/components/page/Field";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { Button } from "@/components/ui/button";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { useRemovePBSDatastore } from "../api/pbs-datastore-admin-queries";

/**
 * PBS's Remove Datastore (www/datastore/OptionView.js): a window that asks the
 * datastore's name, with "Destroy all data" and "Keep configured jobs and
 * permissions". Destroying data takes delete:backup beyond delete:pbs, so that
 * box is off without it. The removal is a task, handed to onStarted: its window
 * belongs to the page, not to this datastore's panel, which goes with it.
 */
export function RemoveDatastoreDialog({
  pbsId,
  store,
  s3,
  onStarted,
}: {
  pbsId: string;
  store: string;
  /** An S3 datastore: the data is the bucket's objects and the local cache. */
  s3: boolean;
  onStarted: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const can = usePBSServerCan(pbsId);
  const remove = useRemovePBSDatastore(pbsId);
  const [open, setOpen] = useState(false);
  const [destroyData, setDestroyData] = useState(false);
  const [keepJobConfigs, setKeepJobConfigs] = useState(false);
  const canDestroy = can.server("delete", "backup");
  // PBS removes every job and permission of the store whatever Nexara can see.
  const canCleanup = canDestroy && can.server("manage", "access");
  const kind = s3 ? "s3" : "local";

  const close = () => {
    setOpen(false);
    setDestroyData(false);
    setKeepJobConfigs(false);
  };
  if (!can.server("delete", "pbs")) return null;
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="gap-1.5"
        onClick={() => {
          setOpen(true);
        }}
      >
        <Trash2 className="h-3.5 w-3.5" />
        {t("datastore.remove.button")}
      </Button>
      <TypeToConfirmDialog
        target={open ? store : null}
        onClose={close}
        name={(s) => s}
        title={(s) => t("datastore.remove.title", { store: s })}
        description={() =>
          destroyData
            ? t(`datastore.remove.destroyNote.${kind}`)
            : t("datastore.remove.keepNote")
        }
        details={() => (
          <div className="space-y-3">
            <CheckField
              id={`remove-${store}-destroy`}
              label={t(`datastore.remove.destroy.${kind}`)}
              hint={canDestroy ? undefined : t("datastore.remove.needsDelete")}
              checked={destroyData}
              disabled={!canDestroy}
              onCheckedChange={setDestroyData}
            />
            <CheckField
              id={`remove-${store}-keep`}
              label={t("datastore.remove.keepJobs")}
              checked={keepJobConfigs}
              onCheckedChange={setKeepJobConfigs}
            />
            {!keepJobConfigs && !canCleanup && (
              <p className="text-sm text-destructive">
                {t("datastore.remove.needsAccess")}
              </p>
            )}
          </div>
        )}
        confirmLabel={t("datastore.remove.confirm")}
        onConfirm={(s) => {
          remove.mutate(
            {
              store: s,
              destroyData: destroyData && canDestroy,
              keepJobConfigs,
            },
            {
              onSuccess: (started) => {
                onStarted(started.upid, t("datastore.remove.task", { store }));
              },
            },
          );
        }}
      />
    </>
  );
}
