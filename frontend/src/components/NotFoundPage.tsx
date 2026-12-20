import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { PageHeader } from "@/components/page/PageHeader";

/**
 * An address no route takes, in the frame it was asked under, with the way
 * home: the dashboard in the app shell, My machines in the portal.
 */
export function NotFoundPage({ portal = false }: { portal?: boolean }) {
  const { t } = useTranslation("common");
  const { pathname } = useLocation();
  return (
    <div className="space-y-5">
      <PageHeader
        title={t("notFound.title")}
        summary={t("notFound.summary", { path: pathname })}
      />
      <Button asChild>
        <Link to={portal ? "/portal" : "/"}>
          {portal ? t("notFound.portal") : t("notFound.dashboard")}
        </Link>
      </Button>
    </div>
  );
}
