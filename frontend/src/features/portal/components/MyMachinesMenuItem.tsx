import { useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Server } from "lucide-react";

import { DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { usePortalMe } from "../api/portal-queries";

/**
 * The user menu's way into the portal, for staff who also own or share a
 * machine. Mounted with the open menu, so the question is asked only then.
 */
export function MyMachinesMenuItem() {
  const { t } = useTranslation("portal");
  const navigate = useNavigate();
  const me = usePortalMe();
  if (!me.data?.enabled || me.data.machine_count === 0) return null;
  return (
    <DropdownMenuItem
      onClick={() => {
        void navigate("/portal");
      }}
    >
      <Server className="mr-2 h-4 w-4" />
      {t("myMachines")}
    </DropdownMenuItem>
  );
}
