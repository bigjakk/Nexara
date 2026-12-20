import { useTranslation } from "react-i18next";
import { useRouteError } from "react-router-dom";
import { Button } from "@/components/ui/button";

/**
 * In place of React Router's developer page: what a route shows when its
 * element or a loader throws past every error boundary under it (a page's own,
 * the shell's or the portal's). Outside the shell, which may be what failed, so
 * its way home is a full page load.
 */
export function RouteErrorPage() {
  const { t } = useTranslation("common");
  const error = useRouteError();
  const message = error instanceof Error ? error.message : "";
  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <div
        role="alert"
        className="panel w-full max-w-lg rounded-[10px] px-6 py-6"
      >
        <h1 className="text-base font-semibold [font-stretch:108%]">
          {t("routeError.title")}
        </h1>
        <p className="mt-1.5 text-sm text-muted-foreground">
          {t("routeError.body")}
        </p>
        {message !== "" && (
          <pre className="mt-3 max-h-40 overflow-auto rounded-[7px] bg-foreground/[0.06] px-3 py-2 font-mono text-[12.5px] leading-[1.55] break-words whitespace-pre-wrap dark:bg-black/30">
            {message}
          </pre>
        )}
        <div className="mt-5 flex flex-wrap gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              window.location.reload();
            }}
          >
            {t("routeError.reload")}
          </Button>
          <Button size="sm" asChild>
            <a href="/">{t("notFound.dashboard")}</a>
          </Button>
        </div>
      </div>
    </div>
  );
}
