import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { SettingRow, SettingsSection } from "@/components/page/Settings";
import type { LocationFields } from "../../lib/node-options";

/**
 * The consent text Proxmox's login page shows and the cluster's location,
 * each where the cluster's release has it (datacenterOptionOffered).
 */
export function LoginLocationSettings({
  consentText,
  location,
  showConsentText,
  showLocation,
  onConsentTextChange,
  onLocationChange,
  fieldId,
  disabled,
}: {
  consentText: string;
  location: LocationFields;
  showConsentText: boolean;
  showLocation: boolean;
  onConsentTextChange: (text: string) => void;
  onLocationChange: (key: keyof LocationFields, value: string) => void;
  fieldId: (name: string) => string;
  disabled: boolean;
}) {
  const { t } = useTranslation("clusters");
  if (!showConsentText && !showLocation) return null;
  const locationField = (
    key: keyof LocationFields,
    label: string,
    placeholder: string,
    description?: string,
  ) => (
    <SettingRow
      label={label}
      description={description}
      htmlFor={fieldId(`location-${key}`)}
    >
      <Input
        id={fieldId(`location-${key}`)}
        value={location[key]}
        onChange={(e) => {
          onLocationChange(key, e.target.value);
        }}
        disabled={disabled}
        placeholder={placeholder}
      />
    </SettingRow>
  );
  return (
    <SettingsSection title={t("loginLocationSettings.loginAndLocation")}>
      {showConsentText && (
        <SettingRow
          label={t("loginLocationSettings.consentText")}
          description={t("loginLocationSettings.shownOnProxmoxsLoginPage")}
          htmlFor={fieldId("consent-text")}
        >
          <Textarea
            id={fieldId("consent-text")}
            value={consentText}
            onChange={(e) => {
              onConsentTextChange(e.target.value);
            }}
            disabled={disabled}
            rows={4}
          />
        </SettingRow>
      )}
      {showLocation && (
        <>
          {locationField(
            "name",
            t("loginLocationSettings.locationName"),
            t("loginLocationSettings.optional"),
            t("loginLocationSettings.nodesWithoutALocationOf"),
          )}
          {locationField(
            "latitude",
            t("loginLocationSettings.latitude"),
            "12.5",
          )}
          {locationField(
            "longitude",
            t("loginLocationSettings.longitude"),
            "-45.25",
          )}
        </>
      )}
    </SettingsSection>
  );
}
