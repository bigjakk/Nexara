import { ExternalLink } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";

/**
 * Opens the node's own Proxmox web UI in a new tab, at the address Proxmox
 * reports for it in the cluster status; nothing until it has reported one. The
 * port is fixed: pveproxy serves on 8006 alone (PVEProxyPort, internal/proxmox).
 */
export function NodeWebUILink({
  nodeName,
  address,
}: {
  nodeName: string;
  address: string;
}) {
  const { t } = useTranslation("clusters");
  if (address === "") return null;
  const host = address.includes(":") ? `[${address}]` : address;
  return (
    <Button variant="outline" size="sm" className="gap-1.5" asChild>
      <a
        href={`https://${host}:8006/`}
        target="_blank"
        rel="noopener noreferrer"
        title={t("nodeWebUILink.title", { nodeName })}
      >
        <ExternalLink className="h-4 w-4" />
        {t("nodeWebUILink.label")}
      </a>
    </Button>
  );
}
