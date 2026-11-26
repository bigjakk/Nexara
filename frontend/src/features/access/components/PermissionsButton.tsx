import { ShieldCheck } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";

/**
 * Opens the Permissions of an account or a token. Proxmox answers them only to
 * a caller with Sys.Audit on /access, but of its own id, so without it the
 * button is disabled with that reason, on the span around it: a disabled
 * button takes no pointer.
 */
export function PermissionsButton({
  name,
  allowed,
  onOpen,
}: {
  name: string;
  allowed: boolean;
  onOpen: () => void;
}) {
  const { t } = useTranslation("access");
  return (
    <span title={allowed ? undefined : t("permissions.needsAudit")}>
      <Button
        variant="ghost"
        size="icon"
        className="h-8 w-8 text-muted-foreground"
        aria-label={t("permissions.label", { name })}
        disabled={!allowed}
        onClick={(e) => {
          e.stopPropagation();
          onOpen();
        }}
      >
        <ShieldCheck className="h-4 w-4" />
      </Button>
    </span>
  );
}
