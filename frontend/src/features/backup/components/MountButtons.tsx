import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { HardDriveDownload, HardDriveUpload } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import { refreshAfterDatastoreTask } from "../api/pbs-datastore-admin-queries";
import { usePBSDatastoreDevice } from "../api/pbs-datastore-mount-queries";
import { parseMaintenance } from "../lib/datastore-options";
import type { PBSDatastoreConfig } from "../types/pbs-datastore";

/**
 * Mount and Unmount of a removable datastore, as PBS's Summary offers them
 * (www/datastore/Summary.js): only with a backing-device, Mount while the
 * device is not mounted and Unmount while it is, neither while PBS is already
 * unmounting. Each is a task, handed to onTask: its window belongs to the page.
 * Unmount asks first, since backups and syncs to the datastore fail meanwhile.
 */
export function MountButtons({
  pbsId,
  store,
  config,
  mountStatus,
  onTask,
}: {
  pbsId: string;
  store: string;
  config: PBSDatastoreConfig | undefined;
  mountStatus: string | undefined;
  onTask: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const queryClient = useQueryClient();
  const mount = usePBSDatastoreDevice(pbsId, "mount");
  const unmount = usePBSDatastoreDevice(pbsId, "unmount");
  const [asking, setAsking] = useState<string | null>(null);
  if (config?.["backing-device"] === undefined) return null;
  const unmounting =
    parseMaintenance(config["maintenance-mode"])?.type === "unmount";
  if (unmounting) return null;
  const started = (title: string) => ({
    onSuccess: (task: { upid: string }) => {
      onTask(task.upid, title);
      refreshAfterDatastoreTask(queryClient, pbsId);
    },
  });
  return (
    <>
      {mountStatus === "notmounted" && (
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          disabled={mount.isPending}
          onClick={() => {
            mount.mutate(store, started(t("datastore.mount.task", { store })));
          }}
        >
          <HardDriveUpload className="h-3.5 w-3.5" />
          {t("datastore.mount.mount")}
        </Button>
      )}
      {mountStatus === "mounted" && (
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          onClick={() => {
            setAsking(store);
          }}
        >
          <HardDriveDownload className="h-3.5 w-3.5" />
          {t("datastore.mount.unmount")}
        </Button>
      )}
      <ConfirmDeleteDialog
        target={asking}
        onClose={() => {
          setAsking(null);
        }}
        onConfirm={(s) => {
          unmount.mutate(
            s,
            started(t("datastore.mount.unmountTask", { store: s })),
          );
        }}
        title={(s) => t("datastore.mount.unmountTitle", { store: s })}
        description={(s) =>
          t(
            config["gc-on-unmount"] === true
              ? "datastore.mount.unmountDescriptionGC"
              : "datastore.mount.unmountDescription",
            { store: s },
          )
        }
        confirmLabel={t("datastore.mount.unmount")}
      />
    </>
  );
}
