import { useTranslation } from "react-i18next";
import { useTwoFactorRecommendation } from "../hooks/useTwoFactorRecommendation";

/**
 * The user menu's mark on Security while two-factor authentication is
 * recommended to the account. Rendered inside the open menu only, so the
 * status is asked for when someone opens it.
 */
export function TwoFactorRecommendedDot() {
  const { t } = useTranslation("settings");
  const { recommended } = useTwoFactorRecommendation();
  if (!recommended) return null;
  return (
    <>
      <span
        aria-hidden="true"
        title={t("twoFactorRecommendedMarker")}
        className="ml-auto h-2 w-2 shrink-0 rounded-full bg-amber-500"
      />
      <span className="sr-only">{` (${t("twoFactorRecommendedMarker")})`}</span>
    </>
  );
}
