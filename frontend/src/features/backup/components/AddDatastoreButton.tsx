import { useState } from "react";
import { Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { AddDatastoreDialog } from "./AddDatastoreDialog";

/**
 * Add Datastore beside a server's datastores (manage:pbs): the button and the
 * dialog. The create task it starts goes to onStarted, whose owner outlives
 * this button's place in the page.
 */
export function AddDatastoreButton({
  pbsId,
  onStarted,
}: {
  pbsId: string;
  onStarted: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const can = usePBSServerCan(pbsId);
  const [open, setOpen] = useState(false);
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
            onStarted(upid, t("datastore.add.task", { name }));
          }}
        />
      )}
    </>
  );
}
