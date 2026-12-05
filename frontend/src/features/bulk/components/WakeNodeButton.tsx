import { Power } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { useAuth } from "@/hooks/useAuth";
import { useWakeNode } from "../api/bulk-queries";

/** The header action of a node that is not online: it needs manage:node. */
export function WakeNodeButton({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { t } = useTranslation("clusters");
  const { canManage } = useAuth();
  const wake = useWakeNode(clusterId, nodeName);
  if (!canManage("node")) return null;
  return (
    <Button
      variant="outline"
      size="sm"
      className="gap-1.5"
      title={t("bulkActions.wakeHint")}
      disabled={wake.isPending}
      onClick={() => {
        wake.mutate(undefined, {
          onSuccess: (data) => {
            toast.success(
              t("bulkActions.wakeSent", { node: nodeName, mac: data.mac }),
            );
          },
        });
      }}
    >
      <Power className="h-4 w-4" />
      {t("bulkActions.wake")}
    </Button>
  );
}
