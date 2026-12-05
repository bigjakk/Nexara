import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { CheckField } from "@/components/page/Field";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { Button } from "@/components/ui/button";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import {
  refreshAfterDatastoreTask,
  useRemovePBSDatastore,
} from "../api/pbs-datastore-admin-queries";
import { PBSTaskDialog } from "./PBSTaskDialog";

/**
 * PBS's Remove Datastore (www/datastore/OptionView.js): a window that asks the
 * datastore's name, with "Destroy all data" and "Keep configured jobs and
 * permissions". Destroying data takes delete:backup beyond delete:pbs, so that
 * box is off without it. The removal is a task, shown when it starts; the
 * server's lists are read again when it is closed. This component keeps the
 * mutation, so the task shows whatever became of the dialog.
 */
export function RemoveDatastoreDialog({
  pbsId,
  store,
  s3,
}: {
  pbsId: string;
  store: string;
  /** An S3 datastore: the data is the bucket's objects and the local cache. */
  s3: boolean;
}) {
  const { t } = useTranslation("backup");
  const queryClient = useQueryClient();
  const can = usePBSServerCan(pbsId);
  const remove = useRemovePBSDatastore(pbsId);
  const [open, setOpen] = useState(false);
  const [task, setTask] = useState<string | null>(null);
  const [destroyData, setDestroyData] = useState(false);
  const [keepJobConfigs, setKeepJobConfigs] = useState(false);
  const canDestroy = can.server("delete", "backup");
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
                setTask(started.upid);
              },
            },
          );
        }}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task}
        title={t("datastore.remove.task", { store })}
        canStop={can.server("manage", "backup")}
        onClose={() => {
          setTask(null);
          refreshAfterDatastoreTask(queryClient, pbsId);
        }}
      />
    </>
  );
}
