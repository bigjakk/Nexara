import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";

import { WarningCallout } from "@/components/WarningCallout";
import { Button } from "@/components/ui/button";
import { usePermissions } from "@/hooks/usePermissions";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { RISK_CODES, riskCodesOf } from "../lib/container-risks";
import { fieldErrorsOf } from "../lib/portal-mail";

/** One plain sentence per risk a container carries to its customer. */
export function RiskLines({ risks }: { risks: string[] }) {
  const { t } = useTranslation("portal-admin");
  return (
    <ul className="list-disc pl-5">
      {risks
        .filter((r) => RISK_CODES.includes(r))
        .map((r) => (
          <li key={r}>{t(`guest.risk.${r}`)}</li>
        ))}
    </ul>
  );
}

/** What a refused handover, owner change or added person says; the 409 points at the settings. */
export function SaveError({
  error,
  onAcknowledge,
  acknowledgeLabel,
}: {
  error: unknown;
  /** Sends the refused request again, acknowledging a container's risks. */
  onAcknowledge?: () => void;
  /** The words of that button; Hand over anyway when left out. */
  acknowledgeLabel?: string;
}) {
  const { t } = useTranslation("portal-admin");
  const { hasGlobalPermission } = usePermissions();
  const risks = riskCodesOf(error);
  if (risks !== null) {
    return (
      <WarningCallout title={t("guest.risksTitle")}>
        <RiskLines risks={risks} />
        {onAcknowledge !== undefined && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="mt-1.5"
            onClick={onAcknowledge}
          >
            {acknowledgeLabel ?? t("guest.handOverAnyway")}
          </Button>
        )}
      </WarningCallout>
    );
  }
  // A 422 that names its fields shows them beside the fields instead.
  if (Object.keys(fieldErrorsOf(error)).length > 0) return null;
  const code = error instanceof ApiClientError ? error.body.error : "";
  if (
    code === "too_many_invites" ||
    code === "conflict" ||
    code === "restore_running" ||
    code === "identity_changed"
  ) {
    const key = {
      too_many_invites: "tooManyInvites",
      conflict: "conflict",
      restore_running: "guest.restoreRunningOwner",
      identity_changed: "identityChanged",
    }[code];
    return (
      <p role="alert" className="text-sm text-destructive">
        {t(key)}
      </p>
    );
  }
  if (
    error instanceof ApiClientError &&
    error.body.error === "invites_not_set_up"
  ) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {t("notSetUp")}{" "}
        {hasGlobalPermission("manage", "portal") && (
          <Link to="/admin/portal" className="underline">
            {t("notSetUpLink")}
          </Link>
        )}
      </p>
    );
  }
  return (
    <p role="alert" className="text-sm text-destructive">
      {describeError(error)}
    </p>
  );
}
