import { useTranslation } from "react-i18next";
import { CircleAlert, CircleCheck } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import { useAptRepositories } from "@/features/clusters/api/apt-repository-queries";
import { useRefreshInterval } from "@/lib/refresh-interval";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import {
  repositoryStatus,
  type RepositoryStatus,
} from "../lib/repository-status";
import { usePBSSubscription } from "../status/status-queries";

/** Whether the server's subscription is active: PBS's Dashboard reads it beside the repositories. */
function useSubscriptionActive(pbsId: string): boolean | undefined {
  const { data } = usePBSSubscription(pbsId);
  return data === undefined
    ? undefined
    : data.status.toLowerCase() === "active";
}

const GOOD = "text-emerald-600 dark:text-emerald-400";
const WARN = "text-amber-600 dark:text-amber-400";

/** The Dashboard's repository status line, in PBS's words (widget-toolkit Utils.formatNodeRepoStatus). */
export function RepositoryStatusCard({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const refetchInterval = useRefreshInterval(60_000);
  const repos = useAptRepositories({ kind: "pbs", pbsId }, { refetchInterval });
  const active = useSubscriptionActive(pbsId);
  const status: RepositoryStatus = repositoryStatus(
    repos.data?.["standard-repos"] ?? undefined,
    active,
  );
  const lines: { key: string; tone: "good" | "warn" | "bad" }[] = {
    ok: [
      { key: "updates", tone: "good" as const },
      { key: "enterpriseEnabled", tone: "good" as const },
    ],
    "no-sub": [
      { key: "enterpriseEnabled", tone: "good" as const },
      { key: "enterpriseNeedsSubscription", tone: "warn" as const },
    ],
    "non-production": [
      { key: "updates", tone: "good" as const },
      { key: "nonProduction", tone: "warn" as const },
    ],
    "no-repo": [{ key: "noRepository", tone: "bad" as const }],
    unknown: [],
  }[status];

  return (
    <Panel title={t("admin.repositories.cardTitle")}>
      {repos.error && isPBSRefusal(repos.error) ? (
        <PBSPrivilegeNotice error={repos.error} />
      ) : repos.isPending ? (
        <Skeleton className="h-5 w-64" />
      ) : lines.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("admin.repositories.status.unknown")}
        </p>
      ) : (
        <ul className="space-y-1 text-sm">
          {lines.map(({ key, tone }) => {
            const Icon = tone === "good" ? CircleCheck : CircleAlert;
            return (
              <li key={key} className="flex items-center gap-2">
                <Icon
                  aria-hidden="true"
                  className={`h-4 w-4 shrink-0 ${tone === "good" ? GOOD : tone === "warn" ? WARN : "text-destructive"}`}
                />
                {t(`admin.repositories.status.${key}`)}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}
