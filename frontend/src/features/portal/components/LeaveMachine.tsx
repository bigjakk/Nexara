import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { LogOut } from "lucide-react";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import { usePortalLeave } from "../api/portal-people";

/** A member's way out; the owner has none, so it is not shown to them. */
export function LeaveMachine({ machineId }: { machineId: string }) {
  const { t } = useTranslation("portal");
  const navigate = useNavigate();
  const [asking, setAsking] = useState(false);
  const leave = usePortalLeave(machineId, () => {
    void navigate("/portal");
  });

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setAsking(true);
        }}
      >
        <LogOut className="h-4 w-4" />
        {t("leave.button")}
      </Button>
      <ConfirmDeleteDialog
        target={asking ? true : null}
        onClose={() => {
          setAsking(false);
        }}
        onConfirm={() => {
          leave.mutate();
        }}
        title={() => t("leave.title")}
        description={() => t("leave.description")}
        confirmLabel={t("leave.confirm")}
        cancelLabel={t("leave.cancel")}
      />
    </>
  );
}
