import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { CheckCircle2, XCircle } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { usePBSSubscription } from "./status-queries";

/** The Dashboard's Subscription card, with PBS's messages: valid, or no valid subscription. */
export function SubscriptionCard({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const { data, isLoading } = usePBSSubscription(pbsId);
  const active = data?.status.toLowerCase() === "active";
  return (
    <Panel title={t("status.subscription.title")}>
      {isLoading || data === undefined ? (
        <p className="text-sm text-muted-foreground">-</p>
      ) : (
        <div className="flex items-start gap-3 text-sm">
          {active ? (
            <CheckCircle2
              className="h-6 w-6 shrink-0 text-emerald-500"
              aria-hidden="true"
            />
          ) : (
            <XCircle
              className="h-6 w-6 shrink-0 text-red-500"
              aria-hidden="true"
            />
          )}
          <div className="space-y-1">
            <p className="font-medium">
              {active
                ? t("status.subscription.valid")
                : t("status.subscription.noneValid")}
            </p>
            {!active && (
              <p className="text-muted-foreground">
                {t("status.subscription.noneValidBody")}{" "}
                <Link
                  to={`/backup/pbs/${encodeURIComponent(pbsId)}?tab=subscription`}
                  className="underline"
                >
                  {t("status.subscription.title")}
                </Link>
              </p>
            )}
          </div>
        </div>
      )}
    </Panel>
  );
}
