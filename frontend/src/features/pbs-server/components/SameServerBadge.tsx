import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import type { PBSServer } from "@/features/backup/types/backup";
import { sameServerNames } from "../lib/same-server";

/**
 * A warning where a server is shown twice: another registration reports the
 * same instance id, so its datastores, jobs and tasks appear under both.
 */
export function SameServerBadge({ server }: { server: PBSServer }) {
  const { t } = useTranslation("pbs-server");
  const { data: servers } = usePBSServers();
  const twins = sameServerNames(server, servers ?? []);
  if (twins.length === 0) return null;
  return (
    <Badge
      variant="warning"
      className="gap-1"
      title={t("frame.sameServerHint", { name: twins.join(", ") })}
    >
      <TriangleAlert className="h-3 w-3" aria-hidden="true" />
      {t("frame.sameServer", { name: twins.join(", ") })}
    </Badge>
  );
}
