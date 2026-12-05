import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { CloudDownload } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import {
  refreshAfterDatastoreTask,
  useRefreshPBSS3Datastore,
} from "../api/pbs-datastore-admin-queries";
import { PBSTaskDialog } from "./PBSTaskDialog";

/**
 * PBS's "Refresh contents from S3 bucket" (www/datastore/Content.js), for an S3
 * datastore. It asks first, since the datastore is in maintenance while it runs,
 * then shows the task; the lists are read again when that is closed.
 */
export function S3RefreshButton({
  pbsId,
  store,
}: {
  pbsId: string;
  store: string;
}) {
  const { t } = useTranslation("backup");
  const queryClient = useQueryClient();
  const refresh = useRefreshPBSS3Datastore(pbsId);
  const [asking, setAsking] = useState<string | null>(null);
  const [task, setTask] = useState<string | null>(null);
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="gap-1.5"
        onClick={() => {
          setAsking(store);
        }}
      >
        <CloudDownload className="h-3.5 w-3.5" />
        {t("datastore.s3.refresh")}
      </Button>
      <ConfirmDeleteDialog
        target={asking}
        onClose={() => {
          setAsking(null);
        }}
        onConfirm={(s) => {
          refresh.mutate(s, {
            onSuccess: (started) => {
              setTask(started.upid);
            },
          });
        }}
        title={(s) => t("datastore.s3.refreshTitle", { store: s })}
        description={() => t("datastore.s3.refreshDescription")}
        confirmLabel={t("datastore.s3.refreshConfirm")}
        destructive={false}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task}
        title={t("datastore.s3.refreshTask", { store })}
        canStop
        onClose={() => {
          setTask(null);
          refreshAfterDatastoreTask(queryClient, pbsId);
        }}
      />
    </>
  );
}
