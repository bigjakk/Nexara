import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

/**
 * What an SDN editor says once Proxmox refused its save for a stale digest
 * (409): the configuration changed since the dialog read it. Reload reads the
 * object afresh; until then Save stays shut, since it would send the same digest.
 */
export function SDNStaleNotice({
  stale,
  pending,
  onReload,
}: {
  stale: boolean;
  pending: boolean;
  onReload: () => void;
}) {
  const { t } = useTranslation("networks");
  if (!stale) return null;
  return (
    <p role="alert" className="text-sm text-destructive">
      {t("sdnEdit.stale")}{" "}
      <Button
        variant="link"
        size="sm"
        className="h-auto p-0"
        disabled={pending}
        onClick={onReload}
      >
        {t("sdnEdit.reload")}
      </Button>
    </p>
  );
}
