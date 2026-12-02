import { useTranslation } from "react-i18next";
import { TriangleAlert } from "lucide-react";

/**
 * What the registration check found, above Save anyway: a warning, never a
 * block, since a PBS that is down for maintenance can still be registered.
 */
export function PBSCheckWarning({ problems }: { problems: string[] }) {
  const { t } = useTranslation("pbs-server");
  if (problems.length === 0) return null;
  return (
    <div
      role="alert"
      className="space-y-1.5 rounded-lg border border-amber-500/50 bg-amber-500/10 p-3 text-sm"
    >
      <div className="flex items-center gap-2 font-medium text-amber-700 dark:text-amber-400">
        <TriangleAlert className="h-4 w-4 shrink-0" aria-hidden="true" />
        {t("frame.checkFound")}
      </div>
      <ul className="list-disc space-y-0.5 pl-6">
        {problems.map((problem) => (
          <li key={problem}>{problem}</li>
        ))}
      </ul>
      <p className="text-muted-foreground">{t("frame.checkSaveAnyway")}</p>
    </div>
  );
}
