import { useTranslation } from "react-i18next";

import { PageHeader } from "@/components/page/PageHeader";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiClientError } from "@/lib/api-client";
import { usePortalMachines } from "../api/portal-queries";
import { MachineCard } from "../components/MachineCard";

/** The landing page: the machines the person owns or was given a share of. */
export function PortalHomePage() {
  const { t } = useTranslation("portal");
  const machines = usePortalMachines();

  let body;
  if (machines.isPending) {
    body = <Skeleton className="h-28 w-full" />;
  } else if (machines.data === undefined) {
    const off =
      machines.error instanceof ApiClientError && machines.error.status === 404;
    body = (
      <p role="alert" className="text-sm text-muted-foreground">
        {off ? t("notAvailable") : t("loadFailed")}
      </p>
    );
  } else if (machines.data.length === 0) {
    body = <p className="text-sm text-muted-foreground">{t("empty")}</p>;
  } else {
    body = (
      <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {machines.data.map((m) => (
          <li key={m.id}>
            <MachineCard machine={m} />
          </li>
        ))}
      </ul>
    );
  }

  return (
    <div className="space-y-5">
      <PageHeader title={t("title")} />
      {machines.isError && machines.data !== undefined && (
        <p role="status" className="text-sm text-muted-foreground">
          {t("refreshFailed")}
        </p>
      )}
      {body}
    </div>
  );
}
