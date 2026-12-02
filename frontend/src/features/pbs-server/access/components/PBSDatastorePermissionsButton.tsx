import { useState } from "react";
import { ShieldCheck } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { usePBSServerCan } from "../../hooks/usePBSServerCan";
import { PBSPermissionsPanel } from "./PBSPermissionsPanel";

/**
 * A datastore's Permissions (PBS's tab of that name on a datastore): the ACL
 * entries that can affect /datastore/<store>, with Add and Remove. Shown to a
 * caller who may view the server's access control.
 */
export function PBSDatastorePermissionsButton({
  pbsId,
  store,
}: {
  pbsId: string;
  store: string;
}) {
  const { t } = useTranslation("pbs-access");
  const can = usePBSServerCan(pbsId);
  const [open, setOpen] = useState(false);
  if (!can.server("view", "pbs")) return null;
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
        <ShieldCheck className="h-3.5 w-3.5" />
        {t("permissions.datastoreButton")}
      </Button>
      {open && (
        <Dialog
          open
          onOpenChange={(next) => {
            if (!next) setOpen(false);
          }}
        >
          <DialogContent className="max-w-4xl">
            <DialogHeader>
              <DialogTitle>
                {t("permissions.datastoreTitle", { store })}
              </DialogTitle>
              <DialogDescription className="sr-only">
                {`/datastore/${store}`}
              </DialogDescription>
            </DialogHeader>
            <PBSPermissionsPanel pbsId={pbsId} aclPath={`/datastore/${store}`} />
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}
