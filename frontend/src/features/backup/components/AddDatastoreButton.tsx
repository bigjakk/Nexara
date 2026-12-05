import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { refreshAfterDatastoreTask } from "../api/pbs-datastore-admin-queries";
import { AddDatastoreDialog } from "./AddDatastoreDialog";
import { PBSTaskDialog } from "./PBSTaskDialog";

/**
 * Add Datastore beside a server's datastores (manage:pbs): the button, the
 * dialog and the create task it starts, shown in PBS's task window; the
 * server's lists are read again when that is closed.
 */
export function AddDatastoreButton({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("backup");
  const queryClient = useQueryClient();
  const can = usePBSServerCan(pbsId);
  const [open, setOpen] = useState(false);
  const [task, setTask] = useState<{ upid: string; name: string } | null>(null);
  if (!can.server("manage", "pbs")) return null;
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
        <Plus className="h-3.5 w-3.5" />
        {t("datastore.add.button")}
      </Button>
      {open && (
        <AddDatastoreDialog
          pbsId={pbsId}
          onClose={() => {
            setOpen(false);
          }}
          onStarted={(upid, name) => {
            setTask({ upid, name });
          }}
        />
      )}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={t("datastore.add.task", { name: task?.name ?? "" })}
        canStop={can.server("manage", "backup")}
        onClose={() => {
          setTask(null);
          refreshAfterDatastoreTask(queryClient, pbsId);
        }}
      />
    </>
  );
}
